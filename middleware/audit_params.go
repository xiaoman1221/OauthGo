package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	// auditParamsLimit 单条审计记录保存的参数文本上限
	auditParamsLimit = 1000
	// auditBodyLimit 读取请求体的上限（超过则不采集，避免大请求拖慢）
	auditBodyLimit = 64 << 10
)

// auditSensitiveKeys 键名命中即打码（大小写不敏感）
var auditSensitiveKeys = []string{
	"password", "secret", "token", "appkey", "app_key", "sign",
	"code", "captcha", "credential", "private",
}

func isSensitiveAuditKey(key string) bool {
	k := strings.ToLower(key)
	for _, s := range auditSensitiveKeys {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// captureAuditParams 采集脱敏后的请求参数（query + JSON / 表单 body）。
// 读取 body 后会原样还原，不影响后续 ShouldBindJSON。
func captureAuditParams(c *gin.Context) string {
	params := map[string]interface{}{}
	for k, v := range c.Request.URL.Query() {
		if len(v) > 0 {
			params[k] = redactAuditValue(k, v[0])
		}
	}

	req := c.Request
	if req.Body != nil && req.ContentLength != 0 && req.ContentLength <= auditBodyLimit {
		ct := c.ContentType()
		switch {
		case strings.Contains(ct, "application/json"):
			body, err := io.ReadAll(io.LimitReader(req.Body, auditBodyLimit))
			if err == nil {
				req.Body = io.NopCloser(bytes.NewBuffer(body))
				var payload map[string]interface{}
				if json.Unmarshal(body, &payload) == nil {
					for k, v := range payload {
						params[k] = redactAnyAuditValue(k, v)
					}
				}
			}
		case strings.Contains(ct, "application/x-www-form-urlencoded"):
			body, err := io.ReadAll(io.LimitReader(req.Body, auditBodyLimit))
			if err == nil {
				req.Body = io.NopCloser(bytes.NewBuffer(body))
				if form, err := url.ParseQuery(string(body)); err == nil {
					for k := range form {
						params[k] = redactAuditValue(k, form.Get(k))
					}
				}
			}
		}
	}

	if len(params) == 0 {
		return ""
	}
	data, err := json.Marshal(params)
	if err != nil {
		return ""
	}
	return truncateAuditText(string(data), auditParamsLimit)
}

func redactAuditValue(key, value string) interface{} {
	if isSensitiveAuditKey(key) {
		return "***"
	}
	return truncateAuditText(value, 128)
}

func redactAnyAuditValue(key string, value interface{}) interface{} {
	if isSensitiveAuditKey(key) {
		return "***"
	}
	switch v := value.(type) {
	case string:
		return truncateAuditText(v, 128)
	case nil, bool, float64:
		return v
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return "***"
		}
		return truncateAuditText(string(data), 256)
	}
}

func truncateAuditText(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
