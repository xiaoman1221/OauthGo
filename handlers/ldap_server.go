package handlers

import (
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// LDAPServerStatus LDAP 目录服务端运行状态（管理员）：
// GET /api/ldap-server/status
func LDAPServerStatus(c *gin.Context) {
	utils.Success(c, services.LDAPServerStatus())
}
