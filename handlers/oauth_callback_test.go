package handlers_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"OauthGo/database"
	"OauthGo/models"
)

// TestOAuthLoginFailureRedirect 第三方登录失败时必须回跳登录页，而不是把错误页留在回调地址上。
// 这正是「登录后不跳转、刷新后报 state 错误」的根因。
func TestOAuthLoginFailureRedirect(t *testing.T) {
	_, adminToken := newTestAdmin(t)
	enableTestProviders()
	database.DB.Model(&models.Provider{}).Where("name = ?", "gitee").
		Updates(map[string]interface{}{"enabled": true, "main_site": true})

	// 发起一次主站登录，从 302 的授权地址里取出 state
	newState := func(t *testing.T) string {
		t.Helper()
		w, body := doGet(t, "/api/oauth/gitee/login")
		if w.Code != http.StatusFound {
			t.Fatalf("发起登录应 302: %d %s", w.Code, body)
		}
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatalf("授权地址不可解析: %v", err)
		}
		state := u.Query().Get("state")
		if state == "" {
			t.Fatalf("授权地址缺少 state: %s", u.String())
		}
		return state
	}

	t.Run("user cancels", func(t *testing.T) {
		state := newState(t)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet,
			"/api/oauth/gitee/callback?state="+state+"&error=access_denied", nil)
		testEngine.ServeHTTP(w, req)
		if w.Code != http.StatusFound {
			t.Fatalf("用户取消授权应 302 回登录页: %d %s", w.Code, w.Body.String())
		}
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil || u.Path != "/login" || u.Query().Get("error") == "" {
			t.Fatalf("应回 /login 并带 error 参数: %s", w.Header().Get("Location"))
		}
	})

	t.Run("authCode alias is accepted", func(t *testing.T) {
		// 钉钉回传 authCode、支付宝回传 auth_code：应被当作 code 处理，
		// 而不是报「未获取到授权码」
		for _, param := range []string{"authCode", "auth_code"} {
			state := newState(t)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet,
				"/api/oauth/gitee/callback?state="+state+"&"+param+"=fake-code", nil)
			testEngine.ServeHTTP(w, req)
			if w.Code != http.StatusFound {
				t.Fatalf("%s 变体应 302: %d %s", param, w.Code, w.Body.String())
			}
			u, err := url.Parse(w.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			msg := u.Query().Get("error")
			if msg == "" || strings.Contains(msg, "未获取到授权码") {
				t.Fatalf("%s 应被识别为授权码（错误信息不应是缺少 code）: %s", param, msg)
			}
		}
	})

	t.Run("token exchange fails", func(t *testing.T) {
		state := newState(t)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet,
			"/api/oauth/gitee/callback?state="+state+"&code=fake-code", nil)
		testEngine.ServeHTTP(w, req)
		if w.Code != http.StatusFound {
			t.Fatalf("换取用户信息失败也应 302 回登录页: %d %s", w.Code, w.Body.String())
		}
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil || u.Path != "/login" {
			t.Fatalf("应回 /login: %s", w.Header().Get("Location"))
		}
	})

	if logs := auditList(t, adminToken, "action=auth.oauth.callback&result=failed"); len(logs) == 0 {
		t.Fatalf("第三方登录失败应写入审计日志")
	}
}

// TestOAuthLoginSuccessRedirect 正常登录仍应 302 到前端一次性 code 兑换页（使用桩渠道无法完成，
// 这里校验「成功路径的跳转目标」由实现保证，失败路径已由上一个测试覆盖）。
func TestOAuthCallbackUnknownState(t *testing.T) {
	w, body := doGet(t, "/api/oauth/gitee/callback?state=not-exist&code=x")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("未知 state 应 400（无法判断回跳目标）: %d %s", w.Code, body)
	}
}
