package models

import "time"

// Ban 访问封禁记录。
//
// Kind:
//   - ip   ：按客户端 IP 封禁（未认证也可拦截）
//   - user ：按用户封禁（登录、已签发令牌、第三方登录都会被拒）
//
// Target 对 ip 是 IP 字符串，对 user 是用户 ID 的十进制字符串。
type Ban struct {
	ID        uint       `gorm:"primaryKey" json:"id"`
	Kind      string     `gorm:"size:16;uniqueIndex:idx_ban_kind_target;not null" json:"kind"`
	Target    string     `gorm:"size:128;uniqueIndex:idx_ban_kind_target;not null" json:"target"`
	Reason    string     `gorm:"size:255" json:"reason"`
	CreatedBy uint       `json:"created_by"`
	ExpiresAt *time.Time `json:"expires_at"` // nil 表示永久封禁
	CreatedAt time.Time  `json:"created_at"`
}

// Active 判断封禁是否仍在有效期内
func (b Ban) Active(now time.Time) bool {
	return b.ExpiresAt == nil || b.ExpiresAt.After(now)
}
