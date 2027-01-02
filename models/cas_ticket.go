package models

import "time"

// CASTicket CAS 服务端签发的 Service Ticket（ST）。
//
// CAS 协议核心票据：用户在 /cas/login 完成登录后，OauthGo 以
// 302 service?ticket=ST-xxx 的方式把 ST 发给客户端应用（CAS Client），
// 客户端拿着 ST 到 /cas/serviceValidate（或 p3）换用户身份。
//
// CAS 规范要求 ST 一次性且短时效：validate 成功即标记 Used，
// 重复/过期校验返回 INVALID_TICKET。
type CASTicket struct {
	ID string `gorm:"primaryKey;size:64" json:"id"`
	// Service 发起登录的客户端服务地址（逐字节精确匹配白名单）
	Service string `gorm:"size:255;index" json:"service"`
	UserID  uint   `gorm:"index" json:"user_id"`
	// SessionID 签发时对应的本平台 OIDC 会话，用于单点登出（Single Sign-Out）
	// 时反查该会话已发放的所有 service
	SessionID string    `gorm:"size:128;index" json:"session_id"`
	Used      bool      `gorm:"default:false" json:"used"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}
