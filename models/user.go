package models

import "time"

// User 用户
type User struct {
	ID          uint   `gorm:"primaryKey" json:"id"`
	Username    string `gorm:"uniqueIndex;size:64;not null" json:"username"`
	Nickname    string `gorm:"size:64" json:"nickname"`
	Avatar      string `gorm:"size:512" json:"avatar"`
	Password    string `gorm:"size:255;not null" json:"-"`
	PasswordSet bool   `json:"password_set"` // 是否设置了真实密码（第三方注册用户为 false）
	Email       string `gorm:"size:128" json:"email"`
	Phone       string `gorm:"size:32" json:"phone"`
	Role        string `gorm:"size:32;default:user" json:"role"` // admin / user
	// TokenVersion 令牌版本：改密、管理员重置密码或变更角色时自增，
	// 使此前签发的 JWT 立即失效（否则被盗令牌在 24 小时内仍有效）
	TokenVersion int `gorm:"default:0" json:"-"`
	// Watched 是否处于重点监控：越权访问（403）会被自动标记，
	// 便于管理员在安全中心持续关注可疑账号
	Watched      bool       `gorm:"default:false;index" json:"watched"`
	WatchReason  string     `gorm:"size:255" json:"watch_reason"`
	LastDeniedAt *time.Time `json:"last_denied_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`

	ProviderAccounts []ProviderAccount `gorm:"foreignKey:UserID" json:"provider_accounts,omitempty"`
}
