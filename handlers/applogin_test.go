package handlers_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"OauthGo/services"
	"OauthGo/utils"
)

// extractSession 从选择页地址中提取 session 参数
func extractSession(t *testing.T, pageURL string) string {
	t.Helper()
	u, err := url.Parse(pageURL)
	if err != nil {
		t.Fatalf("解析选择页地址失败: %v %s", err, pageURL)
	}
	s := u.Query().Get("session")
	if s == "" {
		t.Fatalf("选择页地址缺少 session: %s", pageURL)
	}
	return s
}

// TestAppLoginSelectionPage 彩虹/REST act=login 未指定 type → 登录方式选择页（第三方渠道 + 账密兜底）
func TestAppLoginSelectionPage(t *testing.T) {
	app := seedApp(t)
	appID, appKey := app.AppID, app.AppKey

	t.Run("rainbow login without type returns select page", func(t *testing.T) {
		_, body := doGet(t, fmt.Sprintf("/api/connect.php?act=login&appid=%s&appkey=%s&redirect_uri=%s/landing", appID, appKey, testTarget))
		if !strings.Contains(body, `"code":0`) {
			t.Fatalf("应成功返回选择页: %s", body)
		}
		if !strings.Contains(body, `"ui":"select"`) {
			t.Fatalf("应标记 ui=select: %s", body)
		}
		data := body[strings.Index(body, `"url":"`)+len(`"url":"`):]
		pageURL := data[:strings.Index(data, `"`)]
		if !strings.Contains(pageURL, "/app-login?session=") {
			t.Fatalf("应返回 /app-login 选择页地址: %s", pageURL)
		}

		// 渲染选择页：按应用勾选渠道展示第三方入口 + 账号密码表单
		w, html := doGet(t, pageURL)
		if w.Code != http.StatusOK {
			t.Fatalf("选择页状态码异常: %d", w.Code)
		}
		for _, kw := range []string{"账号密码登录", "/app-login/password", "Gitee", "app-login/go"} {
			if !strings.Contains(html, kw) {
				t.Fatalf("选择页缺少 %s: %s", kw, html)
			}
		}
	})

	t.Run("rest login without type returns select page", func(t *testing.T) {
		code, m := doPostJSON(t, "/api/v1/oauth/login",
			fmt.Sprintf(`{"appid":"%s","appkey":"%s","redirect_uri":"%s/landing"}`, appID, appKey, testTarget))
		if code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("REST 无 type 应返回选择页: %d %v", code, m)
		}
		data := m["data"].(map[string]interface{})
		if data["ui"] != "select" || !strings.Contains(data["url"].(string), "/app-login?session=") {
			t.Fatalf("REST 选择页响应异常: %v", data)
		}
	})

	t.Run("unsupported type returns fallback_url", func(t *testing.T) {
		// 应用未勾选 baidu：act=login type=baidu 失败时附选择页地址供兜底
		_, body := doGet(t, fmt.Sprintf("/api/connect.php?act=login&appid=%s&appkey=%s&type=baidu&redirect_uri=%s", appID, appKey, testTarget))
		if !strings.Contains(body, `"code":1`) || !strings.Contains(body, "未开启此登录类型") {
			t.Fatalf("应拒绝未勾选类型: %s", body)
		}
		if !strings.Contains(body, "fallback_url") || !strings.Contains(body, "/app-login?session=") {
			t.Fatalf("失败响应应附 fallback_url 选择页: %s", body)
		}
	})

	t.Run("selection page rejects invalid redirect", func(t *testing.T) {
		_, body := doGet(t, fmt.Sprintf("/api/connect.php?act=login&appid=%s&appkey=%s&redirect_uri=%s", appID, appKey, "https://evil.example.com/x"))
		if !strings.Contains(body, `"code":1`) || !strings.Contains(body, "回跳地址不在允许范围内") {
			t.Fatalf("非法回跳应拒绝: %s", body)
		}
	})
}

// TestAppLoginPageSession 选择页会话校验
func TestAppLoginPageSession(t *testing.T) {
	app := seedApp(t)
	state := services.CreateAppSession(app.AppID, "", "all", testTarget+"/landing")

	t.Run("valid session renders page", func(t *testing.T) {
		w, html := doGet(t, "/app-login?session="+url.QueryEscape(state))
		if w.Code != http.StatusOK || !strings.Contains(html, "账号密码登录") {
			t.Fatalf("选择页渲染异常: %d %s", w.Code, html)
		}
	})

	t.Run("invalid session shows error", func(t *testing.T) {
		_, html := doGet(t, "/app-login?session=invalid-state")
		if !strings.Contains(html, "登录会话已失效") {
			t.Fatalf("无效会话应提示: %s", html)
		}
	})
}

// TestAppLoginGo 选择页第三方渠道跳转
func TestAppLoginGo(t *testing.T) {
	app := seedApp(t)
	state := services.CreateAppSession(app.AppID, "", "all", testTarget+"/landing")

	t.Run("redirect to provider authorize", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet,
			fmt.Sprintf("/app-login/go?session=%s&provider=gitee", url.QueryEscape(state)), nil)
		testEngine.ServeHTTP(w, req)
		if w.Code != http.StatusFound {
			t.Fatalf("应 302 跳转第三方: %d %s", w.Code, w.Body.String())
		}
		loc := w.Header().Get("Location")
		if !strings.Contains(loc, "gitee.com/oauth/authorize") || !strings.Contains(loc, "state=") {
			t.Fatalf("跳转地址异常: %s", loc)
		}
	})

	t.Run("unsupported type falls back to page with error", func(t *testing.T) {
		// 应用未勾选 baidu：应 302 回选择页并携带 error 提示（页面渲染错误信息）
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet,
			fmt.Sprintf("/app-login/go?session=%s&provider=baidu", url.QueryEscape(state)), nil)
		testEngine.ServeHTTP(w, req)
		if w.Code != http.StatusFound {
			t.Fatalf("未勾选类型应 302 回选择页: %d %s", w.Code, w.Body.String())
		}
		loc := w.Header().Get("Location")
		if !strings.Contains(loc, "/app-login?error=") || !strings.Contains(loc, "session=") {
			t.Fatalf("应回选择页并携带 error 与 session: %s", loc)
		}
		// 回跳页面应展示错误提示且保留账密兜底表单
		_, html := doGet(t, loc)
		if !strings.Contains(html, "该应用未开启此登录类型") || !strings.Contains(html, "/app-login/password") {
			t.Fatalf("错误页应展示原因并保留账密兜底: %s", html)
		}
	})
}

// TestAppLoginPassword 选择页账号密码登录兜底：签发 code 并按第三方回调同构回跳
func TestAppLoginPassword(t *testing.T) {
	app := seedApp(t)
	user, _ := testUser(t)
	state := services.CreateAppSession(app.AppID, "", "all", testTarget+"/landing")

	t.Run("password login issues code and redirects", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/app-login/password", strings.NewReader(
			fmt.Sprintf("session=%s&username=%s&password=%s",
				url.QueryEscape(state), url.QueryEscape(user.Username), url.QueryEscape(testUserPassword))))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", "9.9.9.9")
		testEngine.ServeHTTP(w, req)
		if w.Code != http.StatusFound {
			t.Fatalf("账密登录应 302 回跳: %d %s", w.Code, w.Body.String())
		}
		loc := w.Header().Get("Location")
		if !strings.HasPrefix(loc, testTarget+"/landing") {
			t.Fatalf("回跳地址错误: %s", loc)
		}
		u, err := url.Parse(loc)
		if err != nil {
			t.Fatalf("解析回跳地址失败: %v", err)
		}
		q := u.Query()
		if q.Get("type") != "all" {
			t.Fatalf("回跳应携带发起时 type: %s", loc)
		}
		code := q.Get("code")
		if code == "" || code == "0" {
			t.Fatalf("回跳应携带一次性 code: %s", loc)
		}

		// 接入方以 act=callback type=all 换取用户信息（open_id=uid_<用户ID>，同设备码模式）
		_, body := doGet(t, fmt.Sprintf("/api/connect.php?act=callback&appid=%s&appkey=%s&type=all&code=%s", app.AppID, app.AppKey, code))
		for _, want := range []string{`"code":0`, fmt.Sprintf(`"social_uid":"uid_%d"`, user.ID), `"nickname":"` + user.Nickname + `"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("callback 响应缺少 %s: %s", want, body)
			}
		}

		// code 一次性：第二次换取应失败
		_, body2 := doGet(t, fmt.Sprintf("/api/connect.php?act=callback&appid=%s&appkey=%s&type=all&code=%s", app.AppID, app.AppKey, code))
		if !strings.Contains(body2, `"code":2`) {
			t.Fatalf("code 应一次性: %s", body2)
		}
	})

	t.Run("wrong password falls back to page", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/app-login/password", strings.NewReader(
			fmt.Sprintf("session=%s&username=%s&password=wrong-pw",
				url.QueryEscape(state), url.QueryEscape(user.Username))))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		testEngine.ServeHTTP(w, req)
		if w.Code != http.StatusFound {
			t.Fatalf("密码错误应 302 回选择页: %d %s", w.Code, w.Body.String())
		}
		loc := w.Header().Get("Location")
		if !strings.Contains(loc, "/app-login?error=") || !strings.Contains(loc, "session=") {
			t.Fatalf("应回选择页并携带 error 与 session: %s", loc)
		}
		// 回跳页面应展示错误提示且保留账密表单（302 + error 参数回页渲染，避免 POST 重复提交）
		_, html := doGet(t, loc)
		if !strings.Contains(html, "用户名或密码错误") || !strings.Contains(html, "/app-login/password") {
			t.Fatalf("错误页应展示原因并保留账密表单: %s", html)
		}
	})
}

var _ = utils.RandomString // 保持工具引用（测试辅助）
