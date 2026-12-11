package controllers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go-admin/app/global/app"
	"go-admin/app/models"
	"go-admin/app/service"

	"go-admin/app/utils/captchahelper"
	"go-admin/app/utils/common"
	"go-admin/app/utils/loginlockhelper"
	"go-admin/app/utils/passwordhelper"
	"go-admin/app/utils/sysconfighelper"
	"go-admin/app/utils/tenanthelper"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// AuthController 提供后台登录、登出和验证码接口。
// 补注时间：2026-12-11 13:40 +08:00
type AuthController struct {
	Common
}

// NewAuthController 创建认证控制器
func NewAuthController() *AuthController {
	return &AuthController{
		Common: Common{},
	}
}

// dummyPasswordHash 是启动时预生成的 bcrypt 假哈希。
// 用户不存在时也执行同等开销的比较，比较后仍拒绝不存在的账号。
var dummyPasswordHash, _ = passwordhelper.HashPassword("go-admin-dummy-password")

// Login 用户登录
// 修改时间：2026-12-11 14:31 +08:00
// @Summary 用户登录
// @Description 用户登录获取访问令牌
// @Tags 认证
// @Accept json
// @Produce json
// @Param loginReq body models.LoginRequest true "登录请求参数"
// @Success 200 {object} map[string]interface{} "成功返回访问令牌"
// @Failure 400 {object} map[string]interface{} "请求参数错误"
// @Failure 401 {object} map[string]interface{} "用户名或密码错误"
// @Router /login [post]
func (ac *AuthController) Login(c *gin.Context) {
	var req models.LoginRequest
	if err := req.Validate(c); err != nil {
		ac.FailAndAbort(c, err.Error(), err)
	}

	// 根据用户名查找用户
	user := models.NewUser()
	err := user.Find(c, func(d *gorm.DB) *gorm.DB {
		return d.Where("username = ?", req.Username).Preload("Tenant")
	})
	if err != nil {
		ac.FailAndAbort(c, "用户查询错误", err)
	}

	// 用户不存在时以预置假哈希走完全相同的密码校验与失败计数流程：
	// 消息、时序、锁定行为与"密码错误"不可区分，防止枚举有效用户名。
	// 密码校验置于租户校验之前，租户信息不再向未持正确密码者泄露
	if user.IsEmpty() {
		user.Password = dummyPasswordHash
	} else if user.Status != 1 {
		ac.FailAndAbort(c, "用户未启用", nil)
	}

	// 获取安全配置（存于 sys_config 表，经 sysconfighelper 读取）
	sysConfig := sysconfighelper.Instance()
	loginLockThreshold := sysConfig.GetInt(sysconfighelper.CodeLoginLockThreshold)
	loginLockExpire := sysConfig.GetInt(sysconfighelper.CodeLoginLockExpire)
	loginLockDuration := sysConfig.GetInt(sysconfighelper.CodeLoginLockDuration)

	// 已知账号以 ID 区分，按来源计数，同时识别升级前尚未到期的记录。
	clientIP := c.ClientIP()
	lockKey, failCountKey := loginlockhelper.SourceKeys(user.ID, req.Username, clientIP)
	legacyLockKey, legacyFailCountKey := loginlockhelper.SourceKeys(0, req.Username, clientIP)

	// 如果启用了登录锁定功能
	if loginLockThreshold > 0 {
		// 检查账户是否被锁定
		// 缓存故障时记日志并放行（fail-open）：锁定是辅助安全措施，不可用时不应阻断全部登录
		locked, lockCheckErr := app.Cache.Exists(context.Background(), lockKey, legacyLockKey)
		if lockCheckErr != nil {
			app.ZapLog.Error("查询账户锁定状态失败", zap.String("username", req.Username), zap.Error(lockCheckErr))
		} else if locked > 0 {
			ac.FailAndAbort(c, "失败次数过多，账户已被锁定，请稍后再试", nil)
			return
		}
	}

	var failure string
	if passwordhelper.ComparePassword(user.Password, req.Password) != nil || user.IsEmpty() {
		failure = "用户名或密码错误"
	} else {
		googleErr := service.VerifyUserGoogleLogin(c.Request.Context(), user.ID, req.GoogleCode)
		switch {
		case errors.Is(googleErr, service.ErrGoogleCodeInvalid):
			failure = googleErr.Error()
		case errors.Is(googleErr, service.ErrGoogleNotBound):
			ac.FailAndAbort(c, googleErr.Error(), nil)
		case googleErr != nil:
			ac.FailAndAbort(c, "校验谷歌验证码失败", googleErr)
		}
	}

	if failure != "" && loginLockThreshold > 0 {
		// 密码和谷歌验证码共用登录失败计数，首次失败时原子设置过期时间。
		if failCountKey != legacyFailCountKey {
			if legacyCount, err := app.Cache.GetInt(context.Background(), legacyFailCountKey); err == nil && legacyCount > 0 {
				failCountKey = legacyFailCountKey
			}
		}
		failCount, incrErr := app.Cache.IncrWithExpire(context.Background(), failCountKey, time.Duration(loginLockExpire)*time.Second)
		if incrErr != nil {
			app.ZapLog.Error("记录登录失败计数失败", zap.String("username", req.Username), zap.Error(incrErr))
		} else if failCount >= int64(loginLockThreshold) {
			if lockErr := app.Cache.Set(context.Background(), lockKey, "1", time.Duration(loginLockDuration)*time.Second); lockErr != nil {
				app.ZapLog.Error("写入账户锁定标记失败", zap.String("username", req.Username), zap.Error(lockErr))
			}
			ac.FailAndAbort(c, "失败次数过多，账户已被锁定，请稍后再试", nil)
		} else {
			failure = fmt.Sprintf("%s（剩余尝试次数: %d次）", failure, int64(loginLockThreshold)-failCount)
		}
	}
	if failure != "" {
		ac.FailAndAbort(c, failure, nil)
	}

	if loginLockThreshold > 0 {
		// 所有启用的登录凭证均通过后清除失败次数。
		if delErr := app.Cache.Del(context.Background(), failCountKey, legacyFailCountKey); delErr != nil {
			app.ZapLog.Error("清除登录失败计数失败", zap.String("username", req.Username), zap.Error(delErr))
		}
	}

	var tenantID uint
	var tenantCode string

	// 多租户关闭时忽略租户编码，统一走用户默认租户（单体模式）
	if !tenanthelper.MultiTenantEnabled() {
		req.TenantCode = ""
	}

	// 检查租户是否存在, 并验证用户是否关联该租户, 通过后用户token的租户ID将设置成请求的租户编码相关的租户ID
	if req.TenantCode != "" {
		if user.TenantID > 0 {
			// 查询用户关联的所有租户
			userTenantList := models.NewSysUserTenantList()
			err = userTenantList.Find(c, func(db *gorm.DB) *gorm.DB {
				return db.Where("user_id = ?", user.ID).Preload("Tenant")
			})
			if err != nil {
				ac.FailAndAbort(c, "查询用户租户关联信息错误", err)
			}

			// 构建用户关联的租户映射
			userTenants := make(map[string]*models.Tenant)
			for _, ut := range userTenantList {
				if ut.Tenant != nil && ut.Tenant.Code != "" {
					userTenants[ut.Tenant.Code] = ut.Tenant
				}
			}
			// 检查请求的租户编码是否在用户关联的租户集合中
			tenant, exists := userTenants[req.TenantCode]
			if !exists {
				ac.FailAndAbort(c, "租户编码不在用户关联的租户列表中", nil)
			}

			if tenant.Status != 1 {
				ac.FailAndAbort(c, "租户未启用", nil)
			}

			tenantID = tenant.ID
			tenantCode = tenant.Code
		} else {
			// 全局租户无需检查关联租户
			tenant := models.NewTenant()
			err = tenant.Find(c, func(d *gorm.DB) *gorm.DB {
				return d.Where("code = ?", req.TenantCode)
			})
			if err != nil {
				ac.FailAndAbort(c, "查询租户错误", err)
			}
			if tenant.IsEmpty() {
				ac.FailAndAbort(c, "租户不存在", nil, 404)
			}
			if tenant.Status != 1 {
				ac.FailAndAbort(c, "租户未启用", nil)
			}
			tenantID = tenant.ID
			tenantCode = tenant.Code
		}

	} else {
		// 不输入租户编码则使用用户默认租户
		// 非全局租户需检查启用状态
		if user.Tenant.ID > 0 && user.Tenant.Status != 1 {
			ac.FailAndAbort(c, "租户未启用", nil)
		}
		tenantID = user.Tenant.ID
		tenantCode = user.Tenant.Code
	}

	// 生成token
	user.Password = ""
	token, err := app.TokenManager.GenerateTokenWithCache(&app.ClaimsUser{
		UserID:     user.ID,
		Username:   user.Username,
		TenantID:   tenantID,
		TenantCode: tenantCode,
	})

	if err != nil {
		ac.FailAndAbort(c, "生成token失败", err)
	}

	ac.Success(c, gin.H{
		"accessToken":        token,
		"accessTokenExpires": 2 * 60 * 60, // 2小时
	})
}

// Logout 用户登出
// @Summary 用户登出
// @Description 用户登出，撤销access token和refresh token
// @Tags 认证
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "成功登出"
// @Failure 401 {object} map[string]interface{} "用户未登录"
// @Router /users/logout [post]
func (ac *AuthController) Logout(c *gin.Context) {
	// 从上下文中获取用户信息
	claims := common.GetClaims(c)
	if claims == nil {
		ac.FailAndAbort(c, "用户未登录", nil)
		return
	}

	// 撤销 access token
	tokenString, err := common.GetAccessTokenFromHeader(c)
	if err == nil && tokenString != "" {
		// 尝试撤销access token，即使失败也继续执行
		app.TokenManager.RevokeTokenWithCache(tokenString)
	}

	// 撤销refresh token
	err = app.TokenManager.RevokeRefreshToken(claims.UserID)
	if err != nil {
		ac.FailAndAbort(c, "登出失败", err)
	}

	ac.Success(c, gin.H{
		"message": "登出成功",
	})
}

// GetVerifyImgString 获取验证码图片字符串
// @Summary 获取验证码图片字符串
// @Description 获取验证码图片字符串，返回验证码ID和base64图片
// @Tags 认证
// @Produce json
// @Success 200 {object} map[string]interface{} "成功返回验证码ID和base64图片"
// @Failure 500 {object} map[string]interface{} "生成验证码失败"
// @Router /captcha/verify [get]
func (ac *AuthController) GetVerifyImgString(c *gin.Context) {
	idKeyC, base64stringC, err := captchahelper.GetCaptchaHelper().GetVerifyImgString()
	if err != nil {
		ac.FailAndAbort(c, "生成验证码失败", err)
		return
	}

	ac.Success(c, gin.H{
		"captchaId": idKeyC,
		"image":     base64stringC,
	})
}
