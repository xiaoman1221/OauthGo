package middleware

import (
	"net/http"
	"strings"

	"OauthGo/services"

	"github.com/gin-gonic/gin"
)

// Audit 操作与安全审计中间件。
//
// 覆盖范围：
//   - 所有写操作（POST/PUT/PATCH/DELETE）：成功、失败都记录；
//   - 被拒绝的访问：401（未认证 / 令牌失效）、403（越权 / 封禁）、429（限流），
//     无论什么方法都记录，用于发现暴力破解与越权尝试；
//   - 数据导出类读操作。
//
// 权限不足（403）会同时把该账号标记为「重点监控」，便于管理员持续跟踪。
// 请求参数只保存脱敏副本（密码/令牌/密钥/验证码按键名打码）。
func Audit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if skipAuditPath(c.Request.URL.Path) {
			c.Next()
			return
		}

		// 先采集参数（必要时读取并还原 body）
		params := ""
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			params = captureAuditParams(c)
		} else if len(c.Request.URL.Query()) > 0 {
			params = captureAuditParams(c)
		}

		c.Next()

		status := c.Writer.Status()
		method := c.Request.Method
		mutating := method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
		denied := status == http.StatusUnauthorized || status == http.StatusForbidden
		rateLimited := status == http.StatusTooManyRequests

		action := c.GetString("audit_action")
		if action == "" {
			action = lookupAuditAction(method, c.FullPath())
		}
		if !mutating && !denied && !rateLimited && !alwaysAuditActions[action] {
			return
		}

		result := services.AuditResultSuccess
		switch {
		case denied:
			result = services.AuditResultDenied
		case rateLimited:
			result = services.AuditResultRateLimited
		case status >= 400:
			result = services.AuditResultFailed
		}

		if action == "" {
			switch {
			case status == http.StatusForbidden:
				action = "security.forbidden"
			case status == http.StatusUnauthorized:
				action = "security.unauthorized"
			default:
				action = "http." + strings.ToLower(method)
			}
		}

		username := c.GetString("audit_username")
		if username == "" {
			username = c.GetString("username")
		}

		var userID uint
		if v, ok := c.Get("user_id"); ok {
			if uid, ok := v.(uint); ok {
				userID = uid
			}
		}

		// 安全事件判定：越权 / 限流 / 显式安全动作 / 登录失败
		security := result == services.AuditResultDenied || result == services.AuditResultRateLimited
		level := ""
		if security {
			level = services.AuditLevelHigh
		}
		if strings.HasPrefix(action, "security.") {
			security = true
			if level == "" {
				level = services.AuditLevelHigh
			}
		}
		if action == "auth.login" && result == services.AuditResultFailed {
			security = true
			level = services.AuditLevelWarn
		}

		// 权限不足自动重点监控
		if status == http.StatusForbidden && userID > 0 {
			services.MarkUserWatched(userID, "权限不足被拒绝："+action)
		}

		resourceID := c.Param("id")
		if resourceID == "" {
			resourceID = c.Param("name")
		}
		if resourceID == "" {
			resourceID = c.Param("provider")
		}

		services.RecordAudit(services.AuditEntry{
			UserID:     userID,
			Username:   username,
			Action:     action,
			Result:     result,
			Security:   security,
			Level:      level,
			Method:     method,
			Path:       c.Request.URL.Path,
			Resource:   resourceOf(action),
			ResourceID: resourceID,
			IP:         c.ClientIP(),
			UserAgent:  c.Request.UserAgent(),
			Params:     params,
			Status:     status,
			Message:    c.GetString("audit_message"),
		})
	}
}

// lookupAuditAction 用「方法 + 去 /api 前缀的路由模板」匹配动作
func lookupAuditAction(method, fullPath string) string {
	if fullPath == "" {
		return ""
	}
	p := strings.TrimPrefix(fullPath, "/api")
	if p == "" {
		p = "/"
	}
	return auditActions[method+" "+p]
}

// skipAuditPath 健康检查与静态资源不参与审计
func skipAuditPath(p string) bool {
	return p == "/health" ||
		p == "/favicon.ico" ||
		p == "/favicon.svg" ||
		strings.HasPrefix(p, "/assets/")
}

// resourceOf 取动作前缀作为资源类型：app.create -> app
func resourceOf(action string) string {
	if i := strings.IndexByte(action, '.'); i > 0 {
		return action[:i]
	}
	return action
}
