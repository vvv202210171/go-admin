package service

import (
	"net/url"
	"testing"
	"time"
)

const testGoogleSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

// TestMatchGoogleCode 核对标准验证码、相邻时间窗口和无效输入。
// 创建时间：2026-12-11 13:35 +08:00
func TestMatchGoogleCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		now  int64
		ok   bool
	}{
		{"当前窗口", "287082", 59, true},
		{"前一个窗口", "287082", 60, true},
		{"后一个窗口", "287082", 29, true},
		{"已过期", "287082", 90, false},
		{"错误验证码", "111111", 59, false},
		{"缺少验证码", "", 59, false},
		{"非法字符", "２87082", 59, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step, ok := matchGoogleCode(testGoogleSecret, tc.code, time.Unix(tc.now, 0))
			if ok != tc.ok || (ok && step != 1) {
				t.Fatalf("step = %d, valid = %v; want valid = %v", step, ok, tc.ok)
			}
		})
	}
}

// TestUserGoogleSetupTitle 核对验证器账号名使用纯用户名，并保留独立的发行方参数。
// 创建时间：2026-12-11 13:35 +08:00
// 修改时间：2026-12-11 15:05 +08:00
func TestUserGoogleSetupTitle(t *testing.T) {
	setup := newUserGoogleSetup("t001", testGoogleSecret)
	uri, err := url.Parse(setup.Otpauth)
	if err != nil {
		t.Fatal(err)
	}
	if setup.Title != "t001" || uri.Scheme != "otpauth" || uri.Host != "totp" || uri.Path != "/t001" {
		t.Fatalf("unexpected Google Authenticator setup: %+v", setup)
	}
	if uri.Query().Get("issuer") != "XChatManager" || uri.Query().Get("secret") != testGoogleSecret {
		t.Fatalf("unexpected Google Authenticator query: %s", uri.RawQuery)
	}
}
