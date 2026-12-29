package models

import "time"

// 设备码授权状态
const (
	DeviceStatusPending  = "pending"  // 待用户在浏览器中确认
	DeviceStatusApproved = "approved" // 用户已批准，等待设备轮询取走
	DeviceStatusDenied   = "denied"   // 用户拒绝
	DeviceStatusConsumed = "consumed" // 设备已取走授权结果（一次性）
)

// DeviceCode PC 设备码授权会话（RFC 8628 Device Authorization Grant）。
// 设备先以 client 凭据换取 device_code + user_code，用户在任意浏览器打开
// verification_uri 输入 user_code（或点击 verification_uri_complete）完成批准，
// 设备轮询 token / poll 端点取走授权结果。
type DeviceCode struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	DeviceCode   string     `gorm:"uniqueIndex;size:128;not null" json:"-"`
	UserCode     string     `gorm:"index;size:32;not null" json:"user_code"` // 形如 XXXX-XXXX，用户手动输入
	AppID        string     `gorm:"size:64;index;not null" json:"client_id"` // app.AppID
	UserID       uint       `gorm:"default:0;index" json:"user_id"`          // 批准后写入；0 = 待授权
	Scope        string     `gorm:"size:255" json:"scope"`
	Status       string     `gorm:"size:16;default:pending;index" json:"status"`
	LastPolledAt time.Time  `json:"last_polled_at"` // 轮询节流（slow_down）
	ExpiresAt    time.Time  `json:"expires_at"`
	ApprovedAt   *time.Time `json:"approved_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}
