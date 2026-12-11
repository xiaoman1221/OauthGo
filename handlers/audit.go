package handlers

import (
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// ListAuditLogs 操作/审计日志分页查询（管理员）。
// 过滤条件：action（前缀匹配）、result、username、keyword（用户名/IP/路径/原因）、
// start / end（YYYY-MM-DD，按服务器本地时区）。
func ListAuditLogs(c *gin.Context) {
	page, pageSize := utils.ParsePagination(c)

	query := database.DB.Model(&models.AuditLog{})
	if action := strings.TrimSpace(c.Query("action")); action != "" {
		query = query.Where("action LIKE ?", action+"%")
	}
	if result := strings.TrimSpace(c.Query("result")); result != "" {
		query = query.Where("result = ?", result)
	}
	if v := strings.ToLower(strings.TrimSpace(c.Query("security"))); v == "1" || v == "true" {
		query = query.Where("security = ?", true)
	}
	if username := strings.TrimSpace(c.Query("username")); username != "" {
		query = query.Where("username = ?", username)
	}
	if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("username LIKE ? OR ip LIKE ? OR path LIKE ? OR message LIKE ?", like, like, like, like)
	}
	if start := strings.TrimSpace(c.Query("start")); start != "" {
		if t, err := time.ParseInLocation("2006-01-02", start, time.Local); err == nil {
			query = query.Where("created_at >= ?", t)
		}
	}
	if end := strings.TrimSpace(c.Query("end")); end != "" {
		if t, err := time.ParseInLocation("2006-01-02", end, time.Local); err == nil {
			query = query.Where("created_at < ?", t.AddDate(0, 0, 1))
		}
	}

	var total int64
	query.Count(&total)

	var list []models.AuditLog
	query.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list)

	utils.Success(c, gin.H{"list": list, "total": total})
}
