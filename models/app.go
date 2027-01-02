package models

import "time"

// App 目标站点（使用本平台第三方登录服务的应用）
type App struct {
	ID        uint   `gorm:"primaryKey" json:"id"`
	OwnerID   uint   `gorm:"index" json:"owner_id"`
	Name      string `gorm:"size:128;not null" json:"name"`
	// Platforms 服务平台集合（JSON 数组：web / ios / android / harmonyos / pc），
	// 一个应用可同时服务多个平台（如 Web + Android 混合站点）。
	// Platform 保留为首平台（兼容旧字段与展示），新逻辑一律以 Platforms 为准。
	Platforms   string    `gorm:"type:text" json:"-"`
	Platform    string    `gorm:"size:64;default:web" json:"platform"` // 首平台（兼容字段，= Platforms[0]）
	AppID       string    `gorm:"uniqueIndex;size:64;not null" json:"appid"`
	AppKey      string    `gorm:"size:128" json:"app_key"`
	Mode        string    `gorm:"size:16;default:compat" json:"mode"` // rainbow 仅彩虹协议 / rest 仅 REST / oauth2 仅 OAuth2/OIDC / compat 兼容
	Types       string    `gorm:"type:text" json:"-"`                 // JSON 数组：该目标站点支持的登录类型（provider name）
	Domains     string    `gorm:"type:text" json:"domains"`           // 回调白名单域名（每行一个，区分子域名，Web 平台使用）
	Schemes     string    `gorm:"type:text" json:"schemes"`           // 自定义 scheme 白名单（每行一个，iOS/Android/HarmonyOS/PC scheme 回跳使用，如 myapp）
	RedirectURIs string   `gorm:"type:text" json:"redirect_uris"`     // OAuth2/OIDC 回调地址白名单（JSON 数组，按 scheme+host+path 匹配，忽略 query；移动端可填 scheme:// 回调）
	SampleParams string   `gorm:"type:text" json:"sample_params"`     // 接入示例参数（JSON 对象）：接入方自带参数的样例值，仅用于生成接入文档示例，不参与校验
	// CASServices CAS 协议接入的 service 白名单（JSON 数组，每项为一个完整 URL）。
	// CAS 规范要求 service 逐字节精确匹配（含 query），不命中白名单的登录/校验请求一律拒绝
	CASServices   string    `gorm:"type:text" json:"-"`                 // JSON 数组（输出经 appView 解析为 cas_services）
	EnableRefresh bool      `gorm:"default:false" json:"enable_refresh"` // OAuth2 是否签发 refresh_token
	Status      int       `gorm:"default:1" json:"status"`             // 1 启用 / 0 禁用
	// 应用审核（普通用户创建/关键修改时进入 pending，管理员审核通过后生效）：
	// ReviewStatus 为空表示无需审核（存量应用与管理员创建），语义等同 approved
	ReviewStatus string     `gorm:"size:16;default:''" json:"-"`         // '' | pending | approved | rejected
	ReviewNote   string     `gorm:"type:text" json:"-"`                  // 驳回原因 / 审核备注
	ReviewedBy   uint       `json:"-"`                                   // 审核人用户 ID
	ReviewedAt   *time.Time `json:"-"`                                   // 审核时间
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}
