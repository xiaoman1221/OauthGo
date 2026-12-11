package middleware

import (
	"net/http"

	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// BanGuard 按客户端 IP 拦截被封禁的访问。
// 用户级封禁在 JWT 认证与各登录入口校验（见 services.IsUserBanned）。
// 需挂在 Audit 之后，保证封禁拦截本身也会被记录为安全事件。
func BanGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		if skipAuditPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		if services.IsBanned(services.BanKindIP, c.ClientIP()) {
			c.Set("audit_action", "security.banned")
			utils.Fail(c, http.StatusForbidden, "该访问来源已被封禁")
			c.Abort()
			return
		}
		c.Next()
	}
}
