package models

import (
	"context"
	"testing"

	"go-admin/app/global/app"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// googleTestConfig 为测试选择内存数据库连接。
// 创建时间：2026-12-11 13:37 +08:00
type googleTestConfig struct{ app.YmlConfigInterf }

// GetString 返回测试使用的数据库类型。
// 创建时间：2026-12-11 13:37 +08:00
func (googleTestConfig) GetString(string) string { return "mysql" }

// TestUserGoogleCredentialLifecycle 验证直接绑定、并发写入保护、换绑和验证码重放。
// 创建时间：2026-12-11 13:37 +08:00
// 修改时间：2026-12-11 13:56 +08:00
func TestUserGoogleCredentialLifecycle(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	prevConfig, prevDB := app.ConfigYml, app.GormDbMysql
	app.ConfigYml, app.GormDbMysql = googleTestConfig{}, db
	t.Cleanup(func() {
		app.ConfigYml, app.GormDbMysql = prevConfig, prevDB
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, EnsureUserGoogleCredentials(ctx))
	require.NoError(t, EnsureUserGoogleCredentials(ctx))

	missing, err := FindUserGoogleCredential(ctx, 1)
	require.NoError(t, err)
	ok, err := SaveUserGoogleBinding(ctx, 1, "old", missing)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = SaveUserGoogleBinding(ctx, 1, "duplicate", missing)
	require.NoError(t, err)
	require.False(t, ok)
	previous, err := FindUserGoogleCredential(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "old", previous.Secret)
	ok, err = ConsumeUserGoogleStep(ctx, previous, 1)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = ConsumeUserGoogleStep(ctx, previous, 1)
	require.NoError(t, err)
	require.False(t, ok)

	ok, err = SaveUserGoogleBinding(ctx, 1, "new", previous)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = SaveUserGoogleBinding(ctx, 1, "stale", previous)
	require.NoError(t, err)
	require.False(t, ok)
	current, err := FindUserGoogleCredential(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "new", current.Secret)
	require.Zero(t, current.LastStep)
	ok, err = ConsumeUserGoogleStep(ctx, previous, 2)
	require.NoError(t, err)
	require.False(t, ok)
	bound, err := FindGoogleBoundUserIDs(ctx, []uint{1, 2})
	require.NoError(t, err)
	require.Equal(t, []uint{1}, bound)

	// 旧版取消确认时可能留下空密钥记录，仍可直接完成首次绑定。
	require.NoError(t, db.Create(&UserGoogleCredential{UserID: 2}).Error)
	unbound, err := FindUserGoogleCredential(ctx, 2)
	require.NoError(t, err)
	ok, err = SaveUserGoogleBinding(ctx, 2, "first", unbound)
	require.NoError(t, err)
	require.True(t, ok)
}
