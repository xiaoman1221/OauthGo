package handlers_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"

	"gorm.io/gorm"
)

// auditList 查询审计日志并返回列表
func auditList(t *testing.T, adminToken, query string) []map[string]interface{} {
	t.Helper()
	code, m := doAuthedJSON(t, http.MethodGet, "/api/audit-logs?page_size=100&"+query, "", adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("查询审计日志失败: %d %v", code, m)
	}
	data, _ := m["data"].(map[string]interface{})
	list, _ := data["list"].([]interface{})
	out := make([]map[string]interface{}, 0, len(list))
	for _, it := range list {
		if row, ok := it.(map[string]interface{}); ok {
			out = append(out, row)
		}
	}
	return out
}

// TestAuditLog 覆盖：常规操作留痕、越权被记录并自动重点监控、请求参数脱敏
func TestAuditLog(t *testing.T) {
	admin, adminToken := newTestAdmin(t)
	user, userToken := testUser(t)

	// 审计测试用普通用户创建应用，需临时放开创建开关（默认禁止普通用户自建）
	setAppCreateSettings(t, "1", "0")

	// 1) 常规写操作：创建应用
	code, m := doAuthedJSON(t, http.MethodPost, "/api/apps",
		`{"name":"审计测试应用","platform":"web","mode":"compat","types":[],"domains":"","status":1}`, userToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("创建应用失败: %d %v", code, m)
	}

	created := auditList(t, adminToken, "action=app.create")
	found := false
	for _, row := range created {
		if row["username"] == user.Username && row["result"] == "success" {
			found = true
			if !strings.Contains(row["params"].(string), "审计测试应用") {
				t.Fatalf("审计参数缺少创建内容: %v", row["params"])
			}
		}
	}
	if !found {
		t.Fatalf("未记录 app.create: %v", created)
	}

	// 2) 越权：普通用户读用户管理 → 403，自动重点监控
	if c, _ := doAuthedJSON(t, http.MethodGet, "/api/users", "", userToken); c != http.StatusForbidden {
		t.Fatalf("普通用户读用户管理应 403: %d", c)
	}
	var reloaded models.User
	database.DB.First(&reloaded, user.ID)
	if !reloaded.Watched {
		t.Fatalf("越权用户应被自动标记重点监控: %+v", reloaded)
	}

	denied := auditList(t, adminToken, "security=1")
	hit := false
	for _, row := range denied {
		if row["result"] == "denied" && row["path"] == "/api/users" && row["user_id"].(float64) == float64(user.ID) {
			hit = true
			if row["security"] != true || row["level"] != "high" {
				t.Fatalf("安全事件等级/标记异常: %v", row)
			}
		}
	}
	if !hit {
		t.Fatalf("未记录越权安全事件: %v", denied)
	}

	// 3) 登录请求参数必须脱敏（密码不得落库）
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, user.Username, testUserPassword)))
	req.Header.Set("Content-Type", "application/json")
	testEngine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("登录失败: %d %s", w.Code, w.Body.String())
	}
	logins := auditList(t, adminToken, "action=auth.login&username="+user.Username)
	if len(logins) == 0 {
		t.Fatalf("未记录登录操作")
	}
	params, _ := logins[0]["params"].(string)
	if strings.Contains(params, testUserPassword) {
		t.Fatalf("审计参数泄露了明文密码: %s", params)
	}
	if !strings.Contains(params, "***") {
		t.Fatalf("敏感参数应打码: %s", params)
	}

	_ = admin
}

// TestUserBan 用户封禁：旧令牌失效、封禁令牌 403、登录被拒，解封后恢复
func TestUserBan(t *testing.T) {
	_, adminToken := newTestAdmin(t)
	user, userToken := testUser(t)

	code, m := doAuthedJSON(t, http.MethodPost, "/api/security/bans",
		fmt.Sprintf(`{"kind":"user","target":"%d","reason":"测试封禁"}`, user.ID), adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("封禁失败: %d %v", code, m)
	}

	// 封禁会吊销凭证：旧令牌 401（token_version 已变）
	if c, _ := doAuthedJSON(t, http.MethodGet, "/api/auth/me", "", userToken); c != http.StatusUnauthorized {
		t.Fatalf("封禁后旧令牌应 401: %d", c)
	}

	// 即使拿着新版本令牌，也会被用户级封禁拦截 → 403
	var reloaded models.User
	database.DB.First(&reloaded, user.ID)
	freshToken, err := utils.GenerateToken(reloaded.ID, reloaded.Role, reloaded.TokenVersion)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := doAuthedJSON(t, http.MethodGet, "/api/auth/me", "", freshToken); c != http.StatusForbidden {
		t.Fatalf("封禁用户应 403: %d", c)
	}

	// 登录被拒
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, user.Username, testUserPassword)))
	req.Header.Set("Content-Type", "application/json")
	testEngine.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("封禁用户登录应 403: %d %s", w.Code, w.Body.String())
	}

	// 解封后恢复
	bans := auditList(t, adminToken, "action=security.ban_create")
	if len(bans) == 0 {
		t.Fatalf("封禁操作未留痕")
	}
	var ban models.Ban
	if err := database.DB.Where("kind = ? AND target = ?", "user", fmt.Sprintf("%d", user.ID)).First(&ban).Error; err != nil {
		t.Fatalf("封禁记录不存在: %v", err)
	}
	if c, m := doAuthedJSON(t, http.MethodDelete, fmt.Sprintf("/api/security/bans/%d", ban.ID), "", adminToken); c != http.StatusOK {
		t.Fatalf("解封失败: %d %v", c, m)
	}
	if c, _ := doAuthedJSON(t, http.MethodGet, "/api/auth/me", "", freshToken); c != http.StatusOK {
		t.Fatalf("解封后令牌应恢复可用: %d", c)
	}
}

// TestIPBan IP 封禁：不同来源 IP 被 BanGuard 拦截
func TestIPBan(t *testing.T) {
	_, adminToken := newTestAdmin(t)
	bannedIP := "203.0.113.9"

	// 封禁前可访问
	probe := func(ip string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/config", nil)
		req.RemoteAddr = ip + ":5555"
		testEngine.ServeHTTP(w, req)
		return w.Code
	}
	if code := probe(bannedIP); code != http.StatusOK {
		t.Fatalf("封禁前应可访问: %d", code)
	}

	code, m := doAuthedJSON(t, http.MethodPost, "/api/security/bans",
		fmt.Sprintf(`{"kind":"ip","target":"%s","reason":"测试 IP 封禁"}`, bannedIP), adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("IP 封禁失败: %d %v", code, m)
	}
	if code := probe(bannedIP); code != http.StatusForbidden {
		t.Fatalf("被封禁 IP 应 403: %d", code)
	}
	if code := probe("203.0.113.10"); code != http.StatusOK {
		t.Fatalf("其他 IP 不应受影响: %d", code)
	}

	var ban models.Ban
	if err := database.DB.Where("kind = ? AND target = ?", "ip", bannedIP).First(&ban).Error; err != nil {
		t.Fatalf("IP 封禁记录不存在: %v", err)
	}
	if c, _ := doAuthedJSON(t, http.MethodDelete, fmt.Sprintf("/api/security/bans/%d", ban.ID), "", adminToken); c != http.StatusOK {
		t.Fatalf("解除 IP 封禁失败: %d", c)
	}
	if code := probe(bannedIP); code != http.StatusOK {
		t.Fatalf("解封后应恢复: %d", code)
	}
}

// TestRevokeAllCredentials 一键吊销：全部会话删除 + 所有 JWT 立即失效
func TestRevokeAllCredentials(t *testing.T) {
	user, token := testUser(t)
	loginSessionCookie(t, user.Username, testUserPassword)

	var before int64
	database.DB.Model(&models.UserSession{}).Where("user_id = ?", user.ID).Count(&before)
	if before == 0 {
		t.Fatalf("前置条件失败：应存在登录会话")
	}

	code, m := doAuthedJSON(t, http.MethodPost, "/api/auth/revoke-all", "", token)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("吊销全部凭证失败: %d %v", code, m)
	}
	if c, _ := doAuthedJSON(t, http.MethodGet, "/api/auth/me", "", token); c != http.StatusUnauthorized {
		t.Fatalf("吊销后旧令牌应 401: %d", c)
	}
	var after int64
	database.DB.Model(&models.UserSession{}).Where("user_id = ?", user.ID).Count(&after)
	if after != 0 {
		t.Fatalf("吊销后会话应清空，剩余 %d", after)
	}
}

// TestMainSiteLoginRestricted 未开放主站登录 / 已禁用的渠道不能登入控制台，
// 且浏览器访问时应回登录页并给出可操作的原因（而不是停留在接口上看到 JSON）。
func TestMainSiteLoginRestricted(t *testing.T) {
	enableTestProviders()
	provider := func() *gorm.DB {
		return database.DB.Model(&models.Provider{}).Where("name = ?", "gitee")
	}
	defer provider().Updates(map[string]interface{}{"enabled": true, "main_site": true})

	// 未开启「应用于主站登录」
	provider().Updates(map[string]interface{}{"enabled": true, "main_site": false})
	w, _ := doGet(t, "/api/oauth/gitee/login")
	if w.Code != http.StatusFound {
		t.Fatalf("未开放主站登录应 302 回登录页: %d", w.Code)
	}
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil || u.Path != "/login" || !strings.Contains(u.Query().Get("error"), "应用于主站登录") {
		t.Fatalf("应提示未开启「应用于主站登录」: %s", w.Header().Get("Location"))
	}
	// POST（小程序等 API 调用）仍返回 JSON 403
	if code, _ := doPostJSON(t, "/api/oauth/gitee/login", `{"code":"x"}`); code != http.StatusForbidden {
		t.Fatalf("POST 未开放主站登录应 403: %d", code)
	}

	// 渠道被禁用
	provider().Updates(map[string]interface{}{"enabled": false, "main_site": true})
	w2, _ := doGet(t, "/api/oauth/gitee/login")
	if w2.Code != http.StatusFound {
		t.Fatalf("渠道禁用应 302 回登录页: %d", w2.Code)
	}
	u2, err := url.Parse(w2.Header().Get("Location"))
	if err != nil || !strings.Contains(u2.Query().Get("error"), "已禁用") {
		t.Fatalf("应提示渠道已禁用: %s", w2.Header().Get("Location"))
	}
}
