package models

// SystemConfig 接收系统配置和可选的演示账号设置。
// 修改时间：2026-12-11 13:39 +08:00
type SystemConfig struct {
	SystemLogo      string  `json:"systemLogo" yaml:"SystemLogo"`
	SystemIcon      string  `json:"systemIcon" yaml:"SystemIcon"`
	SystemName      string  `json:"systemName" yaml:"SystemName"`
	SystemCopyright string  `json:"systemCopyright" yaml:"SystemCopyright"`
	SystemRecordNo  string  `json:"systemRecordNo" yaml:"SystemRecordNo"`
	DefaultUsername *string `json:"defaultUsername" yaml:"DefaultUsername"`
	DefaultPassword *string `json:"defaultPassword" yaml:"DefaultPassword"`
}

type SafeConfig struct {
	LoginLockThreshold int  `json:"loginLockThreshold" yaml:"LoginLockThreshold"`
	LoginLockExpire    int  `json:"loginLockExpire" yaml:"LoginLockExpire"`
	LoginLockDuration  int  `json:"loginLockDuration" yaml:"LoginLockDuration"`
	MinPasswordLength  int  `json:"minPasswordLength" yaml:"MinPasswordLength"`
	RequireSpecialChar bool `json:"requireSpecialChar" yaml:"RequireSpecialChar"`
}

// CaptchaConfig 接收图片验证码和后台谷歌验证码的配置。
// 修改时间：2026-12-11 13:39 +08:00
type CaptchaConfig struct {
	Open       bool  `json:"open" yaml:"open"`
	Length     int   `json:"length" yaml:"length"`
	GoogleOpen *bool `json:"googleOpen" yaml:"googleopen"`
}

// ConfigRequest 配置请求参数
type ConfigRequest struct {
	System  SystemConfig  `json:"system" yaml:"System"`
	Safe    SafeConfig    `json:"safe" yaml:"Safe"`
	Captcha CaptchaConfig `json:"captcha" yaml:"Captcha"`
}
