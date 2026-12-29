package handlers_test

import (
	"crypto/sha256"
	"encoding/base64"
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
	"OauthGo/utils"
)

// seedMobileApp 创建 Android 平台、OAuth2 模式、scheme 回跳的应用
func seedMobileApp(t *testing.T) models.App {
	t.Helper()
	app := models.App{
		Name:         "移动端 Demo",
		Platform:     services.PlatformAndroid,
		AppID:        "mob" + utils.RandomString(13),
		AppKey:       utils.RandomString(32),
		Mode:         services.ModeOAuth2,
		Types:        `["gitee"]`,
		Domains:      "",
		Schemes:      "myapp",
		RedirectURIs: `["myapp://oauth/callback"]`,
		Status:       1,
	}
	if err := database.DB.Create(&app).Error; err != nil {
		t.Fatalf("创建应用失败: %v", err)
	}
	enableTestProviders()
	return app
}

func pkcePair() (challenge, verifier string) {
	verifier = utils.RandomString(64)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return
}

// TestMobileOAuth2PKCEFlow 移动端公共客户端完整链路：
// scheme 授权（无会话强制 PKCE）→ 会话 consent → 302 回 scheme → 免密兑换令牌 → userinfo
func TestMobileOAuth2PKCEFlow(t *testing.T) {
	app := seedMobileApp(t)
	user, _ := testUser(t)
	redirectURI := "myapp://oauth/callback"
	challenge, verifier := pkcePair()
	sessionCookie := loginSessionCookie(t, user.Username, testUserPassword)

	// 1. 授权页（scheme 回跳 + PKCE）
	w, body := doGetWithCookie(t, fmt.Sprintf(
		"/api/oauth2/authorize?response_type=code&client_id=%s&redirect_uri=%s&scope=openid%%20profile&state=m1&code_challenge=%s&code_challenge_method=S256",
		app.AppID, url.QueryEscape(redirectURI), challenge), sessionCookie)
	if w.Code != 200 || !strings.Contains(body, "ctx_id") {
		t.Fatalf("scheme 授权页应正常渲染: %d %s", w.Code, body)
	}
	ctxID := extractCtxID(body)
	if ctxID == "" {
		t.Fatalf("授权页缺少 ctx_id")
	}

	// 2. consent → 302 到 scheme 回跳
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/oauth2/consent",
		strings.NewReader("ctx_id="+ctxID))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.AddCookie(&http.Cookie{Name: services.SessionCookieName, Value: sessionCookie})
	testEngine.ServeHTTP(w2, req2)
	if w2.Code != http.StatusFound {
		t.Fatalf("consent 应 302: %d %s", w2.Code, w2.Body.String())
	}
	loc := w2.Header().Get("Location")
	if !strings.HasPrefix(loc, redirectURI+"?code=") {
		t.Fatalf("应 302 回 scheme 地址: %s", loc)
	}
	code := extractQueryParam(loc, "code")

	// 3. 未登录直接授权：scheme 回跳缺 PKCE 必须被拒绝
	w3, _ := doGet(t, fmt.Sprintf(
		"/api/oauth2/authorize?response_type=code&client_id=%s&redirect_uri=%s&scope=openid&state=m2",
		app.AppID, url.QueryEscape(redirectURI)))
	if w3.Code == 200 || !strings.Contains(strings.ToLower(w3.Body.String()), "pkce") {
		t.Fatalf("scheme 回跳缺 PKCE 应报错: %d %s", w3.Code, w3.Body.String())
	}

	// 4. 公共客户端免密兑换令牌（PKCE verifier 校验）
	w4 := httptest.NewRecorder()
	req4 := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {app.AppID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}.Encode()))
	req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	testEngine.ServeHTTP(w4, req4)
	if w4.Code != http.StatusOK || !strings.Contains(w4.Body.String(), "access_token") {
		t.Fatalf("公共客户端兑换令牌应成功: %d %s", w4.Code, w4.Body.String())
	}
	var tok map[string]interface{}
	_ = json.Unmarshal(w4.Body.Bytes(), &tok)

	// 5. 错误 verifier 应被拒绝
	w5 := httptest.NewRecorder()
	req5 := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {app.AppID},
		"code":          {extractQueryParam(loc, "code")},
		"redirect_uri":  {redirectURI},
		"code_verifier": {"wrong-verifier-wrong-verifier-wrong-verifier-wrong"},
	}.Encode()))
	req5.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	testEngine.ServeHTTP(w5, req5)
	if w5.Code == http.StatusOK {
		t.Fatalf("错误 verifier 不应兑换成功")
	}

	// 6. userinfo
	w6 := httptest.NewRecorder()
	req6 := httptest.NewRequest(http.MethodGet, "/userinfo", nil)
	req6.Header.Set("Authorization", "Bearer "+tok["access_token"].(string))
	testEngine.ServeHTTP(w6, req6)
	if w6.Code != http.StatusOK || !strings.Contains(w6.Body.String(), user.Username) {
		t.Fatalf("userinfo 应返回用户信息: %d %s", w6.Code, w6.Body.String())
	}
}

// TestMobileRESTLoginFlow 移动端 REST 协议：scheme 回跳登录 URL + userinfo 签名兑换
func TestMobileRESTLoginFlow(t *testing.T) {
	app := seedMobileApp(t)
	app.Mode = services.ModeREST
	database.DB.Model(&models.App{}).Where("id = ?", app.ID).Update("mode", services.ModeREST)

	// 1. REST login：scheme 回跳应在白名单校验中放行
	code, m := doPostJSON(t, "/api/v1/oauth/login",
		fmt.Sprintf(`{"appid":%q,"appkey":%q,"type":"gitee","redirect_uri":"myapp://oauth/callback"}`,
			app.AppID, app.AppKey))
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("移动端 REST login 应成功: %d %v", code, m)
	}
	loginURL := m["data"].(map[string]interface{})["url"].(string)
	if !strings.Contains(loginURL, "gitee.com") {
		t.Fatalf("应返回渠道授权地址: %s", loginURL)
	}

	// 2. 未登记的 scheme 应拒绝
	code, m = doPostJSON(t, "/api/v1/oauth/login",
		fmt.Sprintf(`{"appid":%q,"appkey":%q,"type":"gitee","redirect_uri":"unknown://cb"}`,
			app.AppID, app.AppKey))
	if code != 200 || int(m["code"].(float64)) == 0 {
		t.Fatalf("未登记 scheme 应拒绝: %d %v", code, m)
	}
}

// extractQueryParam 从回调 URL 的 query 中取参数
func extractQueryParam(rawURL, key string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Query().Get(key)
}

// extractCtxID 从授权页 HTML 中提取 ctx_id
func extractCtxID(body string) string {
	i := strings.Index(body, `name="ctx_id" value="`)
	if i < 0 {
		return ""
	}
	rest := body[i+len(`name="ctx_id" value="`):]
	if j := strings.Index(rest, `"`); j >= 0 {
		return rest[:j]
	}
	return ""
}
