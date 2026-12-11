package services

import (
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"OauthGo/database"
	"OauthGo/models"

	"github.com/gin-gonic/gin"
)

// 审计结果分类
const (
	AuditResultSuccess     = "success"
	AuditResultFailed      = "failed"
	AuditResultDenied      = "denied"
	AuditResultRateLimited = "rate_limited"
)

// 安全事件等级
const (
	AuditLevelHigh = "high"
	AuditLevelWarn = "warn"
)

// AuditEntry 一条审计记录
type AuditEntry struct {
	UserID     uint
	Username   string
	Action     string
	Result     string
	Security   bool
	Level      string
	Method     string
	Path       string
	Resource   string
	ResourceID string
	IP         string
	UserAgent  string
	Params     string
	Status     int
	Message    string
}

// RecordAudit 写入审计日志。
// 审计失败不影响业务请求，只打印告警（不能让日志把正常操作拖挂）。
func RecordAudit(e AuditEntry) {
	if database.DB == nil || e.Action == "" {
		return
	}
	if e.Result == "" {
		e.Result = AuditResultSuccess
	}
	row := models.AuditLog{
		UserID:     e.UserID,
		Username:   e.Username,
		Action:     e.Action,
		Result:     e.Result,
		Security:   e.Security,
		Level:      e.Level,
		Method:     e.Method,
		Path:       e.Path,
		Resource:   e.Resource,
		ResourceID: e.ResourceID,
		IP:         e.IP,
		UserAgent:  truncateRunes(e.UserAgent, 255),
		Params:     truncateRunes(e.Params, 1000),
		Status:     e.Status,
		Message:    truncateRunes(e.Message, 500),
	}
	if err := database.DB.Create(&row).Error; err != nil {
		log.Printf("[WARN] 写入审计日志失败: %v", err)
	}
}

// RecordSecurityEvent 记录一次安全事件。
// 用于「HTTP 状态 200 但业务上失败」的协议端点（彩虹 / REST），
// 这类失败中间件看不出来，需要调用方显式上报。
func RecordSecurityEvent(c *gin.Context, action, result, message string) {
	if c == nil {
		return
	}
	entry := AuditEntry{
		Action:    action,
		Result:    result,
		Security:  true,
		Level:     AuditLevelHigh,
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    c.Writer.Status(),
		Message:   message,
	}
	if v, ok := c.Get("user_id"); ok {
		if uid, ok := v.(uint); ok {
			entry.UserID = uid
		}
	}
	if v, ok := c.Get("username"); ok {
		if name, ok := v.(string); ok {
			entry.Username = name
		}
	}
	if v, ok := c.Get("audit_username"); ok {
		if name, ok := v.(string); ok && name != "" {
			entry.Username = name
		}
	}
	entry.Resource = ResourceOf(action)
	RecordAudit(entry)
}

// MarkUserWatched 权限不足（403）时自动重点监控该账号
func MarkUserWatched(userID uint, reason string) {
	if database.DB == nil || userID == 0 {
		return
	}
	now := time.Now()
	if err := database.DB.Model(&models.User{}).Where("id = ?", userID).Updates(map[string]interface{}{
		"watched":        true,
		"watch_reason":   truncateRunes(reason, 255),
		"last_denied_at": now,
	}).Error; err != nil {
		log.Printf("[WARN] 标记重点监控失败: %v", err)
	}
}

// PurgeAuditLogs 删除 before 之前的审计日志，返回删除条数
func PurgeAuditLogs(before time.Time) (int64, error) {
	if database.DB == nil {
		return 0, nil
	}
	res := database.DB.Where("created_at < ?", before).Delete(&models.AuditLog{})
	return res.RowsAffected, res.Error
}

// ResourceOf 取动作前缀作为资源类型：app.create -> app
func ResourceOf(action string) string {
	if i := strings.IndexByte(action, '.'); i > 0 {
		return action[:i]
	}
	return action
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}
