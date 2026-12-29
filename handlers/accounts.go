package handlers

import (
	"net/http"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// 多账户切换（issue #1）：一个浏览器内保留多个已登录账户的会话，
// 通过 HttpOnly 辅助 Cookie（oauthgo_accounts）保存可切换的会话 ID 列表；
// 主会话 Cookie（oauthgo_session）语义不变，页面 JS 始终读不到任何会话 ID。
//
// 安全模型：
//   - 切换/移除仅允许操作辅助列表中的会话（列表与主会话 Cookie 同等威胁模型）；
//   - 会话被吊销 / 过期时自动从列表剔除；
//   - 切换到被封禁账号的会话直接拒绝；
//   - 上限 MaxSwitchAccounts（含当前），超出按最早登录剔除（FIFO）。

// accountInfos 将会话 ID 列表解析为账户信息（失效会话自动剔除），
// current 标记与主会话 Cookie 对齐；返回过滤后的有效会话 ID 列表。
func accountInfos(c *gin.Context, ids []string) []gin.H {
	current, _ := c.Cookie(services.SessionCookieName)
	items := make([]gin.H, 0, len(ids))
	valid := make([]string, 0, len(ids))
	for _, sid := range ids {
		sess := services.ValidateSession(sid)
		if sess == nil {
			continue
		}
		valid = append(valid, sid)
		var u models.User
		if err := database.DB.First(&u, sess.UserID).Error; err != nil {
			continue
		}
		items = append(items, gin.H{
			"session_id": sid,
			"user_id":    u.ID,
			"username":   u.Username,
			"nickname":   u.Nickname,
			"avatar":     u.Avatar,
			"role":       u.Role,
			"current":    sid == current,
		})
	}
	// 有效列表与 Cookie 不一致时重写（剔除失效会话）
	if len(valid) != len(ids) {
		if len(valid) > 0 {
			setAccountsCookie(c, valid, time.Now().Add(services.SessionTTL))
		} else {
			clearAccountsCookie(c)
		}
	}
	return items
}

// ListAccounts 当前浏览器内可切换的账户列表（凭多账户辅助 Cookie，无需 JWT）
// GET /api/auth/accounts
func ListAccounts(c *gin.Context) {
	raw, err := c.Cookie(services.AccountsCookieName)
	if err != nil {
		utils.Success(c, gin.H{"list": []gin.H{}})
		return
	}
	items := accountInfos(c, services.ParseAccountCookie(raw))
	utils.Success(c, gin.H{"list": items})
}

// SwitchAccount 切换当前账户：校验目标会话在辅助列表中且有效，
// 将主会话 Cookie 切换为目标会话，并签发该账户的新 JWT（前端替换本地令牌）。
// POST /api/auth/accounts/switch  body: {session_id}
func SwitchAccount(c *gin.Context) {
	c.Set("audit_action", "auth.account.switch")
	var req struct {
		SessionID string `json:"session_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	raw, err := c.Cookie(services.AccountsCookieName)
	if err != nil {
		utils.FailBadRequest(c, "当前浏览器没有可切换的账户")
		return
	}
	inList := false
	for _, sid := range services.ParseAccountCookie(raw) {
		if sid == req.SessionID {
			inList = true
			break
		}
	}
	if !inList {
		utils.FailBadRequest(c, "目标账户不在当前浏览器的切换列表中")
		return
	}

	sess := services.ValidateSession(req.SessionID)
	if sess == nil {
		utils.FailBadRequest(c, "目标账户会话已失效，请重新登录")
		return
	}
	var u models.User
	if err := database.DB.First(&u, sess.UserID).Error; err != nil {
		utils.FailBadRequest(c, "账户不存在")
		return
	}
	if services.IsUserBanned(u.ID) {
		utils.Fail(c, http.StatusForbidden, "账号已被封禁")
		return
	}

	token, err := utils.GenerateToken(u.ID, u.Role, u.TokenVersion)
	if err != nil {
		utils.FailInternal(c, "生成令牌失败")
		return
	}
	// 主会话 Cookie 切换为目标会话（滑动续期后的过期时间）
	setSessionCookie(c, req.SessionID, sess.ExpiresAt)
	utils.Success(c, gin.H{"token": token, "user": u})
}

// RemoveAccount 从切换列表移除一个账户并吊销其会话；
// 若移除的是当前账户，同步清除主会话 Cookie（前端应跳转登录页）。
// POST /api/auth/accounts/remove  body: {session_id}
func RemoveAccount(c *gin.Context) {
	c.Set("audit_action", "auth.account.remove")
	var req struct {
		SessionID string `json:"session_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	raw, err := c.Cookie(services.AccountsCookieName)
	if err != nil {
		utils.FailNotFound(c, "账户不在切换列表中")
		return
	}
	ids := services.ParseAccountCookie(raw)
	kept := make([]string, 0, len(ids))
	found := false
	for _, sid := range ids {
		if sid == req.SessionID {
			found = true
			continue
		}
		kept = append(kept, sid)
	}
	if !found {
		utils.FailNotFound(c, "账户不在切换列表中")
		return
	}
	services.DeleteSession(req.SessionID)

	if cur, _ := c.Cookie(services.SessionCookieName); cur == req.SessionID {
		clearSessionCookie(c)
	}
	if len(kept) > 0 {
		setAccountsCookie(c, kept, time.Now().Add(services.SessionTTL))
	} else {
		clearAccountsCookie(c)
	}
	utils.SuccessMsg(c, "已移除该账户")
}

// ClearAllAccounts 退出当前浏览器内全部账户（逐个吊销会话并清空两个 Cookie）。
// POST /api/auth/accounts/clear-all
func ClearAllAccounts(c *gin.Context) {
	c.Set("audit_action", "auth.account.clear")
	if raw, err := c.Cookie(services.AccountsCookieName); err == nil {
		for _, sid := range services.ParseAccountCookie(raw) {
			services.DeleteSession(sid)
		}
	}
	clearSessionCookie(c)
	clearAccountsCookie(c)
	utils.SuccessMsg(c, "已退出全部账户")
}
