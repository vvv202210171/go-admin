package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go-admin/app/global/app"
	"go-admin/app/global/consts"
	"go-admin/app/models"
	"go-admin/app/service"
	"go-admin/app/utils/cachehelper"
	"go-admin/app/utils/ginhelper"
	"go-admin/app/utils/loginlockhelper"
	"go-admin/app/utils/passwordhelper"
	"go-admin/app/utils/response"
	"go-admin/app/utils/sysconfighelper"
	"go-admin/app/utils/totphelper"
	"go-admin/app/utils/ymlconfig"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// googleLoginTestTokens 替代测试中的令牌签发器。
// 创建时间：2026-12-11 13:42 +08:00
type googleLoginTestTokens struct{ app.TokenManagerInterf }

// GenerateTokenWithCache 在测试登录通过后返回固定令牌。
// 创建时间：2026-12-11 13:42 +08:00
func (googleLoginTestTokens) GenerateTokenWithCache(*app.ClaimsUser) (string, error) {
	return "test-token", nil
}

// TestGoogleLoginAndBinding 验证后台登录的验证码、登录锁定及管理员解锁流程。
// 创建时间：2026-12-11 13:42 +08:00
// 修改时间：2026-12-11 15:05 +08:00
func TestGoogleLoginAndBinding(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	prevYml, prevDB := app.ConfigYml, app.GormDbMysql
	prevResponse, prevLog, prevTokens := app.Response, app.ZapLog, app.TokenManager
	prevCache := app.Cache
	app.Cache = cachehelper.NewMemoryHelper()
	app.ConfigYml = ymlconfig.CreateYamlFactory("../../config")
	app.ConfigYml.Set("gormv2.usedbtype", "mysql")
	app.ConfigYml.Set("server.multitenant", true)
	app.ConfigYml.Set(sysconfighelper.CodeLoginLockThreshold, 0)
	app.GormDbMysql = db
	app.Response, app.ZapLog, app.TokenManager = response.NewResponseHandler(), zap.NewNop(), googleLoginTestTokens{}
	t.Cleanup(func() {
		require.NoError(t, app.Cache.Close())
		app.Cache = prevCache
		app.ConfigYml, app.GormDbMysql = prevYml, prevDB
		app.Response, app.ZapLog, app.TokenManager = prevResponse, prevLog, prevTokens
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&models.SysConfig{}, &models.User{}, &models.UserGoogleCredential{}))
	require.NoError(t, sysconfighelper.Instance().Init())
	password, err := passwordhelper.HashPassword("test-password")
	require.NoError(t, err)
	user := models.User{Username: "t001", Password: password, Status: 1}
	require.NoError(t, db.Create(&user).Error)
	otherTenantUser := models.User{Username: "other-tenant", TenantID: 2, Password: password, Status: 1}
	require.NoError(t, db.Create(&otherTenantUser).Error)
	_, err = models.SaveUserGoogleBinding(t.Context(), otherTenantUser.ID, "other-tenant-secret", models.UserGoogleCredential{})
	require.NoError(t, err)
	deletedUser := models.User{Username: "deleted", Password: password, Status: 1}
	require.NoError(t, db.Create(&deletedUser).Error)
	_, err = models.SaveUserGoogleBinding(t.Context(), deletedUser.ID, "deleted-user-secret", models.UserGoogleCredential{})
	require.NoError(t, err)
	require.NoError(t, db.Delete(&deletedUser).Error)

	router := gin.New()
	router.Use(ginhelper.CustomRecovery())
	router.POST("/login", NewAuthController().Login)
	router.PUT("/config", NewConfigController().UpdateConfig)
	router.POST("/bind", func(c *gin.Context) {
		c.Set(consts.BindContextKeyName, &app.Claims{ClaimsUser: app.ClaimsUser{UserID: user.ID}})
	}, NewUserController().BindGoogle)
	router.POST("/qr", func(c *gin.Context) {
		c.Set(consts.BindContextKeyName, &app.Claims{ClaimsUser: app.ClaimsUser{UserID: user.ID}})
	}, NewUserController().GoogleQRCodes)
	router.POST("/unlock", func(c *gin.Context) {
		c.Set(consts.BindContextKeyName, &app.Claims{ClaimsUser: app.ClaimsUser{UserID: user.ID}})
	}, NewUserController().UnlockLogin)
	request := func(method, path, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}
	login := func(googleCode string) *httptest.ResponseRecorder {
		payload, err := json.Marshal(map[string]string{"username": "t001", "password": "test-password", "googleCode": googleCode})
		require.NoError(t, err)
		return request(http.MethodPost, "/login", string(payload))
	}

	require.False(t, sysconfighelper.Instance().GetBool(sysconfighelper.CodeGoogleCaptchaOpen))
	require.Equal(t, http.StatusOK, login("").Code)
	result := request(http.MethodPut, "/config", `{"captcha":{"googleOpen":true}}`)
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	result = login("")
	require.Equal(t, http.StatusBadRequest, result.Code)
	require.Contains(t, result.Body.String(), "未绑定")

	payload, err := json.Marshal(map[string]any{"id": user.ID})
	require.NoError(t, err)
	result = request(http.MethodPost, "/bind", string(payload))
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
	var setup struct {
		Data struct {
			Title   string `json:"title"`
			Otpauth string `json:"otpauth"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &setup))
	require.Equal(t, "t001", setup.Data.Title)
	uri, err := url.Parse(setup.Data.Otpauth)
	require.NoError(t, err)
	code := totphelper.Code(uri.Query().Get("secret"), time.Now())
	require.Equal(t, http.StatusBadRequest, login("").Code)
	require.Equal(t, http.StatusBadRequest, login("invalid").Code)
	result = login(code)
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	require.Contains(t, result.Body.String(), "test-token")
	require.Equal(t, http.StatusBadRequest, login(code).Code)
	result = request(http.MethodPost, "/bind", string(payload))
	require.Equal(t, http.StatusConflict, result.Code, result.Body.String())
	payload, err = json.Marshal(map[string]any{"id": user.ID, "rebind": true})
	require.NoError(t, err)
	result = request(http.MethodPost, "/bind", string(payload))
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &setup))
	rebound, err := url.Parse(setup.Data.Otpauth)
	require.NoError(t, err)
	require.NotEqual(t, uri.Query().Get("secret"), rebound.Query().Get("secret"))
	qrPayload, err := json.Marshal(map[string]any{"ids": []uint{user.ID, otherTenantUser.ID, deletedUser.ID}})
	require.NoError(t, err)
	result = request(http.MethodPost, "/qr", string(qrPayload))
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
	var qrResponse struct {
		Data map[uint]service.UserGoogleSetup `json:"data"`
	}
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &qrResponse))
	require.Len(t, qrResponse.Data, 1)
	require.Equal(t, "t001", qrResponse.Data[user.ID].Title)
	require.Equal(t, setup.Data.Otpauth, qrResponse.Data[user.ID].Otpauth)
	require.NotContains(t, qrResponse.Data, otherTenantUser.ID)
	require.NotContains(t, qrResponse.Data, deletedUser.ID)

	result = login(totphelper.Code(rebound.Query().Get("secret"), time.Now()))
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())

	result = request(http.MethodPut, "/config", `{"captcha":{"googleOpen":false}}`)
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	require.Equal(t, http.StatusOK, login("").Code)

	result = request(http.MethodPut, "/config", `{"safe":{"loginLockThreshold":3,"loginLockExpire":60,"loginLockDuration":600}}`)
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	for range 3 {
		result = request(http.MethodPost, "/login", `{"username":"t001","password":"wrong-password"}`)
		require.Equal(t, http.StatusBadRequest, result.Code)
	}
	require.Contains(t, login("").Body.String(), "账户已被锁定")
	accounts, err := service.LoadAccountSecurityStatus(t.Context(), models.UserList{&user})
	require.NoError(t, err)
	require.True(t, accounts[0].LoginLocked)

	otherLock, _ := loginlockhelper.SourceKeys(otherTenantUser.ID, otherTenantUser.Username, "127.0.0.1")
	require.NoError(t, app.Cache.Set(t.Context(), otherLock, "1", time.Minute))
	payload, err = json.Marshal(map[string]any{"id": otherTenantUser.ID})
	require.NoError(t, err)
	result = request(http.MethodPost, "/unlock", string(payload))
	require.Equal(t, http.StatusNotFound, result.Code)
	otherLocked, err := app.Cache.Exists(t.Context(), otherLock)
	require.NoError(t, err)
	require.Equal(t, int64(1), otherLocked)

	payload, err = json.Marshal(map[string]any{"id": user.ID})
	require.NoError(t, err)
	result = request(http.MethodPost, "/unlock", string(payload))
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	accounts, err = service.LoadAccountSecurityStatus(t.Context(), models.UserList{&user})
	require.NoError(t, err)
	require.False(t, accounts[0].LoginLocked)
	require.Equal(t, http.StatusOK, login("").Code)
}

// TestLocalConfigRequest 验证演示账号配置仅对本机直接请求可见。
// 创建时间：2026-12-11 13:42 +08:00
func TestLocalConfigRequest(t *testing.T) {
	for _, tc := range []struct {
		host, peer, origin, forwarded string
		want                          bool
	}{
		{"localhost:7766", "127.0.0.1:1234", "", "", true},
		{"[::1]:7766", "[::1]:1234", "http://localhost:5173", "", true},
		{"localhost:7766", "192.0.2.20:1234", "", "", false},
		{"example.test", "127.0.0.1:1234", "", "", false},
		{"localhost:7766", "127.0.0.1:1234", "https://example.test", "", false},
		{"localhost:7766", "127.0.0.1:1234", "", "192.0.2.20", false},
	} {
		req := httptest.NewRequest(http.MethodGet, "/config", nil)
		req.Host, req.RemoteAddr = tc.host, tc.peer
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-Forwarded-For", tc.forwarded)
		require.Equal(t, tc.want, isLocalConfigRequest(req), "%+v", tc)
	}
}
