package handlers

import (
	"github.com/gin-gonic/gin"
)

// currentUserID 返回 JWT 中间件写入的用户 ID（未登录返回 0）
func currentUserID(c *gin.Context) uint {
	if v, ok := c.Get("user_id"); ok {
		if id, ok := v.(uint); ok {
			return id
		}
	}
	return 0
}

// isAdmin 判断当前请求是否管理员。
// 权限的权威判定在 middleware.AdminOnly（实时查库）；这里只用于同一接口内的
// 「管理员可见全部 / 普通用户仅见自己」这类数据范围区分。
func isAdmin(c *gin.Context) bool {
	v, ok := c.Get("role")
	if !ok {
		return false
	}
	role, _ := v.(string)
	return role == "admin"
}

// currentUsername 返回 JWT 中间件写入的用户名（未登录返回空）
func currentUsername(c *gin.Context) string {
	if v, ok := c.Get("username"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
