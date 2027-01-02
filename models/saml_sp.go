package models

import "time"

// SAMLSP 注册到本平台 SAML IdP 的服务提供方（SP）。
//
// 一个 SAML SP 即一个通过 SAML 2.0 Web Browser SSO 接入的下游应用：
// 用户在 SP 侧点登录 → 302 到本平台 /saml/sso（SAMLRequest）→
// 已登录直接签发断言、未登录走本平台登录页 → 签发签名 Response（HTTP-POST）回 SP 的 ACS。
type SAMLSP struct {
	ID     uint   `gorm:"primaryKey" json:"id"`
	OwnerID uint  `gorm:"index;default:0" json:"owner_id"`
	Name   string `gorm:"size:128;not null" json:"name"`
	// EntityID SP 唯一标识（SP metadata 的 entityID，AuthnRequest 的 Issuer），
	// IdP 侧据此识别 SP 并校验断言 Audience
	EntityID string `gorm:"uniqueIndex;size:255;not null" json:"entity_id"`
	// ACSURL 断言消费服务地址（Response POST 的目标），必须 https（本地调试可为 http）
	ACSURL string `gorm:"size:255;not null" json:"acs_url"`
	// SLOURL SP 的 SingleLogoutService 地址（可选）：配置后 IdP metadata 声明该 SP
	// 支持单点登出，SP 可向 /saml/slo 发 LogoutRequest，IdP 也会向该地址传播登出
	SLOURL string `gorm:"size:255" json:"slo_url"`
	// NameIDFormat 签发断言的 NameID 格式（空 = unspecified）
	NameIDFormat string `gorm:"size:128;default:urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified" json:"name_id_format"`
	// Attributes 断言附加属性映射（JSON 对象：SAML 属性名 -> 用户字段名，
	// 可选字段 username/nickname/email/avatar/role；留空用默认集）
	Attributes string `gorm:"type:text" json:"-"`
	// SpCert SP 签名证书（PEM，可选）：SP 对 AuthnRequest 签名时 IdP 用它验签；
	// 未配置时 SP 应以 Redirect binding 不签名方式发起
	SpCert   string    `gorm:"type:text" json:"-"`
	Enabled  bool      `gorm:"default:true" json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
