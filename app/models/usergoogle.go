package models

import (
	"context"
	"errors"

	"go-admin/app/global/app"
	"go-admin/app/utils/gormhelper"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// UserGoogleCredential 保存账号当前的谷歌验证器绑定和最近使用的验证码时间步。
// 创建时间：2026-12-11 13:36 +08:00
// 修改时间：2026-12-11 13:55 +08:00
type UserGoogleCredential struct {
	UserID   uint   `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Secret   string `gorm:"size:32;not null;default:''" json:"-"`
	LastStep int64  `gorm:"not null;default:0" json:"-"`
}

// TableName 返回后台账号的谷歌验证器表名。
// 创建时间：2026-12-11 13:36 +08:00
func (UserGoogleCredential) TableName() string {
	return "sys_user_google_credentials"
}

// EnsureUserGoogleCredentials 在主库创建缺失的验证器表。
// 创建时间：2026-12-11 13:36 +08:00
// 修改时间：2026-12-11 13:44 +08:00
func EnsureUserGoogleCredentials(ctx context.Context) error {
	migrator := userGoogleDB(ctx).Migrator()
	if migrator.HasTable(&UserGoogleCredential{}) {
		return nil
	}
	if err := migrator.CreateTable(&UserGoogleCredential{}); err != nil && !migrator.HasTable(&UserGoogleCredential{}) {
		return err
	}
	return nil
}

// userGoogleDB 使用主库读取最新绑定，并关闭 SQL 日志以保护密钥参数。
// 创建时间：2026-12-11 13:36 +08:00
// 修改时间：2026-12-11 13:44 +08:00
func userGoogleDB(ctx context.Context) *gorm.DB {
	db := app.DB().WithContext(ctx)
	return gormhelper.ForceWrite(db.Session(&gorm.Session{Logger: db.Logger.LogMode(logger.Silent)}))
}

// FindUserGoogleCredential 读取指定用户的验证器记录，未录入时返回零值。
// 创建时间：2026-12-11 13:36 +08:00
func FindUserGoogleCredential(ctx context.Context, userID uint) (UserGoogleCredential, error) {
	var credential UserGoogleCredential
	err := userGoogleDB(ctx).Take(&credential, &UserGoogleCredential{UserID: userID}).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return credential, err
}

// FindGoogleBoundUserIDs 批量查询已绑定的用户 ID，不读取验证器密钥。
// 创建时间：2026-12-11 13:36 +08:00
func FindGoogleBoundUserIDs(ctx context.Context, userIDs []uint) ([]uint, error) {
	var bound []uint
	err := userGoogleDB(ctx).Model(&UserGoogleCredential{}).
		Where("user_id IN ?", userIDs).Where("secret <> ?", "").Pluck("user_id", &bound).Error
	return bound, err
}

// UserGoogleQRCodeRecord 保存生成账号二维码所需的数据库查询结果。
// 创建时间：2026-12-11 14:02 +08:00
type UserGoogleQRCodeRecord struct {
	UserID   uint
	Username string
	Secret   string `json:"-"`
}

// FindUserGoogleQRCodeRecords 批量读取租户范围内已绑定账号的二维码数据。
// 创建时间：2026-12-11 14:02 +08:00
func FindUserGoogleQRCodeRecords(ctx context.Context, ids []uint, scope func(*gorm.DB) *gorm.DB) ([]UserGoogleQRCodeRecord, error) {
	var records []UserGoogleQRCodeRecord
	err := userGoogleDB(ctx).Model(&User{}).Scopes(scope).
		Select("sys_users.id AS user_id, sys_users.username, google.secret").
		Joins("JOIN sys_user_google_credentials AS google ON google.user_id = sys_users.id").
		Where("sys_users.id IN ? AND google.secret <> ?", ids, "").Scan(&records).Error
	return records, err
}

// SaveUserGoogleBinding 在原绑定未被其他请求改动时生效新密钥，并重置使用记录。
// 创建时间：2026-12-11 13:55 +08:00
func SaveUserGoogleBinding(ctx context.Context, userID uint, secret string, previous UserGoogleCredential) (bool, error) {
	db := userGoogleDB(ctx)
	if previous.UserID == 0 {
		result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&UserGoogleCredential{UserID: userID, Secret: secret})
		return result.RowsAffected == 1, result.Error
	}
	result := db.Model(&UserGoogleCredential{}).Where("user_id = ? AND secret = ?", userID, previous.Secret).
		Updates(map[string]any{"secret": secret, "last_step": 0})
	return result.RowsAffected == 1, result.Error
}

// ConsumeUserGoogleStep 仅在密钥仍生效且时间步尚未使用时记录一次成功校验。
// 创建时间：2026-12-11 13:36 +08:00
func ConsumeUserGoogleStep(ctx context.Context, credential UserGoogleCredential, step int64) (bool, error) {
	result := userGoogleDB(ctx).Model(&UserGoogleCredential{}).
		Where(&UserGoogleCredential{UserID: credential.UserID, Secret: credential.Secret}).
		Where("last_step < ?", step).Update("last_step", step)
	return result.RowsAffected == 1, result.Error
}
