package handlers

import (
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// LDAPServerStatus LDAP 目录服务端运行状态（管理员）：
// GET /api/ldap-server/status
func LDAPServerStatus(c *gin.Context) {
	st := services.LDAPServerStatus()
	// running 是 listening 的语义别名（前端统一用 running 展示）
	st["running"] = st["listening"]
	utils.Success(c, st)
}
