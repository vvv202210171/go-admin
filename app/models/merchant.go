package models

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"go-admin/app/global/app"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// Merchant 商户的第三方接口和谷歌验证器。
// 域名、密钥原先记在 sys_config，启动时迁到这张表。
type Merchant struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	MC           string    `gorm:"column:mc;size:64;uniqueIndex;not null;comment:商户号" json:"mc"`
	Title        string    `gorm:"column:title;size:128;not null;default:'';comment:商户标题" json:"title"`
	BaseURL      string    `gorm:"column:base_url;size:255;not null;default:'';comment:第三方域名" json:"baseUrl"`
	SecretKey    string    `gorm:"column:secret_key;size:128;not null;default:'';comment:第三方密钥" json:"key"`
	GoogleTitle  string    `gorm:"column:google_title;size:128;not null;default:'';comment:谷歌验证器标题" json:"googleTitle"`
	GoogleSecret string    `gorm:"column:google_secret;size:64;not null;default:'';comment:谷歌验证器密钥" json:"-"`
	Remark       string    `gorm:"column:remark;size:500;not null;default:'';comment:备注" json:"remark"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
	GoogleBound  bool      `gorm:"-" json:"googleBound"`
	Otpauth      string    `gorm:"-" json:"otpauth,omitempty"`
}

func (Merchant) TableName() string {
	return "sys_merchant"
}

const merchantTableSQL = `CREATE TABLE IF NOT EXISTS sys_merchant (
  id bigint unsigned NOT NULL AUTO_INCREMENT,
  mc varchar(64) NOT NULL,
  title varchar(128) NOT NULL DEFAULT '',
  base_url varchar(255) NOT NULL DEFAULT '',
  secret_key varchar(128) NOT NULL DEFAULT '',
  google_title varchar(128) NOT NULL DEFAULT '',
  google_secret varchar(64) NOT NULL DEFAULT '',
  remark varchar(500) NOT NULL DEFAULT '',
  created_at datetime NULL,
  updated_at datetime NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_sys_merchant_mc (mc)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`

// EnsureMerchants 建表，并把 sys_config 里的第三方域名和密钥迁进来。已有商户不覆盖。
func EnsureMerchants(c context.Context) error {
	if app.DB() == nil {
		return fmt.Errorf("数据库未就绪")
	}
	db := app.DB().WithContext(c)
	if err := db.Exec(merchantTableSQL).Error; err != nil {
		return err
	}
	if !db.Migrator().HasColumn(&Merchant{}, "Title") {
		if err := db.Migrator().AddColumn(&Merchant{}, "Title"); err != nil {
			var mysqlErr *mysql.MySQLError
			// 聊天服务也会升级商户表，允许它先添加这一列。
			if !errors.As(err, &mysqlErr) || mysqlErr.Number != 1060 {
				return err
			}
		}
	}
	if err := db.Exec("UPDATE sys_merchant SET title = mc WHERE title IS NULL OR title = ''").Error; err != nil {
		return err
	}
	return migrateMerchantConfig(c)
}

func migrateMerchantConfig(c context.Context) error {
	var rows []SysConfig
	if err := app.DB().WithContext(c).Where("code LIKE ?", "partner.im.%").Find(&rows).Error; err != nil {
		return err
	}
	type endpoint struct{ base, key string }
	found := map[string]endpoint{}
	var legacyBase, legacyKey string
	for _, row := range rows {
		code, value := strings.TrimSpace(row.Code), strings.TrimSpace(row.Value)
		switch {
		case code == "partner.im.base_url":
			legacyBase = strings.TrimRight(value, "/")
		case code == "partner.im.key":
			legacyKey = value
		case strings.HasPrefix(code, "partner.im.") && strings.HasSuffix(code, ".base_url"):
			mc := strings.TrimSuffix(strings.TrimPrefix(code, "partner.im."), ".base_url")
			item := found[mc]
			item.base = strings.TrimRight(value, "/")
			found[mc] = item
		case strings.HasPrefix(code, "partner.im.") && strings.HasSuffix(code, ".key"):
			mc := strings.TrimSuffix(strings.TrimPrefix(code, "partner.im."), ".key")
			item := found[mc]
			item.key = value
			found[mc] = item
		}
	}
	if _, ok := found["mc365"]; !ok && (legacyBase != "" || legacyKey != "") {
		found["mc365"] = endpoint{base: legacyBase, key: legacyKey}
	}
	for mc, item := range found {
		mc = strings.ToLower(strings.TrimSpace(mc))
		if !validMerchantMC(mc) {
			continue
		}
		var count int64
		if err := app.DB().WithContext(c).Model(&Merchant{}).Where("mc = ?", mc).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		row := Merchant{
			MC:          mc,
			Title:       mc,
			BaseURL:     item.base,
			SecretKey:   item.key,
			GoogleTitle: "XChat@" + mc,
		}
		if err := app.DB().WithContext(c).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func validMerchantMC(mc string) bool {
	if mc == "" || len(mc) > 64 {
		return false
	}
	for _, r := range mc {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// NormalizeMerchantMC 收成小写商户号。
func NormalizeMerchantMC(mc string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(mc))
	return name, validMerchantMC(name)
}

func (m *Merchant) fillBound() {
	if m == nil {
		return
	}
	secret := strings.TrimSpace(m.GoogleSecret)
	m.GoogleBound = secret != ""
	if m.GoogleBound {
		m.Otpauth = merchantOtpauth(m.MC, secret)
	}
}

// merchantOtpauth 用身份验证器认的格式。标签必须是「签发方:账号」，否则插件扫出来会当成无效代码。
func merchantOtpauth(mc, secret string) string {
	label := url.PathEscape("XChat:" + strings.TrimSpace(mc))
	return fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=%s&algorithm=SHA1&digits=6&period=30", label, secret, url.QueryEscape("XChat"))
}

func ListMerchants(c context.Context, mc string, page, size int) ([]Merchant, int64, error) {
	if err := EnsureMerchants(c); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 10
	}
	q := app.DB().WithContext(c).Model(&Merchant{})
	if mc = strings.TrimSpace(mc); mc != "" {
		q = q.Where("mc LIKE ?", "%"+strings.ToLower(mc)+"%")
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []Merchant
	err := q.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&list).Error
	for i := range list {
		list[i].fillBound()
	}
	return list, total, err
}

func GetMerchant(c context.Context, id uint) (*Merchant, error) {
	if err := EnsureMerchants(c); err != nil {
		return nil, err
	}
	var row Merchant
	err := app.DB().WithContext(c).First(&row, id).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.fillBound()
	return &row, nil
}

func merchantTitle(mc string, input *string) (string, error) {
	if input == nil || strings.TrimSpace(*input) == "" {
		return mc, nil
	}
	title := strings.TrimSpace(*input)
	if utf8.RuneCountInString(title) > 128 {
		return "", fmt.Errorf("商户标题不能超过128个字符")
	}
	return title, nil
}

func CreateMerchant(c context.Context, mc, base, key, remark string, title *string) (*Merchant, error) {
	name, ok := NormalizeMerchantMC(mc)
	if !ok {
		return nil, fmt.Errorf("商户号不合法")
	}
	displayTitle, err := merchantTitle(name, title)
	if err != nil {
		return nil, err
	}
	if err := EnsureMerchants(c); err != nil {
		return nil, err
	}
	var count int64
	if err := app.DB().WithContext(c).Model(&Merchant{}).Where("mc = ?", name).Count(&count).Error; err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, fmt.Errorf("商户号已存在")
	}
	row := Merchant{
		MC:          name,
		Title:       displayTitle,
		BaseURL:     strings.TrimRight(strings.TrimSpace(base), "/"),
		SecretKey:   strings.TrimSpace(key),
		GoogleTitle: "XChat@" + name,
		Remark:      strings.TrimSpace(remark),
	}
	if err := app.DB().WithContext(c).Create(&row).Error; err != nil {
		return nil, err
	}
	row.fillBound()
	return &row, nil
}

func UpdateMerchant(c context.Context, id uint, mc, base, key, googleTitle, remark string, title *string) (*Merchant, error) {
	name, ok := NormalizeMerchantMC(mc)
	if !ok {
		return nil, fmt.Errorf("商户号不合法")
	}
	row, err := GetMerchant(c, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("商户不存在")
	}
	var count int64
	if err = app.DB().WithContext(c).Model(&Merchant{}).Where("mc = ? AND id <> ?", name, id).Count(&count).Error; err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, fmt.Errorf("商户号已存在")
	}
	googleTitle = strings.TrimSpace(googleTitle)
	if googleTitle == "" {
		googleTitle = "XChat@" + name
	}
	updates := map[string]any{
		"mc":           name,
		"base_url":     strings.TrimRight(strings.TrimSpace(base), "/"),
		"secret_key":   strings.TrimSpace(key),
		"google_title": googleTitle,
		"remark":       strings.TrimSpace(remark),
	}
	if title != nil {
		displayTitle, err := merchantTitle(name, title)
		if err != nil {
			return nil, err
		}
		updates["title"] = displayTitle
	}
	if err = app.DB().WithContext(c).Model(row).Updates(updates).Error; err != nil {
		return nil, err
	}
	row.fillBound()
	return row, nil
}

// BindMerchantGoogle 生成谷歌验证器密钥。标题空着时用 XChat@商户号。
func BindMerchantGoogle(c context.Context, id uint, title string) (secret, otpauth string, row *Merchant, err error) {
	row, err = GetMerchant(c, id)
	if err != nil || row == nil {
		if err == nil {
			err = fmt.Errorf("商户不存在")
		}
		return "", "", nil, err
	}
	raw := make([]byte, 20)
	if _, err = rand.Read(raw); err != nil {
		return "", "", nil, err
	}
	secret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	title = strings.TrimSpace(title)
	if title == "" {
		title = "XChat@" + row.MC
	}
	if err = app.DB().WithContext(c).Model(row).Updates(map[string]any{
		"google_secret": secret,
		"google_title":  title,
	}).Error; err != nil {
		return "", "", nil, err
	}
	row.fillBound()
	return secret, row.Otpauth, row, nil
}

// MerchantMenu 是只挂给 admin 和 t001 的商户设置菜单。
func MerchantMenu() *SysMenu {
	return &SysMenu{
		BaseModel: BaseModel{ID: 900000021},
		ParentID:  0,
		Path:      "/merchant",
		Name:      "MerchantSetting",
		Component: "merchant/merchant",
		Title:     "merchant-setting",
		Icon:      "IconSettings",
		Sort:      3,
		Type:      2,
	}
}

// MerchantTOTP 供测试核对算法。谷歌验证器是 30 秒、6 位。
func MerchantTOTP(secret string, at time.Time) string {
	raw := strings.ToUpper(strings.TrimSpace(secret))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(raw)
	if err != nil {
		return ""
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(at.Unix()/30))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", bin%1000000)
}
