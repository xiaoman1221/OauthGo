package middleware

import (
	"net/http"
	"strings"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// JWT JWT 认证中间件。
//
// 不以令牌内嵌的 role 为准：每次请求都按 user_id 查库，用数据库里的
// 角色 / 用户名 / 令牌版本覆盖声明，因此
//   - 用户被删除 → 立即 401；
//   - 管理员被降级 → 立即失去后台权限（不必等 24 小时过期）；
//   - 改密 / 管理员重置密码 → token_version 自增，旧令牌立即 401。
func JWT() gin.HandlerFunc {
	return func(c *gin.Context) {
		auth := c.GetHeader("Authorization")
		if auth == "" || !strings.HasPrefix(auth, "Bearer ") {
			utils.FailUnauthorized(c)
			c.Abort()
			return
		}

		claims, err := utils.ParseToken(strings.TrimPrefix(auth, "Bearer "))
		if err != nil {
			utils.FailUnauthorized(c)
			c.Abort()
			return
		}

		var user models.User
		if err := database.DB.Select("id", "username", "role", "token_version").
			First(&user, claims.UserID).Error; err != nil {
			utils.FailUnauthorized(c)
			c.Abort()
			return
		}
		if claims.TokenVersion != user.TokenVersion {
			utils.FailUnauthorized(c)
			c.Abort()
			return
		}
		// 用户级封禁：已签发的令牌同样立即失效
		if services.IsUserBanned(user.ID) {
			utils.Fail(c, http.StatusForbidden, "账号已被封禁")
			c.Abort()
			return
		}

		c.Set("user_id", user.ID)
		c.Set("username", user.Username)
		c.Set("role", user.Role)
		c.Next()
	}
}

// AdminOnly 管理员权限校验中间件。
// 角色由 JWT 中间件在本次请求内实时查库写入，这里只做判定，不再重复查库。
func AdminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		if role, ok := c.Get("role"); !ok || role != "admin" {
			utils.FailForbidden(c)
			c.Abort()
			return
		}
		c.Next()
	}
}
