package models

import "time"

// SAMLSessionParticipant SAML IdP 单点登出（SLO）的会话参与者记录：
// 本平台某 OIDC 会话曾向哪个 SP 签发过断言（NameID / SessionIndex）。
//
// crewjam SessionParticipantTracker 契约：SP 发来 LogoutRequest 时，
// IdP 据此向该会话关联的其他 SP 传播 LogoutRequest，随后销毁会话；
// 传播所需的 NameID / SessionIndex 即签发断言时记录的值。
type SAMLSessionParticipant struct {
	ID        uint   `gorm:"primaryKey" json:"id"`
	// SessionID 本平台 OIDC 会话 ID（oauthgo_session Cookie 值）
	SessionID string `gorm:"size:128;index:idx_saml_participant_session_entity,unique" json:"session_id"`
	UserID    uint   `gorm:"index" json:"user_id"`
	// EntityID SP 唯一标识（= participants.ServiceProviderID）
	EntityID    string `gorm:"size:255;index:idx_saml_participant_session_entity,unique" json:"entity_id"`
	NameID      string `gorm:"size:255" json:"name_id"`
	NameIDFormat string `gorm:"size:128" json:"name_id_format"`
	// SessionIndex 断言 AuthnStatement 的 SessionIndex（本平台取会话 ID）
	SessionIndex string `gorm:"size:128" json:"session_index"`
	CreatedAt    time.Time `json:"created_at"`
}
