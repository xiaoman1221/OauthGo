package handlers_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"html"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"

	"github.com/crewjam/saml"
)

// SAML IdP 端全链路测试：用 crewjam ServiceProvider 充当真实 SP 客户端，
// 覆盖「metadata → 发起 SSO → 登录页 → 账密登录 → 断言签发 → SP 验证」与管理端 CRUD。

func samlIdpTestKeyPair(t *testing.T) (*rsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "oauthgo-e2e-sp"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成证书失败: %v", err)
	}
	return key, &x509.Certificate{Raw: der}
}

// samlTestSP 构造 crewjam ServiceProvider，从 OauthGo /saml/metadata 拉取 IdP 配置；
// 返回的 certPEM 用于注册 SP（IdP 验证签名 AuthnRequest 需要）
func samlTestSP(t *testing.T, spEntity, acs string) (*saml.ServiceProvider, string, string) {
	t.Helper()
	key, cert := samlIdpTestKeyPair(t)
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))

	metaW := httptest.NewRecorder()
	testEngine.ServeHTTP(metaW, httptest.NewRequest(http.MethodGet, "/saml/metadata", nil))
	if metaW.Code != http.StatusOK {
		t.Fatalf("获取 IdP metadata 失败: %d %s", metaW.Code, metaW.Body.String())
	}
	idpMeta := &saml.EntityDescriptor{}
	if err := xml.Unmarshal(metaW.Body.Bytes(), idpMeta); err != nil {
		t.Fatalf("IdP metadata 解析失败: %v", err)
	}
	if len(idpMeta.IDPSSODescriptors) == 0 || len(idpMeta.IDPSSODescriptors[0].SingleSignOnServices) == 0 {
		t.Fatal("IdP metadata 缺少 SSO 端点")
	}
	idpSSO := idpMeta.IDPSSODescriptors[0].SingleSignOnServices[0].Location

	sp := &saml.ServiceProvider{
		Key:                         key,
		Certificate:                 cert,
		EntityID:                    spEntity,
		AcsURL:                      mustURL(t, acs),
		IDPMetadata:                 idpMeta,
		SignatureMethod:             "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
		AuthnNameIDFormat:           saml.UnspecifiedNameIDFormat,
		SendUnspecifiedNameIDFormat: true,
	}
	return sp, idpSSO, certPEM
}

func mustURL(t *testing.T, raw string) url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("URL 解析失败: %v", err)
	}
	return *u
}

// seedSAMLSP 通过管理端 API 注册一个测试 SP
func seedSAMLSP(t *testing.T, adminToken, entityID, acs, spCert string) {
	t.Helper()
	code, m := doAuthedJSON(t, http.MethodPost, "/api/saml/sps", fmt.Sprintf(
		`{"entity_id":%q,"name":"E2E SP","acs_url":%q,"name_id_format":"unspecified","sp_cert":%q,"enabled":true}`, entityID, acs, spCert), adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("注册 SAML SP 失败: %d %v", code, m)
	}
}

// TestSAMLIdPManagement 管理端：证书信息、SP CRUD、权限控制
func TestSAMLIdPManagement(t *testing.T) {
	_, adminToken := newTestAdmin(t)
	_, userToken := testUser(t)

	// 非 admin 访问管理端被拒
	if code, _ := doAuthedJSON(t, http.MethodGet, "/api/saml/sps", "", userToken); code != http.StatusForbidden {
		t.Fatalf("非 admin 应 403: %d", code)
	}

	// 证书自动生成并可查询
	code, m := doAuthedJSON(t, http.MethodGet, "/api/saml/cert", "", adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("查询 SAML 证书失败: %d %v", code, m)
	}
	data := m["data"].(map[string]interface{})
	certPEM, _ := data["certificate"].(string)
	if !strings.Contains(certPEM, "BEGIN CERTIFICATE") {
		t.Fatalf("证书 PEM 格式异常: %v", data)
	}

	// 创建 SP
	acs := "https://mgmt-sp.example.com/acs"
	_, _, mgmtCert := samlTestSP(t, "https://mgmt-sp.example.com/metadata", acs)
	seedSAMLSP(t, adminToken, "https://mgmt-sp.example.com/metadata", acs, mgmtCert)

	// EntityID 重复创建应被拒绝
	if code, m := doAuthedJSON(t, http.MethodPost, "/api/saml/sps", fmt.Sprintf(
		`{"entity_id":"https://mgmt-sp.example.com/metadata","name":"重复","acs_url":%q,"name_id_format":"unspecified","enabled":true}`, acs), adminToken); code == http.StatusOK && int(m["code"].(float64)) == 0 {
		t.Fatal("重复 EntityID 未被拒绝")
	}

	// 列表含新 SP 且带创建人信息
	code, m = doAuthedJSON(t, http.MethodGet, "/api/saml/sps", "", adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("查询 SP 列表失败: %d %v", code, m)
	}
	dataList := m["data"].(map[string]interface{})
	list, _ := dataList["list"].([]interface{})
	owners, _ := dataList["owners"].(map[string]interface{})
	var spID string
	found := false
	for _, it := range list {
		if row, ok := it.(map[string]interface{}); ok && row["entity_id"] == "https://mgmt-sp.example.com/metadata" {
			found = true
			spID = fmt.Sprintf("%v", row["id"])
			ownerID := fmt.Sprintf("%v", row["owner_id"])
			if ownerID == "0" {
				t.Fatalf("SP 缺少创建人 owner_id: %v", row)
			}
			owner, ok := owners[ownerID].(map[string]interface{})
			if !ok || owner["name"] == "" {
				t.Fatalf("owners 映射缺少创建人昵称: %v", owners)
			}
		}
	}
	if !found {
		t.Fatalf("列表未包含新注册 SP: %v", list)
	}

	// 更新
	code, m = doAuthedJSON(t, http.MethodPut, "/api/saml/sps/"+spID,
		fmt.Sprintf(`{"id":%s,"entity_id":"https://mgmt-sp.example.com/metadata","name":"E2E SP 改","acs_url":%q,"name_id_format":"unspecified","enabled":false}`, spID, acs), adminToken)
	if code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("更新 SP 失败: %d %v", code, m)
	}

	// 禁用后 IdP 拒绝该 SP 的 SSO 请求
	sp, idpSSO, _ := samlTestSP(t, "https://mgmt-sp.example.com/metadata", acs)
	req0, _ := sp.MakeAuthenticationRequest(idpSSO, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	redirectURL, _ := req0.Redirect("", sp)
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, redirectURL.String(), nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("禁用 SP 的 SSO 请求应被拒绝: %d %s", w.Code, w.Body.String())
	}

	// 重新启用
	_, _ = doAuthedJSON(t, http.MethodPut, "/api/saml/sps/"+spID,
		fmt.Sprintf(`{"id":%s,"entity_id":"https://mgmt-sp.example.com/metadata","name":"E2E SP 改","acs_url":%q,"name_id_format":"unspecified","sp_cert":%q,"enabled":true}`, spID, acs, mgmtCert), adminToken)

	// 删除
	if code, m := doAuthedJSON(t, http.MethodDelete, "/api/saml/sps/"+spID, "", adminToken); code != http.StatusOK || int(m["code"].(float64)) != 0 {
		t.Fatalf("删除 SP 失败: %d %v", code, m)
	}
}

// TestSAMLIdPSSOFlow SP-initiated 全链路：发起 → 登录页 → 登录 → 断言 → SP 验证
func TestSAMLIdPSSOFlow(t *testing.T) {
	user, _ := testUser(t)
	_, adminToken := newTestAdmin(t)

	spEntity := "urn:oauthgo:e2e-sp"
	acs := "https://e2e-sp.example.com/acs"
	sp, idpSSO, spCertPEM := samlTestSP(t, spEntity, acs)
	seedSAMLSP(t, adminToken, spEntity, acs, spCertPEM)
	t.Cleanup(func() {
		database.DB.Where("entity_id = ?", spEntity).Delete(&models.SAMLSP{})
	})

	// 1. SP 发起 AuthnRequest（Redirect binding）
	req0, _ := sp.MakeAuthenticationRequest(idpSSO, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	redirectURL, _ := req0.Redirect("", sp)

	// 2. 未登录访问 /saml/sso → 登录页（POST /saml/login 的 HTML 表单）
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, redirectURL.String(), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("未登录 SSO 应返回登录页: %d %s", w.Code, w.Body.String())
	}
	loginHTML := w.Body.String()
	if !strings.Contains(loginHTML, "/saml/login") {
		t.Fatal("登录页缺少表单提交地址")
	}
	samlRequest := redirectURL.Query().Get("SAMLRequest")
	if samlRequest == "" {
		t.Fatal("AuthnRequest 缺失")
	}

	// 3. 账密登录 POST /saml/login（透传签名参数，模拟浏览器提交 hidden 字段）→ 302 回 /saml/sso
	form := url.Values{
		"username":    {user.Username},
		"password":    {testUserPassword},
		"SAMLRequest": {samlRequest},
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
	ssoLocation := w2.Header().Get("Location")
	if !strings.Contains(ssoLocation, "/saml/sso") {
		t.Fatalf("登录后应回 /saml/sso: %s", ssoLocation)
	}

	// 4. 带会话 Cookie 访问 /saml/sso → auto-submit 表单（SAMLResponse）
	var loginCookie *http.Cookie
	for _, ck := range w2.Result().Cookies() {
		if ck.Name == services.SessionCookieName && ck.Value != "" {
			loginCookie = ck
		}
	}
	if loginCookie == nil {
		t.Fatal("登录响应未下发会话 Cookie")
	}
	w3 := httptest.NewRecorder()
	reqSSO := httptest.NewRequest(http.MethodGet, ssoLocation, nil)
	reqSSO.AddCookie(loginCookie)
	testEngine.ServeHTTP(w3, reqSSO)
	if w3.Code != http.StatusOK {
		t.Fatalf("已登录 SSO 应返回断言表单: %d %s", w3.Code, w3.Body.String())
	}
	responseHTML := w3.Body.String()
	m := regexpSAMLResponse.FindStringSubmatch(responseHTML)
	if m == nil {
		t.Fatalf("断言表单缺少 SAMLResponse: %s", responseHTML)
	}
	samlResponse := html.UnescapeString(m[1])
	if !strings.Contains(responseHTML, `action="`+acs) {
		t.Fatalf("表单 action 应指向 SP ACS: %s", responseHTML)
	}

	// 5. SP 侧验证断言（签名、受众、InResponseTo）
	body := url.Values{"SAMLResponse": {samlResponse}}
	postReq := httptest.NewRequest(http.MethodPost, acs, strings.NewReader(body.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := postReq.ParseForm(); err != nil {
		t.Fatalf("解析表单失败: %v", err)
	}
	assertion, err := sp.ParseResponse(postReq, []string{req0.ID})
	if err != nil {
		if ire, ok := err.(*saml.InvalidResponseError); ok {
			t.Fatalf("SP 验证断言失败: %v (原因: %v)", err, ire.PrivateErr)
		}
		t.Fatalf("SP 验证断言失败: %v", err)
	}
	if assertion.Subject == nil || assertion.Subject.NameID == nil || assertion.Subject.NameID.Value != user.Username {
		t.Fatalf("断言 NameID 应为用户名: %+v", assertion.Subject)
	}
}

var regexpSAMLResponse = regexp.MustCompile(`name="SAMLResponse" value="([^"]+)"`)

// TestSAMLIdPMetadata 公开端点：XML 可解析且含 SSO 端点
func TestSAMLIdPMetadata(t *testing.T) {
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/saml/metadata", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("metadata 状态码异常: %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "SingleSignOnService") {
		t.Fatal("metadata 缺少 SingleSignOnService")
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "xml") {
		t.Fatalf("metadata Content-Type 异常: %s", w.Header().Get("Content-Type"))
	}
}

// TestSAMLChannelRegistered SAML 渠道已注册为登录方式
func TestSAMLChannelRegistered(t *testing.T) {
	var count int64
	database.DB.Model(&models.Provider{}).Where("name = ?", "saml").Count(&count)
	if count == 0 {
		t.Fatal("saml 渠道未注册到 providers")
	}
}
