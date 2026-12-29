package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
)

// loginBrowser 用账密登录并返回响应（多账户测试走完整登录链路以获取会话 Cookie）
func loginBrowser(t *testing.T, username, password string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(
		fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)))
	req.Header.Set("Content-Type", "application/json")
	testEngine.ServeHTTP(w, req)
	var m map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w, m
}

// browserCookies 提取响应下发的全部 Cookie
func browserCookies(t *testing.T, w *httptest.ResponseRecorder) map[string]*http.Cookie {
	t.Helper()
	out := map[string]*http.Cookie{}
	for _, ck := range w.Result().Cookies() {
		out[ck.Name] = ck
	}
	if len(out) == 0 {
		t.Fatalf("登录响应未下发 Cookie")
	}
	return out
}

// reqWithCookies 附加浏览器 Cookie 发起请求
func reqWithCookies(t *testing.T, method, rawURL, body string, cookies map[string]*http.Cookie) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, rawURL, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, req)
	var m map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w, m
}

// reqWithCookiesRaw 发起请求并返回原始响应体（授权页 HTML 断言用）
func reqWithCookiesRaw(t *testing.T, method, rawURL, body string, cookies map[string]*http.Cookie) (*httptest.ResponseRecorder, string) {
	t.Helper()
	req := httptest.NewRequest(method, rawURL, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, req)
	return w, w.Body.String()
}

// loginBrowserWith 携带已有浏览器 Cookie 登录（模拟同一浏览器内再次登录另一账户）
func loginBrowserWith(t *testing.T, username, password string, browser map[string]*http.Cookie) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	return reqWithCookies(t, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"username":%q,"password":%q}`, username, password), browser)
}

// absorbCookies 将响应下发的 Cookie 合并进浏览器状态（模拟浏览器保存 Set-Cookie）
func absorbCookies(t *testing.T, browser map[string]*http.Cookie, w *httptest.ResponseRecorder) {
	t.Helper()
	for name, ck := range browserCookies(t, w) {
		browser[name] = ck
	}
}

// TestMultiAccountSwitch 多账户切换：同一浏览器保留多账户会话、切换/移除/清空
func TestMultiAccountSwitch(t *testing.T) {
	ua, _ := testUser(t)
	ub, _ := testUser(t)
	uc, _ := testUser(t)

	// 浏览器状态：携带全部会话/账户 Cookie
	browser := map[string]*http.Cookie{}
	// A+C 双账户浏览器（remove / clear-all 用例共用）
	browserAC := map[string]*http.Cookie{}

	t.Run("login A then B keeps both sessions", func(t *testing.T) {
		w, m := loginBrowser(t, ua.Username, testUserPassword)
		if w.Code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("登录 A 失败: %d %v", w.Code, m)
		}
		for name, ck := range browserCookies(t, w) {
			browser[name] = ck
		}

		// 登录 B 时带上 A 的 Cookie：A 的会话必须保留（跨账户不轮换）
		w2, m2 := loginBrowserWith(t, ub.Username, testUserPassword, browser)
		if w2.Code != 200 || int(m2["code"].(float64)) != 0 {
			t.Fatalf("登录 B 失败: %d %v", w2.Code, m2)
		}
		absorbCookies(t, browser, w2)

		// A 的会话在 B 登录后仍有效
		if _, m := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browser); int(m["code"].(float64)) != 0 {
			t.Fatalf("查询账户列表失败: %v", m)
		}
		// A 的会话记录仍存在（未被轮换删除）
		var cnt int64
		database.DB.Model(&models.UserSession{}).Where("user_id = ?", ua.ID).Count(&cnt)
		if cnt != 1 {
			t.Fatalf("登录 B 后 A 的会话应保留，实际 %d", cnt)
		}
	})

	t.Run("accounts list shows both with current mark", func(t *testing.T) {
		w, m := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browser)
		if w.Code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("获取账户列表失败: %d %v", w.Code, m)
		}
		list := m["data"].(map[string]interface{})["list"].([]interface{})
		if len(list) != 2 {
			t.Fatalf("应返回 2 个账户: %v", list)
		}
		currentCount := 0
		for _, it := range list {
			item := it.(map[string]interface{})
			if item["current"].(bool) {
				currentCount++
			}
		}
		if currentCount != 1 {
			t.Fatalf("应有且仅有 1 个 current 标记: %v", list)
		}
	})

	t.Run("switch to A rotates main cookie and issues A's JWT", func(t *testing.T) {
		// 从列表取 A 的 session_id
		_, m := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browser)
		list := m["data"].(map[string]interface{})["list"].([]interface{})
		var sidA string
		for _, it := range list {
			item := it.(map[string]interface{})
			if item["username"].(string) == ua.Username {
				sidA = item["session_id"].(string)
			}
		}
		if sidA == "" {
			t.Fatalf("列表缺少 A 的会话: %v", list)
		}

		w2, m2 := reqWithCookies(t, http.MethodPost, "/api/auth/accounts/switch",
			fmt.Sprintf(`{"session_id":%q}`, sidA), browser)
		if w2.Code != 200 || int(m2["code"].(float64)) != 0 {
			t.Fatalf("切换失败: %d %v", w2.Code, m2)
		}
		// 主会话 Cookie 已切换为 A
		for name, ck := range browserCookies(t, w2) {
			browser[name] = ck
		}
		if browser["oauthgo_session"].Value != sidA {
			t.Fatalf("切换后主会话 Cookie 应为 A 的会话")
		}
		// 新 JWT 属于 A：/api/auth/me（Authorization Bearer）返回 A
		tok := m2["data"].(map[string]interface{})["token"].(string)
		w3 := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		testEngine.ServeHTTP(w3, req)
		var m3 map[string]interface{}
		_ = json.Unmarshal(w3.Body.Bytes(), &m3)
		if w3.Code != 200 {
			t.Fatalf("新 JWT 无效: %d %v", w3.Code, m3)
		}
		if m3["data"].(map[string]interface{})["username"].(string) != ua.Username {
			t.Fatalf("切换后 JWT 应属于 A: %v", m3)
		}
	})

	t.Run("switch rejects sid outside list", func(t *testing.T) {
		w, _ := reqWithCookies(t, http.MethodPost, "/api/auth/accounts/switch",
			fmt.Sprintf(`{"session_id":%q}`, "not-in-list-0000000000000000000000000000000000000000000000000000000000"), browser)
		if w.Code != 400 {
			t.Fatalf("列表外会话应拒绝: %d", w.Code)
		}
	})

	t.Run("switch rejects revoked session and prunes list", func(t *testing.T) {
		// 吊销 A 的会话后切换应失败，列表自动剔除
		var sidA string
		_, m := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browser)
		for _, it := range m["data"].(map[string]interface{})["list"].([]interface{}) {
			item := it.(map[string]interface{})
			if item["username"].(string) == ua.Username {
				sidA = item["session_id"].(string)
			}
		}
		services.DeleteSession(sidA)
		wRev, _ := reqWithCookies(t, http.MethodPost, "/api/auth/accounts/switch",
			fmt.Sprintf(`{"session_id":%q}`, sidA), browser)
		if wRev.Code != 400 {
			t.Fatalf("已吊销会话应拒绝切换: %d", wRev.Code)
		}
		// 列表已剔除 A
		_, m2 := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browser)
		list := m2["data"].(map[string]interface{})["list"].([]interface{})
		if len(list) != 1 {
			t.Fatalf("失效会话应被剔除，剩 1 个: %v", list)
		}
	})

	t.Run("same-user relogin rotates session", func(t *testing.T) {
		// 同一浏览器内重复登录同一用户：旧会话轮换删除，会话数保持 1
		u2, _ := testUser(t)
		w1, m1 := loginBrowser(t, u2.Username, testUserPassword)
		if int(m1["code"].(float64)) != 0 {
			t.Fatalf("首次登录失败: %v", m1)
		}
		cks := browserCookies(t, w1)
		ctx := map[string]*http.Cookie{"oauthgo_session": cks["oauthgo_session"], "oauthgo_accounts": cks["oauthgo_accounts"]}
		w2, m2 := reqWithCookies(t, http.MethodPost, "/api/auth/login",
			fmt.Sprintf(`{"username":%q,"password":%q}`, u2.Username, testUserPassword), ctx)
		if w2.Code != 200 || int(m2["code"].(float64)) != 0 {
			t.Fatalf("重复登录失败: %d %v", w2.Code, m2)
		}
		var cnt int64
		database.DB.Model(&models.UserSession{}).Where("user_id = ?", u2.ID).Count(&cnt)
		if cnt != 1 {
			t.Fatalf("同账户重复登录应轮换会话，仍应只有 1 个，实际 %d", cnt)
		}
	})

	t.Run("remove other account revokes session", func(t *testing.T) {
		// 重新构建双账户浏览器：A + C（同一浏览器上下文连续登录）
		wA, _ := loginBrowser(t, ua.Username, testUserPassword)
		absorbCookies(t, browserAC, wA)
		wC, _ := loginBrowserWith(t, uc.Username, testUserPassword, browserAC)
		absorbCookies(t, browserAC, wC)
		_, m := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browserAC)
		list := m["data"].(map[string]interface{})["list"].([]interface{})
		if len(list) < 2 {
			t.Fatalf("应有 A 与 C 两个账户: %v", list)
		}
		var sidA string
		for _, it := range list {
			item := it.(map[string]interface{})
			if item["username"].(string) == ua.Username {
				sidA = item["session_id"].(string)
			}
		}
		w, _ := reqWithCookies(t, http.MethodPost, "/api/auth/accounts/remove",
			fmt.Sprintf(`{"session_id":%q}`, sidA), browserAC)
		if w.Code != 200 {
			t.Fatalf("移除失败: %d", w.Code)
		}
		// A 的会话已吊销
		var cnt int64
		database.DB.Model(&models.UserSession{}).Where("id = ?", sidA).Count(&cnt)
		if cnt != 0 {
			t.Fatalf("移除后会话应删除")
		}
		// 列表只剩 C
		_, m2 := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browserAC)
		list2 := m2["data"].(map[string]interface{})["list"].([]interface{})
		if len(list2) != 1 || list2[0].(map[string]interface{})["username"].(string) != uc.Username {
			t.Fatalf("移除后仅剩 C: %v", list2)
		}
	})

	t.Run("clear all revokes every session in browser", func(t *testing.T) {
		// 对上面 A+C 浏览器执行一键退出全部：两个会话全部吊销
		w, _ := reqWithCookies(t, http.MethodPost, "/api/auth/accounts/clear-all", "", browserAC)
		if w.Code != 200 {
			t.Fatalf("清空失败: %d", w.Code)
		}
		var cnt int64
		database.DB.Model(&models.UserSession{}).Where("user_id IN ?", []uint{ua.ID, uc.ID}).Count(&cnt)
		if cnt != 0 {
			t.Fatalf("清空后浏览器内会话应全部吊销，剩 %d", cnt)
		}
	})

	t.Run("account cap FIFO", func(t *testing.T) {
		// 同一浏览器连续登录 6 个用户，列表应保留最近 5 个
		browser6 := map[string]*http.Cookie{}
		var names []string
		for i := 0; i < 6; i++ {
			u, _ := testUser(t)
			names = append(names, u.Username)
			var w *httptest.ResponseRecorder
			var m map[string]interface{}
			if len(browser6) == 0 {
				w, m = loginBrowser(t, u.Username, testUserPassword)
			} else {
				w, m = loginBrowserWith(t, u.Username, testUserPassword, browser6)
			}
			if int(m["code"].(float64)) != 0 {
				t.Fatalf("登录 %s 失败: %v", u.Username, m)
			}
			absorbCookies(t, browser6, w)
		}
		_, m := reqWithCookies(t, http.MethodGet, "/api/auth/accounts", "", browser6)
		list := m["data"].(map[string]interface{})["list"].([]interface{})
		if len(list) != 5 {
			t.Fatalf("应保留 5 个账户: %d", len(list))
		}
		// 最先登录的用户被 FIFO 剔除
		first := names[0]
		for _, it := range list {
			if it.(map[string]interface{})["username"].(string) == first {
				t.Fatalf("最早登录的账户应被剔除: %v", list)
			}
		}
	})
}

// TestOAuth2ConsentMultiAccount 授权页展示浏览器内其他账户并可切换
func TestOAuth2ConsentMultiAccount(t *testing.T) {
	app := seedApp(t)
	ua, _ := testUser(t)
	ub, _ := testUser(t)

	browser := map[string]*http.Cookie{}
	wA, m := loginBrowser(t, ua.Username, testUserPassword)
	if int(m["code"].(float64)) != 0 {
		t.Fatalf("登录 A 失败: %v", m)
	}
	for name, ck := range browserCookies(t, wA) {
		browser[name] = ck
	}
	wB, m2 := loginBrowserWith(t, ub.Username, testUserPassword, browser)
	if int(m2["code"].(float64)) != 0 {
		t.Fatalf("登录 B 失败: %v", m2)
	}
	absorbCookies(t, browser, wB)

	// 配置 OAuth2 回调白名单并请求授权页（当前账户 B）
	database.DB.Model(&models.App{}).Where("id = ?", app.ID).
		Update("redirect_uris", `["https://target.example.com/cb"]`)
	authURL := fmt.Sprintf("/authorize?client_id=%s&response_type=code&redirect_uri=%s&scope=openid",
		url.QueryEscape(app.AppID), url.QueryEscape("https://target.example.com/cb"))

	w, body := reqWithCookiesRaw(t, http.MethodGet, authURL, "", browser)
	if w.Code != 200 {
		t.Fatalf("授权页应 200: %d", w.Code)
	}
	if !strings.Contains(body, "授权并继续") {
		t.Fatalf("应展示一键继续: %s", body[:min(len(body), 500)])
	}
	// 当前账户 B + 其他账户 A 的切换按钮
	if !strings.Contains(body, ua.Username) {
		t.Fatalf("授权页应展示其他账户 A: %s", body)
	}
	if !strings.Contains(body, "/api/auth/accounts/switch") {
		t.Fatalf("应包含切换脚本: %s", body)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
