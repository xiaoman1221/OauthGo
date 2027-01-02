package handlers_test

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"
)

// CAS 服务端全链路测试：登录 → ST → CAS 1.0/2.0/3.0 校验 → 一次性 → 白名单 →
// 单点登出（Single Sign-Out back-channel 通知）。

var regexpCASForm = regexp.MustCompile(`action="/cas/login"`)

// seedCASApp 创建带 CAS service 白名单的测试应用
func seedCASApp(t *testing.T, servicesList ...string) models.App {
	t.Helper()
	app := models.App{
		Name:        "CAS 测试站",
		Platform:    "web",
		AppID:       "t" + utils.RandomString(15),
		AppKey:      utils.RandomString(32),
		Mode:        services.ModeCompat,
		Types:       `[]`,
		CASServices: stringListToJSONHelper(servicesList),
		Status:      1,
	}
	if err := database.DB.Create(&app).Error; err != nil {
		t.Fatalf("创建 CAS 测试应用失败: %v", err)
	}
	return app
}

func stringListToJSONHelper(list []string) string {
	if list == nil {
		list = []string{}
	}
	b := &strings.Builder{}
	b.WriteString("[")
	for i, s := range list {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(b, "%q", s)
	}
	b.WriteString("]")
	return b.String()
}

// casLoginPOST 以表单方式提交 CAS 登录（返回响应与 Cookie）
func casLoginPOST(t *testing.T, username, password, service string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	form := url.Values{"username": {username}, "password": {password}, "service": {service}}
	req := httptest.NewRequest(http.MethodPost, "/cas/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, req)
	return w, w.Body.String()
}

func casCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, ck := range w.Result().Cookies() {
		if ck.Name == services.SessionCookieName && ck.Value != "" {
			return ck
		}
	}
	return nil
}

func TestCASServerFlow(t *testing.T) {
	user, _ := testUser(t)
	service := "https://cas-client.example.com/cb"

	seedCASApp(t, service)
	t.Cleanup(func() {
		database.DB.Where("name = ?", "CAS 测试站").Delete(&models.App{})
	})

	t.Run("login page when not signed in", func(t *testing.T) {
		w, body := doGet(t, "/cas/login?service="+url.QueryEscape(service))
		if w.Code != http.StatusOK || !regexpCASForm.MatchString(body) {
			t.Fatalf("未登录应返回登录页: %d %s", w.Code, body)
		}
	})

	t.Run("service not whitelisted rejected", func(t *testing.T) {
		w, body := doGet(t, "/cas/login?service="+url.QueryEscape("https://evil.example.com/cb"))
		if strings.Contains(body, "/cas/login\" method") && strings.Contains(body, "用户名") && !strings.Contains(body, "未接入") {
			t.Fatalf("非白名单 service 应拒绝: %s", body)
		}
		_ = w
	})

	t.Run("password login issues ST and redirects", func(t *testing.T) {
		w, _ := casLoginPOST(t, user.Username, testUserPassword, service)
		if w.Code != http.StatusFound {
			t.Fatalf("登录成功应 302: %d %s", w.Code, w.Body.String())
		}
		loc, _ := url.Parse(w.Header().Get("Location"))
		if !strings.HasPrefix(loc.String(), service) {
			t.Fatalf("应回跳 service: %s", loc.String())
		}
		ticket := loc.Query().Get("ticket")
		if !strings.HasPrefix(ticket, "ST-") {
			t.Fatalf("应携带 ST 票据: %s", loc.String())
		}
		if casCookie(t, w) == nil {
			t.Fatal("登录应下发会话 Cookie")
		}

		// CAS 2.0 校验：成功 → user
		w2, body2 := doGet(t, "/cas/serviceValidate?ticket="+url.QueryEscape(ticket)+"&service="+url.QueryEscape(service))
		if w2.Code != http.StatusOK || !strings.Contains(body2, "authenticationSuccess") || !strings.Contains(body2, "<cas:user>"+user.Username+"</cas:user>") {
			t.Fatalf("CAS 2.0 校验失败: %d %s", w2.Code, body2)
		}

		// ST 一次性：同一票据再校验 → INVALID_TICKET
		w3, body3 := doGet(t, "/cas/serviceValidate?ticket="+url.QueryEscape(ticket)+"&service="+url.QueryEscape(service))
		if w3.Code != http.StatusOK || !strings.Contains(body3, "authenticationFailure") || !strings.Contains(body3, "INVALID_TICKET") {
			t.Fatalf("ST 应一次性: %d %s", w3.Code, body3)
		}
	})

	t.Run("cas 1.0 and p3 validate", func(t *testing.T) {
		// 重新登录拿新票（上一子测试已消费）
		w, _ := casLoginPOST(t, user.Username, testUserPassword, service)
		ticket := ""
		if loc, err := url.Parse(w.Header().Get("Location")); err == nil {
			ticket = loc.Query().Get("ticket")
		}
		if ticket == "" {
			t.Fatalf("重新登录未获得 ST: %d %s", w.Code, w.Body.String())
		}

		w2, body2 := doGet(t, "/cas/validate?ticket="+url.QueryEscape(ticket)+"&service="+url.QueryEscape(service))
		if w2.Code != http.StatusOK || !strings.HasPrefix(body2, "yes\n") || !strings.Contains(body2, user.Username) {
			t.Fatalf("CAS 1.0 校验失败: %d %q", w2.Code, body2)
		}

		w3, _ := casLoginPOST(t, user.Username, testUserPassword, service)
		loc, _ := url.Parse(w3.Header().Get("Location"))
		ticket3 := loc.Query().Get("ticket")
		w4, body4 := doGet(t, "/cas/p3/serviceValidate?ticket="+url.QueryEscape(ticket3)+"&service="+url.QueryEscape(service))
		if w4.Code != http.StatusOK || !strings.Contains(body4, "cas:attributes") || !strings.Contains(body4, "cas:email") {
			t.Fatalf("CAS 3.0 应含属性: %d %s", w4.Code, body4)
		}
		// XML 可解析（CAS 协议规范结构；Go xml 解码按命名空间 URI 匹配）
		var resp struct {
			XMLName               xml.Name `xml:"http://www.yale.edu/tp/cas serviceResponse"`
			AuthenticationSuccess struct {
				User       string `xml:"user"`
				Attributes struct {
					Username string `xml:"username"`
					Nickname string `xml:"nickname"`
					Email    string `xml:"email"`
				} `xml:"attributes"`
			} `xml:"authenticationSuccess"`
		}
		if err := xml.Unmarshal(w4.Body.Bytes(), &resp); err != nil {
			t.Fatalf("XML 解析失败: %v", err)
		}
		if resp.AuthenticationSuccess.User != user.Username {
			t.Fatalf("XML 解析结果 user 不符: %v", resp)
		}
	})

	t.Run("wrong password rejected", func(t *testing.T) {
		w, body := casLoginPOST(t, user.Username, "wrong-"+testUserPassword, service)
		if w.Code != http.StatusOK || !strings.Contains(body, "用户名或密码错误") {
			t.Fatalf("错误密码应留在登录页: %d %s", w.Code, body)
		}
	})

	t.Run("validate requires whitelisted service", func(t *testing.T) {
		w, body := doGet(t, "/cas/serviceValidate?ticket=ST-fake&service="+url.QueryEscape("https://evil.example.com/cb"))
		if w.Code != http.StatusOK || !strings.Contains(body, "authenticationFailure") {
			t.Fatalf("非白名单 service 校验应失败: %d %s", w.Code, body)
		}
	})
}

// TestCASSingleSignOut 单点登出：logout 后 back-channel POST logoutRequest 到 service
func TestCASSingleSignOut(t *testing.T) {
	user, _ := testUser(t)

	var mu sync.Mutex
	received := map[string]string{} // sessionIndex(ticket) -> raw logoutRequest
	logoutSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		received[r.FormValue("logoutRequest")] = r.FormValue("logoutRequest")
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer logoutSrv.Close()

	service := logoutSrv.URL + "/cb"
	seedCASApp(t, service)
	t.Cleanup(func() {
		database.DB.Where("name = ?", "CAS 测试站").Delete(&models.App{})
	})

	// 登录拿 ST 与会话 Cookie
	w, _ := casLoginPOST(t, user.Username, testUserPassword, service)
	if w.Code != http.StatusFound {
		t.Fatalf("登录失败: %d %s", w.Code, w.Body.String())
	}
	loc, _ := url.Parse(w.Header().Get("Location"))
	ticket := loc.Query().Get("ticket")
	ck := casCookie(t, w)
	if ck == nil || ticket == "" {
		t.Fatal("登录应下发 Cookie 与 ST")
	}

	// /cas/logout：销毁平台会话 + Single Sign-Out
	w2 := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/cas/logout", nil)
	req.AddCookie(ck)
	testEngine.ServeHTTP(w2, req)
	if w2.Code != http.StatusOK {
		t.Fatalf("logout 应 200: %d %s", w2.Code, w2.Body.String())
	}

	// 会话已销毁
	if services.ValidateSession(ck.Value) != nil {
		t.Fatal("logout 后平台会话应被销毁")
	}

	// client 收到 logoutRequest（含 SessionIndex=ticket）
	deadline := time.Now().Add(3 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		mu.Lock()
		for body := range received {
			if strings.Contains(body, "<samlp:SessionIndex>"+ticket+"</samlp:SessionIndex>") &&
				strings.Contains(body, "samlp:LogoutRequest") {
				found = true
			}
		}
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		mu.Lock()
		dump := ""
		for body := range received {
			dump += body + "\n"
		}
		mu.Unlock()
		t.Fatalf("client 未收到 Single Sign-Out 通知: %s", dump)
	}
}

// TestCASLogoutRedirectsToService 登出回跳白名单 service
func TestCASLogoutRedirectsToService(t *testing.T) {
	user, _ := testUser(t)
	service := "https://cas-logout.example.com/after"
	seedCASApp(t, service)
	t.Cleanup(func() {
		database.DB.Where("name = ?", "CAS 测试站").Delete(&models.App{})
	})
	w, _ := casLoginPOST(t, user.Username, testUserPassword, service)
	ck := casCookie(t, w)
	if ck == nil {
		t.Fatal("登录应下发 Cookie")
	}
	w2 := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/cas/logout?service="+url.QueryEscape(service), nil)
	req.AddCookie(ck)
	testEngine.ServeHTTP(w2, req)
	if w2.Code != http.StatusFound || !strings.HasPrefix(w2.Header().Get("Location"), service) {
		t.Fatalf("logout 应 302 回 service: %d %s", w2.Code, w2.Header().Get("Location"))
	}
	_ = io.Discard
}

// TestCASConsumeTicketConcurrent CAS ST 一次性语义的并发回归：
// 两张并发校验同一 ST 时只有一方能成功（原子占用，杜绝"先查后写"竞态重复消费）。
func TestCASConsumeTicketConcurrent(t *testing.T) {
	user, _ := testUser(t)
	service := "https://cas-concurrent.example.com/cb"
	seedCASApp(t, service)
	t.Cleanup(func() {
		database.DB.Where("name = ?", "CAS 测试站").Delete(&models.App{})
	})

	w, _ := casLoginPOST(t, user.Username, testUserPassword, service)
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), service) {
		t.Fatalf("登录应 302 回 service: %d %s", w.Code, w.Body.String())
	}
	ticket := loc.Query().Get("ticket")

	const racers = 8
	results := make([]bool, racers) // results[i]=true 表示第 i 个并发校验成功
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, err := services.CASConsumeTicket(ticket, service)
			results[idx] = err == nil
		}(i)
	}
	wg.Wait()

	successes := 0
	for _, ok := range results {
		if ok {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("并发消费同一 ST 应恰好成功一次，实际 %d 次（结果 %v）", successes, results)
	}
}
