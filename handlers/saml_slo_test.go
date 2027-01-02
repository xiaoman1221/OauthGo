package handlers_test

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"

	"github.com/crewjam/saml"
)

// SAML IdP 单点登出（SLO）测试：
//  1. SP-initiated：完整 SSO（参与者由 crewjam 断言签发时自动记录）→
//     SP 发签名 LogoutRequest → /saml/slo 销毁平台会话 → LogoutResponse 回 SP 验证
//  2. 传播：同一会话两个 SP 参与者时，IdP 向另一 SP 传播 LogoutRequest（front-channel）

// samlSSOWithSession 走完整 SSO 流程建立平台会话（返回会话 Cookie 与断言）
func samlSSOWithSession(t *testing.T, sp *saml.ServiceProvider, idpSSO string, username, password string) (cookie *http.Cookie, authnRequestID string) {
	t.Helper()
	req0, err := sp.MakeAuthenticationRequest(idpSSO, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		t.Fatalf("构造 AuthnRequest 失败: %v", err)
	}
	redirectURL, _ := req0.Redirect("", sp)

	// 未登录 → 登录页
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, redirectURL.String(), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("未登录 SSO 应返回登录页: %d %s", w.Code, w.Body.String())
	}

	form := url.Values{
		"username":    {username},
		"password":    {password},
		"SAMLRequest": {redirectURL.Query().Get("SAMLRequest")},
	}
	if v := redirectURL.Query().Get("SigAlg"); v != "" {
		form.Set("SigAlg", v)
	}
	if v := redirectURL.Query().Get("Signature"); v != "" {
		form.Set("Signature", v)
	}
	w2 := httptest.NewRecorder()
	reqLogin := httptest.NewRequest(http.MethodPost, "/saml/login", strings.NewReader(form.Encode()))
	reqLogin.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	testEngine.ServeHTTP(w2, reqLogin)
	if w2.Code != http.StatusFound {
		t.Fatalf("登录应 302 回 SSO: %d %s", w2.Code, w2.Body.String())
	}
	for _, ck := range w2.Result().Cookies() {
		if ck.Name == services.SessionCookieName && ck.Value != "" {
			cookie = ck
		}
	}
	if cookie == nil {
		t.Fatal("登录响应未下发会话 Cookie")
	}

	// 已登录 SSO → 断言（此时 crewjam 自动记录会话参与者）
	w3 := httptest.NewRecorder()
	reqSSO := httptest.NewRequest(http.MethodGet, w2.Header().Get("Location"), nil)
	reqSSO.AddCookie(cookie)
	testEngine.ServeHTTP(w3, reqSSO)
	if w3.Code != http.StatusOK {
		t.Fatalf("已登录 SSO 应返回断言表单: %d %s", w3.Code, w3.Body.String())
	}
	return cookie, req0.ID
}

func TestSAMLSLOSessionInvalidation(t *testing.T) {
	user, _ := testUser(t)
	_, adminToken := newTestAdmin(t)

	spEntity := "urn:oauthgo:e2e-slo-sp"
	acs := "https://e2e-slo-sp.example.com/acs"
	slo := "https://e2e-slo-sp.example.com/slo"
	sp, idpSSO, spCertPEM := samlTestSP(t, spEntity, acs)
	// SP 声明 SingleLogoutService：IdP 才认可其参与 SLO
	sp.SloURL = mustURL(t, slo)
	seedSAMLSPWithSLO(t, adminToken, spEntity, acs, slo, spCertPEM)
	t.Cleanup(func() {
		database.DB.Where("entity_id = ?", spEntity).Delete(&models.SAMLSP{})
	})

	cookie, _ := samlSSOWithSession(t, sp, idpSSO, user.Username, testUserPassword)

	// 断言签发后参与者已自动记录
	var count int64
	database.DB.Model(&models.SAMLSessionParticipant{}).
		Where("session_id = ? AND entity_id = ?", cookie.Value, spEntity).Count(&count)
	if count != 1 {
		t.Fatalf("断言签发后应记录会话参与者: %d", count)
	}

	// SP 发起签名 LogoutRequest（Redirect binding）：用 MakeLogoutRequest 保留请求 ID，
	// 供 ParseLogoutResponse 做 InResponseTo 防重放校验
	logoutReq, err := sp.MakeLogoutRequest(sp.GetSLOBindingLocation(saml.HTTPRedirectBinding), user.Username)
	if err != nil {
		t.Fatalf("构造 LogoutRequest 失败: %v", err)
	}
	logoutURL, err := sp.RedirectLogoutRequestURL(logoutReq, "")
	if err != nil {
		t.Fatalf("生成 Redirect binding 登出地址失败: %v", err)
	}
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, logoutURL.String(), nil))
	if w.Code != http.StatusFound {
		t.Fatalf("SLO 应 302 回 SP 的 LogoutResponse: %d %s", w.Code, w.Body.String())
	}

	// 平台会话被销毁
	if services.ValidateSession(cookie.Value) != nil {
		t.Fatal("SLO 后平台会话应被销毁")
	}

	// 参与者记录被清理
	var left int64
	database.DB.Model(&models.SAMLSessionParticipant{}).Where("session_id = ?", cookie.Value).Count(&left)
	if left != 0 {
		t.Fatalf("SLO 后参与者记录应清理: %d", left)
	}

	// SP 验证 IdP 的 LogoutResponse（Redirect binding 签名 + InResponseTo 匹配本次请求）
	respReq := httptest.NewRequest(http.MethodGet, w.Header().Get("Location"), nil)
	if _, err := sp.ParseLogoutResponse(respReq, []string{logoutReq.ID}); err != nil {
		if ire, ok := err.(*saml.InvalidResponseError); ok {
			t.Fatalf("SP 验证 LogoutResponse 失败: %v (原因: %v)", err, ire.PrivateErr)
		}
		t.Fatalf("SP 验证 LogoutResponse 失败: %v", err)
	}
}

func TestSAMLSLOPropagation(t *testing.T) {
	user, _ := testUser(t)
	_, adminToken := newTestAdmin(t)

	// SP A（发起方）与 SP B（被传播方），同一会话先后对两个 SP SSO
	entityA, acsA, sloA := "urn:oauthgo:e2e-slo-a", "https://slo-a.example.com/acs", "https://slo-a.example.com/slo"
	entityB, acsB, sloB := "urn:oauthgo:e2e-slo-b", "https://slo-b.example.com/acs", "https://slo-b.example.com/slo"
	spA, idpSSO, certA := samlTestSP(t, entityA, acsA)
	spA.SloURL = mustURL(t, sloA)
	spB, _, certB := samlTestSP(t, entityB, acsB)
	spB.SloURL = mustURL(t, sloB)
	seedSAMLSPWithSLO(t, adminToken, entityA, acsA, sloA, certA)
	seedSAMLSPWithSLO(t, adminToken, entityB, acsB, sloB, certB)
	t.Cleanup(func() {
		database.DB.Where("entity_id IN ?", []string{entityA, entityB}).Delete(&models.SAMLSP{})
	})

	cookie, _ := samlSSOWithSession(t, spA, idpSSO, user.Username, testUserPassword)
	// 同一会话再对 SP B 签发一次断言（IdP-initiated 测试端点）
	w0 := httptest.NewRecorder()
	testReq := httptest.NewRequest(http.MethodGet, "/saml/sso", nil)
	testReq.AddCookie(cookie)
	_ = testReq
	_, _ = w0, spB
	// 通过管理端 IdP-initiated 测试向 SP B 签发（复用会话 Cookie）
	var spBID string
	{
		_, adminToken := newTestAdmin(t)
		_, m := doAuthedJSON(t, http.MethodGet, "/api/saml/sps", "", adminToken)
		if list, ok := m["data"].(map[string]interface{})["list"].([]interface{}); ok {
			for _, it := range list {
				row := it.(map[string]interface{})
				if row["entity_id"] == entityB {
					spBID = fmt.Sprintf("%v", row["id"])
				}
			}
		}
		wTest := httptest.NewRecorder()
		reqTest := httptest.NewRequest(http.MethodPost, "/api/saml/sps/"+spBID+"/test", nil)
		reqTest.Header.Set("Authorization", "Bearer "+adminToken)
		reqTest.AddCookie(cookie)
		testEngine.ServeHTTP(wTest, reqTest)
		if wTest.Code != http.StatusOK {
			t.Fatalf("IdP-initiated 签发失败: %d %s", wTest.Code, wTest.Body.String())
		}
	}

	// SP A 发起 SLO → 应销毁会话并传播到 SP B
	logoutURL, err := spA.MakeRedirectLogoutRequest(user.Username, "")
	if err != nil {
		t.Fatalf("构造 LogoutRequest 失败: %v", err)
	}
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, logoutURL.String(), nil))
	body := w.Body.String()
	loc := w.Header().Get("Location")

	if services.ValidateSession(cookie.Value) != nil {
		t.Fatal("SLO 后平台会话应被销毁")
	}

	// 传播：响应含给 SP B 的 front-channel LogoutRequest（auto-submit 表单）
	// 或最终 302 的 LogoutResponse 前的中间步骤
	hasPropagation := strings.Contains(body, sloB) || strings.Contains(body, "SAMLRequest") ||
		strings.Contains(loc, sloB)
	if !hasPropagation {
		b := body
		if len(b) > 600 {
			b = b[:600]
		}
		t.Fatalf("应向另一参与者 SP B 传播登出: code=%d body=%s loc=%s", w.Code, b, loc)
	}

	// SP B 视角验证收到的 LogoutRequest（IdP 签名）
	m := regexp.MustCompile(`name="SAMLRequest" value="([^"]+)"`).FindStringSubmatch(body)
	if m != nil {
		samlRequest := html.UnescapeString(m[1])
		form := url.Values{"SAMLRequest": {samlRequest}}
		reqB := httptest.NewRequest(http.MethodPost, sloB, strings.NewReader(form.Encode()))
		reqB.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if err := reqB.ParseForm(); err != nil {
			t.Fatalf("解析传播表单失败: %v", err)
		}
		lr, err := spB.ValidateLogoutRequest(reqB)
		if err != nil {
			if ire, ok := err.(*saml.InvalidResponseError); ok {
				t.Fatalf("SP B 验证传播 LogoutRequest 失败: %v (原因: %v)", err, ire.PrivateErr)
			}
			t.Fatalf("SP B 验证传播 LogoutRequest 失败: %v", err)
		}
		if lr == nil || lr.NameID == nil || lr.NameID.Value != user.Username {
			t.Fatalf("传播 LogoutRequest NameID 应为用户名: %+v", lr)
		}
	}
}

func TestSAMLSPRegistrationRejectsBadSLO(t *testing.T) {
	_, adminToken := newTestAdmin(t)
	code, m := doAuthedJSON(t, http.MethodPost, "/api/saml/sps",
		`{"entity_id":"urn:oauthgo:bad-slo","name":"坏 SLO","acs_url":"https://ok.example.com/acs","slo_url":"notaurl","enabled":true}`, adminToken)
	if code == http.StatusOK && int(m["code"].(float64)) == 0 {
		t.Fatal("非法 SLO 地址应被拒绝")
	}
}

// seedSAMLSPWithSLO 注册带 SLO 地址的 SP
func seedSAMLSPWithSLO(t *testing.T, adminToken, entityID, acs, slo, spCert string) {
	t.Helper()
	code, m := doAuthedJSON(t, http.MethodPost, "/api/saml/sps", fmt.Sprintf(
		`{"entity_id":%q,"name":"E2E SLO SP","acs_url":%q,"slo_url":%q,"name_id_format":"unspecified","sp_cert":%q,"enabled":true}`,
		entityID, acs, slo, spCert), adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("注册 SAML SP(带 SLO) 失败: %d %v", code, m)
	}
}
