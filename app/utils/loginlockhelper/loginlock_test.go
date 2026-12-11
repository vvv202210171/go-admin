package loginlockhelper

import (
	"testing"
	"time"

	"go-admin/app/utils/cachehelper"

	"github.com/stretchr/testify/require"
)

// TestUnlockAccount 验证可跨来源解除账号锁定，同时保留其他账号的锁定记录。
// 创建时间：2026-12-11 14:30 +08:00
func TestUnlockAccount(t *testing.T) {
	ctx := t.Context()
	cache := cachehelper.NewMemoryHelper()
	t.Cleanup(func() { require.NoError(t, cache.Close()) })
	first := Account{ID: 5, Username: "vvv"}
	second := Account{ID: 6, Username: "vvv-other"}
	firstKey, firstFailure := SourceKeys(first.ID, first.Username, "127.0.0.1")
	secondIPKey, secondIPFailure := SourceKeys(first.ID, first.Username, "2001:db8::1")
	legacyKey, legacyFailure := SourceKeys(0, "VVV", "::1")
	otherKey, otherFailure := SourceKeys(second.ID, second.Username, "127.0.0.1")
	for _, key := range []string{firstKey, firstFailure, secondIPKey, secondIPFailure, legacyKey, legacyFailure, otherKey, otherFailure} {
		require.NoError(t, cache.Set(ctx, key, "1", time.Minute))
	}

	locked, err := LockedAccounts(ctx, cache, []Account{first, second})
	require.NoError(t, err)
	require.True(t, locked[first.ID])
	require.True(t, locked[second.ID])
	require.NoError(t, UnlockAccount(ctx, cache, first))
	require.NoError(t, UnlockAccount(ctx, cache, first))
	locked, err = LockedAccounts(ctx, cache, []Account{first, second})
	require.NoError(t, err)
	require.False(t, locked[first.ID])
	require.True(t, locked[second.ID])
	remaining, err := cache.Exists(ctx, firstFailure, secondIPFailure, legacyFailure)
	require.NoError(t, err)
	require.Zero(t, remaining)
	otherRemaining, err := cache.Exists(ctx, otherKey, otherFailure)
	require.NoError(t, err)
	require.Equal(t, int64(2), otherRemaining)
}
