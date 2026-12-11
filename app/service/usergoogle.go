package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"net/url"
	"time"

	"go-admin/app/models"
	"go-admin/app/utils/sysconfighelper"
	"go-admin/app/utils/totphelper"

	"gorm.io/gorm"
)

const userGoogleIssuer = "XChatManager"

var (
	ErrGoogleNotBound       = errors.New("该账号未绑定谷歌验证器，请联系管理员")
	ErrGoogleCodeInvalid    = errors.New("谷歌验证码错误、已过期或已使用")
	ErrGoogleBindingChanged = errors.New("绑定状态已变化，请刷新账号列表后重试")
)

// UserGoogleSetup 返回供扫码添加已绑定验证器的标题和链接。
// 创建时间：2026-12-11 13:38 +08:00
// 修改时间：2026-12-11 13:55 +08:00
type UserGoogleSetup struct {
	Title   string `json:"title"`
	Otpauth string `json:"otpauth"`
}

// newUserGoogleSetup 按后台名称和账号用户名生成谷歌验证器标题及绑定链接。
// 创建时间：2026-12-11 13:38 +08:00
func newUserGoogleSetup(username, secret string) UserGoogleSetup {
	title := userGoogleIssuer + "@" + username
	query := url.Values{"secret": {secret}, "issuer": {userGoogleIssuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return UserGoogleSetup{Title: title, Otpauth: "otpauth://totp/" + url.PathEscape(title) + "?" + query.Encode()}
}

// matchGoogleCode 返回当前或相邻时间窗口内匹配的时间步，验证码保留前导零。
// 创建时间：2026-12-11 13:38 +08:00
func matchGoogleCode(secret, code string, now time.Time) (int64, bool) {
	if len(code) != 6 || secret == "" {
		return 0, false
	}
	current := now.Unix() / totphelper.PeriodSeconds
	for _, step := range []int64{current, current - 1, current + 1} {
		expected := totphelper.Code(secret, time.Unix(step*totphelper.PeriodSeconds, 0))
		if subtle.ConstantTimeCompare([]byte(code), []byte(expected)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// BindUserGoogle 保存新验证器，并要求已绑定账号显式确认换绑。
// 创建时间：2026-12-11 13:38 +08:00
// 修改时间：2026-12-11 14:31 +08:00
func BindUserGoogle(ctx context.Context, userID uint, rebind bool, scope func(*gorm.DB) *gorm.DB) (UserGoogleSetup, error) {
	user, err := findManagedUser(ctx, userID, scope)
	if err != nil {
		return UserGoogleSetup{}, err
	}
	previous, err := models.FindUserGoogleCredential(ctx, userID)
	if err != nil {
		return UserGoogleSetup{}, err
	}
	if (previous.Secret != "") != rebind {
		return UserGoogleSetup{}, ErrGoogleBindingChanged
	}
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return UserGoogleSetup{}, err
	}
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:])
	saved, err := models.SaveUserGoogleBinding(ctx, userID, secret, previous)
	if err != nil {
		return UserGoogleSetup{}, err
	}
	if !saved {
		return UserGoogleSetup{}, ErrGoogleBindingChanged
	}
	return newUserGoogleSetup(user.Username, secret), nil
}

// ListUserGoogleQRCodes 生成指定账号当前生效的二维码链接，并按账号 ID 返回。
// 创建时间：2026-12-11 14:02 +08:00
func ListUserGoogleQRCodes(ctx context.Context, ids []uint, scope func(*gorm.DB) *gorm.DB) (map[uint]UserGoogleSetup, error) {
	records, err := models.FindUserGoogleQRCodeRecords(ctx, ids, scope)
	if err != nil {
		return nil, err
	}
	codes := make(map[uint]UserGoogleSetup, len(records))
	for _, record := range records {
		codes[record.UserID] = newUserGoogleSetup(record.Username, record.Secret)
	}
	return codes, nil
}

// VerifyUserGoogleLogin 在系统开关启用时校验并消耗登录验证码，以阻止重复使用。
// 创建时间：2026-12-11 13:38 +08:00
func VerifyUserGoogleLogin(ctx context.Context, userID uint, code string) error {
	if !sysconfighelper.Instance().GetBool(sysconfighelper.CodeGoogleCaptchaOpen) {
		return nil
	}
	credential, err := models.FindUserGoogleCredential(ctx, userID)
	if err != nil {
		return err
	}
	if credential.Secret == "" {
		return ErrGoogleNotBound
	}
	step, ok := matchGoogleCode(credential.Secret, code, time.Now())
	if !ok || step <= credential.LastStep {
		return ErrGoogleCodeInvalid
	}
	consumed, err := models.ConsumeUserGoogleStep(ctx, credential, step)
	if err != nil {
		return err
	}
	if !consumed {
		return ErrGoogleCodeInvalid
	}
	return nil
}
