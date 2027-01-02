package handlers

import (
	"net/http"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// sessionFromCookie 从请求读取并校验 OIDC 登录会话；无效返回 nil
func sessionFromCookie(c *gin.Context) *models.UserSession {
	ck, err := c.Cookie(services.SessionCookieName)
	if err != nil || ck == "" {
		return nil
	}
	return services.ValidateSession(ck)
}

// setSessionCookie 下发会话 Cookie（HttpOnly + SameSite=Lax；HTTPS 部署时附加 Secure）
func setSessionCookie(c *gin.Context, sessionID string, expires time.Time) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     services.SessionCookieName,
		Value:    sessionID,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   services.SessionCookieSecure() || c.Request.TLS != nil,
	})
}

// setAccountsCookie 下发多账户切换辅助 Cookie（HttpOnly，保存可切换会话 ID 列表）
func setAccountsCookie(c *gin.Context, ids []string, expires time.Time) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     services.AccountsCookieName,
		Value:    services.SerializeAccountCookie(ids),
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   services.SessionCookieSecure() || c.Request.TLS != nil,
	})
}

// clearSessionCookie 清除会话 Cookie
func clearSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     services.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   services.SessionCookieSecure() || c.Request.TLS != nil,
	})
}

// clearAccountsCookie 清除多账户切换辅助 Cookie
func clearAccountsCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     services.AccountsCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   services.SessionCookieSecure() || c.Request.TLS != nil,
	})
}

// accountIDs 读取辅助列表并剔除其中已失效的会话（返回过滤后的 ID）
func accountIDs(c *gin.Context) []string {
	raw, err := c.Cookie(services.AccountsCookieName)
	if err != nil {
		return nil
	}
	ids := services.ParseAccountCookie(raw)
	out := ids[:0:0]
	for _, id := range ids {
		if services.ValidateSession(id) != nil {
			out = append(out, id)
		}
	}
	return out
}

// establishSession 建立新会话并下发 Cookie（登录时调用）。
// 多账户模式：
//   - 旧主会话属于同一用户时轮换删除（防止同一账户重复登录堆积会话）；
//   - 旧主会话属于其他用户时保留（支持一个浏览器切换多个账户）；
//   - 新会话 ID 追加进多账户辅助列表（去重、FIFO 上限剔除）。
func establishSession(c *gin.Context, userID uint) {
	expires := time.Now().Add(services.SessionTTL)
	ids := accountIDs(c)

	if old, err := c.Cookie(services.SessionCookieName); err == nil && old != "" {
		var oldSess models.UserSession
		if err := database.DB.First(&oldSess, "id = ?", old).Error; err == nil && oldSess.UserID == userID {
			// 同一账户重复登录：轮换旧会话，避免堆积
			services.DeleteSession(old)
		}
	}

	id, err := services.CreateSession(userID, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		return // 会话建立失败不阻断登录主流程
	}
	// 维护辅助列表：追加新会话（去重），FIFO 保持上限
	kept := make([]string, 0, services.MaxSwitchAccounts)
	for _, sid := range ids {
		if sid == id {
			continue
		}
		kept = append(kept, sid)
	}
	kept = append(kept, id)
	if len(kept) > services.MaxSwitchAccounts {
		kept = kept[len(kept)-services.MaxSwitchAccounts:]
	}
	setSessionCookie(c, id, expires)
	setAccountsCookie(c, kept, expires)
}

// RevokeAllCredentials 一键吊销当前用户的全部登录凭证：
//   - 删除所有在线会话（所有设备立即退出）；
//   - token_version 自增，此前签发的所有 JWT 立即失效；
//   - 清除当前浏览器的会话 Cookie。
//
// 第三方绑定与 Passkey 不删除（它们用于重新登录），仅吊销「已登录状态」。
func RevokeAllCredentials(c *gin.Context) {
	uid := currentUserID(c)
	if uid == 0 {
		utils.FailUnauthorized(c)
		return
	}

	services.DeleteUserSessions(uid)
	if err := database.DB.Model(&models.User{}).Where("id = ?", uid).
		Update("token_version", gorm.Expr("token_version + 1")).Error; err != nil {
		utils.FailInternal(c, "吊销失败")
		return
	}
	clearSessionCookie(c)
	// 多账户辅助列表：仅移除属于当前用户的会话，其他账户保留（跨账户切换不受影响）
	if ids := accountIDs(c); len(ids) > 0 {
		kept := make([]string, 0, len(ids))
		for _, sid := range ids {
			var s models.UserSession
			if err := database.DB.First(&s, "id = ?", sid).Error; err == nil {
				if s.UserID == uid {
					services.DeleteSession(sid)
					continue
				}
			} else {
				continue // 已失效直接移出
			}
			kept = append(kept, sid)
		}
		if len(kept) > 0 {
			setAccountsCookie(c, kept, time.Now().Add(services.SessionTTL))
		} else {
			clearAccountsCookie(c)
		}
	}
	utils.SuccessMsg(c, "已吊销全部登录凭证，请重新登录")
}

// Logout 退出登录：吊销 OIDC 会话并清除 Cookie（会话 Cookie 即凭据，无需 JWT）。
// 多账户模式：仅移除当前会话，其他账户保留在切换列表中。
// POST /api/auth/logout
func Logout(c *gin.Context) {
	if old, err := c.Cookie(services.SessionCookieName); err == nil && old != "" {
		services.DeleteSession(old)
		// CAS Single Sign-Out：向该会话发放过 ST 的 client 发送登出通知（异步）
		services.CASSignOutSession(old)
	}
	clearSessionCookie(c)
	if ids := accountIDs(c); len(ids) > 0 {
		setAccountsCookie(c, ids, time.Now().Add(services.SessionTTL))
	} else {
		clearAccountsCookie(c)
	}
	utils.SuccessMsg(c, "已退出登录")
}

// ListSessions 当前用户的有效会话列表（用户中心「在线会话」）
// GET /api/auth/sessions
func ListSessions(c *gin.Context) {
	userID, _ := c.Get("user_id")
	uid, _ := userID.(uint)
	list, err := services.ListUserSessions(uid)
	if err != nil {
		utils.FailInternal(c, "查询失败")
		return
	}
	current, _ := c.Cookie(services.SessionCookieName)
	items := make([]gin.H, 0, len(list))
	for _, s := range list {
		items = append(items, gin.H{
			"id":           s.ID,
			"ip":           s.IP,
			"user_agent":   s.UserAgent,
			"created_at":   s.CreatedAt,
			"last_used_at": s.LastUsedAt,
			"expires_at":   s.ExpiresAt,
			"current":      s.ID == current,
		})
	}
	utils.Success(c, gin.H{"list": items})
}

// RevokeSession 吊销当前用户的一条会话
// DELETE /api/auth/sessions/:id
func RevokeSession(c *gin.Context) {
	userID, _ := c.Get("user_id")
	uid, _ := userID.(uint)
	id := c.Param("id")
	var row models.UserSession
	if err := database.DB.Where("id = ? AND user_id = ?", id, uid).First(&row).Error; err != nil {
		utils.FailNotFound(c, "会话不存在")
		return
	}
	services.DeleteSession(id)
	// 吊销的是当前会话时同步清 Cookie；CAS client 同步收到 Single Sign-Out 通知
	services.CASSignOutSession(id)
	if cur, err := c.Cookie(services.SessionCookieName); err == nil && cur == id {
		clearSessionCookie(c)
	}
	utils.SuccessMsg(c, "已吊销")
}
