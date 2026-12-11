package service

import (
	"context"
	"errors"

	"go-admin/app/global/app"
	"go-admin/app/models"
	"go-admin/app/utils/gormhelper"
	"go-admin/app/utils/loginlockhelper"
	"go-admin/app/utils/sysconfighelper"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

var ErrManagedUserNotFound = errors.New("账号不存在或无权操作")

// findManagedUser 确认目标账号存在且属于当前管理员可操作的租户范围。
// 创建时间：2026-12-11 13:38 +08:00
// 修改时间：2026-12-11 14:31 +08:00
func findManagedUser(ctx context.Context, userID uint, scope func(*gorm.DB) *gorm.DB) (*models.User, error) {
	user := models.NewUser()
	if err := user.Find(ctx, scope, func(db *gorm.DB) *gorm.DB {
		return gormhelper.ForceWrite(db).Select("id", "username").Where("id = ?", userID)
	}); err != nil {
		return nil, err
	}
	if user.IsEmpty() {
		return nil, ErrManagedUserNotFound
	}
	return user, nil
}

// AccountSecurityStatus 在账号列表中附加验证器绑定状态和登录锁定状态。
// 创建时间：2026-12-11 13:43 +08:00
// 修改时间：2026-12-11 14:31 +08:00
type AccountSecurityStatus struct {
	*models.User
	GoogleBound bool `json:"googleBound"`
	LoginLocked bool `json:"loginLocked"`
}

// LoadAccountSecurityStatus 批量获取当前页的验证器绑定状态和登录锁定状态。
// 创建时间：2026-12-11 13:38 +08:00
// 修改时间：2026-12-11 14:31 +08:00
func LoadAccountSecurityStatus(ctx context.Context, users models.UserList) ([]AccountSecurityStatus, error) {
	accounts := make([]AccountSecurityStatus, 0, len(users))
	if len(users) == 0 {
		return accounts, nil
	}
	ids := make([]uint, 0, len(users))
	lockAccounts := make([]loginlockhelper.Account, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
		lockAccounts = append(lockAccounts, loginlockhelper.Account{ID: user.ID, Username: user.Username})
	}
	bound, err := models.FindGoogleBoundUserIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	boundByID := make(map[uint]bool, len(bound))
	for _, id := range bound {
		boundByID[id] = true
	}
	var locked map[uint]bool
	if sysconfighelper.Instance().GetInt(sysconfighelper.CodeLoginLockThreshold) > 0 {
		locked, err = loginlockhelper.LockedAccounts(ctx, app.Cache, lockAccounts)
		if err != nil {
			app.ZapLog.Warn("查询账号登录锁定状态失败", zap.Error(err))
		}
	}
	for _, user := range users {
		accounts = append(accounts, AccountSecurityStatus{
			User: user, GoogleBound: boundByID[user.ID], LoginLocked: locked[user.ID],
		})
	}
	return accounts, nil
}

// UnlockUserLogin 清除租户范围内目标账号的登录锁定与失败计数。
// 创建时间：2026-12-11 14:31 +08:00
func UnlockUserLogin(ctx context.Context, userID uint, scope func(*gorm.DB) *gorm.DB) error {
	user, err := findManagedUser(ctx, userID, scope)
	if err != nil {
		return err
	}
	return loginlockhelper.UnlockAccount(ctx, app.Cache, loginlockhelper.Account{ID: user.ID, Username: user.Username})
}
