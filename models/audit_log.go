package models

import "time"

// AuditLog 操作与安全审计日志。
//
// 记录两类事件：
//   - 操作：所有写操作（创建/修改/删除/登录/改密/绑定等），成功与失败都记；
//   - 安全：越权访问（401/403）、限流命中（429）、协议签名/密钥校验失败、封禁拦截等。
//
// 请求参数只保存脱敏后的副本（密码/令牌/密钥/验证码等按键名打码），
// 且长度受限，避免把敏感数据或超大请求体写进日志。
type AuditLog struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	UserID     uint      `gorm:"index" json:"user_id"`          // 0 表示未认证
	Username   string    `gorm:"size:64;index" json:"username"` // 冗余用户名，便于用户删除后仍可追溯
	Action     string    `gorm:"size:64;index" json:"action"`   // 如 app.create / security.forbidden
	Result     string    `gorm:"size:16;index" json:"result"`   // success / failed / denied / rate_limited
	Security   bool      `gorm:"index" json:"security"`         // 是否安全事件
	Level      string    `gorm:"size:16" json:"level"`          // high / warn / info
	Method     string    `gorm:"size:8" json:"method"`
	Path       string    `gorm:"size:255" json:"path"`
	Resource   string    `gorm:"size:64" json:"resource"`
	ResourceID string    `gorm:"size:64" json:"resource_id"`
	IP         string    `gorm:"size:64;index" json:"ip"`
	UserAgent  string    `gorm:"size:255" json:"user_agent"`
	Params     string    `gorm:"size:1024" json:"params"` // 脱敏后的 query + body
	Status     int       `json:"status"`
	Message    string    `gorm:"size:512" json:"message"`
	CreatedAt  time.Time `gorm:"index" json:"created_at"`
}
