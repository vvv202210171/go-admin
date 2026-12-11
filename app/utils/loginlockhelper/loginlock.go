package loginlockhelper

import (
	"context"
	"net/netip"
	"strconv"
	"strings"

	"go-admin/app/global/app"
)

const (
	lockPrefix    = "account_locked"
	failurePrefix = "login_fail_count"
	accountSuffix = "_user:"
)

// Account 标识账号的当前 ID 及旧版登录缓存使用的用户名。
// 创建时间：2026-12-11 14:31 +08:00
type Account struct {
	ID       uint
	Username string
}

// SourceKeys 返回单个登录来源的锁定键和失败计数键。零值 ID 使用原用户名键。
// 创建时间：2026-12-11 14:31 +08:00
func SourceKeys(userID uint, username, ip string) (lockKey, failureKey string) {
	suffix := ":" + username + ":" + ip
	if userID != 0 {
		suffix = accountSuffix + strconv.FormatUint(uint64(userID), 10) + ":" + ip
	}
	return lockPrefix + suffix, failurePrefix + suffix
}

// LockedAccounts 汇总当前列表账号在任一来源上的登录锁定状态。
// 创建时间：2026-12-11 14:31 +08:00
func LockedAccounts(ctx context.Context, cache app.CacheInterf, accounts []Account) (map[uint]bool, error) {
	locked := make(map[uint]bool)
	if len(accounts) == 0 {
		return locked, nil
	}
	names := make(map[string]uint, len(accounts))
	ids := make(map[uint]bool, len(accounts))
	for _, account := range accounts {
		names[strings.ToLower(account.Username)] = account.ID
		ids[account.ID] = true
	}
	keys, err := cache.KeysWithPrefix(ctx, lockPrefix)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		id, name := sourceAccount(key, lockPrefix)
		if id == 0 {
			id = names[name]
		}
		if ids[id] {
			locked[id] = true
		}
	}
	return locked, nil
}

// UnlockAccount 删除该账号所有来源的锁定和失败计数，可以安全重复调用。
// 创建时间：2026-12-11 14:31 +08:00
// 修改时间：2026-12-11 14:33 +08:00
func UnlockAccount(ctx context.Context, cache app.CacheInterf, account Account) error {
	name := strings.ToLower(account.Username)
	var toDelete []string
	for _, prefix := range []string{lockPrefix, failurePrefix} {
		keys, err := cache.KeysWithPrefix(ctx, prefix)
		if err != nil {
			return err
		}
		for _, key := range keys {
			id, legacyName := sourceAccount(key, prefix)
			if (id != 0 && id == account.ID) || (legacyName != "" && legacyName == name) {
				toDelete = append(toDelete, key)
			}
		}
	}
	if len(toDelete) == 0 {
		return nil
	}
	return cache.Del(ctx, toDelete...)
}

// sourceAccount 解析账号 ID 或唯一可识别的旧版用户名。
// 旧版以冒号分隔用户名和 IP，分隔位置不唯一时保留旧键自然到期。
// 创建时间：2026-12-11 14:31 +08:00
func sourceAccount(key, prefix string) (uint, string) {
	if source, ok := strings.CutPrefix(key, prefix+accountSuffix); ok {
		idText, _, ok := strings.Cut(source, ":")
		if ok {
			id, err := strconv.ParseUint(idText, 10, strconv.IntSize)
			if err == nil {
				return uint(id), ""
			}
		}
		return 0, ""
	}
	source, ok := strings.CutPrefix(key, prefix+":")
	if !ok {
		return 0, ""
	}
	var name string
	for index, ch := range source {
		if index == 0 || ch != ':' {
			continue
		}
		if _, err := netip.ParseAddr(source[index+1:]); err == nil {
			if name != "" {
				return 0, ""
			}
			name = source[:index]
		}
	}
	return 0, strings.ToLower(name)
}
