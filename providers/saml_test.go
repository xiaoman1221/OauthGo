package providers

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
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

	"github.com/crewjam/saml"
)

// SAML 渠道双端对打测试：用 crewjam 的 IdentityProvider 充当真实 IdP，
// OauthGo SAMLProvider 作为 SP，覆盖「发起 → 签发 → 回调验证 → 属性映射」全链路。
// 测试中 SP 与 IdP 共用同一对证书（真实部署中各自独立，不影响协议正确性验证）。

const (
	testSPEntityID = "http://localhost:18999/acs"
	testSPACS      = "http://localhost:18999/acs"
)

// samlTestKeyPair 生成测试用 RSA 2048 自签证书
func samlTestKeyPair(t *testing.T) (*rsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-saml"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成证书失败: %v", err)
	}
	return key, &x509.Certificate{Raw: der}
}

func pemEncodePair(cert *x509.Certificate, key *rsa.PrivateKey) (string, string) {
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	return certPEM, keyPEM
}

func mustParseURL(t *testing.T, raw string) url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("URL 解析失败: %v", err)
	}
	return *u
}

func boolPtr(b bool) *bool { return &b }

// mockSPRegistry crewjam ServiceProviderProvider：固定 SP 注册表
type mockSPRegistry struct {
	descriptors map[string]*saml.EntityDescriptor
}

func (m *mockSPRegistry) GetServiceProvider(_ *http.Request, id string) (*saml.EntityDescriptor, error) {
	if d, ok := m.descriptors[id]; ok {
		return d, nil
	}
	return nil, fmt.Errorf("unknown SP %s", id)
}

// mockSessionProvider crewjam SessionProvider：返回固定用户会话
type mockSessionProvider struct {
	nameID string
	email  string
}

func (m *mockSessionProvider) GetSession(_ http.ResponseWriter, _ *http.Request, _ *saml.IdpAuthnRequest) *saml.Session {
	now := time.Now()
	return &saml.Session{
		ID:         "sess-1",
		CreateTime: now,
		ExpireTime: now.Add(time.Hour),
		Index:      "sess-1",
		NameID:     m.nameID,
		// IdP 会话声明稳定 NameID 格式；未声明时 crewjam 默认发 transient
		NameIDFormat: "urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified",
		UserName:   m.nameID,
		UserEmail:  m.email,
	}
}

// buildSPEntityDescriptor 构造带签名证书的 SP descriptor（IdP 验证 AuthnRequest 签名需要）
func buildSPEntityDescriptor(spCert *x509.Certificate) *saml.EntityDescriptor {
	return &saml.EntityDescriptor{
		EntityID: testSPEntityID,
		SPSSODescriptors: []saml.SPSSODescriptor{
			{
				SSODescriptor: saml.SSODescriptor{
					KeyDescriptors: []saml.KeyDescriptor{
						{
							Use: "signing",
							KeyInfo: saml.KeyInfo{
								X509Data: saml.X509Data{
									X509Certificates: []saml.X509Certificate{
										{Data: base64.StdEncoding.EncodeToString(spCert.Raw)},
									},
								},
							},
						},
					},
				},
				AssertionConsumerServices: []saml.IndexedEndpoint{
					{Binding: saml.HTTPPostBinding, Location: testSPACS, IsDefault: boolPtr(true), Index: 1},
				},
			},
		},
	}
}

var currentTestIdP *saml.IdentityProvider

// buildTestIdP 构造 crewjam IdentityProvider（SP 与 IdP 共用 key/cert）与其 metadata XML
func buildTestIdP(t *testing.T, nameID, email string) (string, *rsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, cert := samlTestKeyPair(t)

	idp := &saml.IdentityProvider{
		Key:                     key,
		Certificate:             cert,
		MetadataURL:             mustParseURL(t, "https://idp.example.com/saml/metadata"),
		SSOURL:                  mustParseURL(t, "https://idp.example.com/saml/sso"),
		ServiceProviderProvider: &mockSPRegistry{descriptors: map[string]*saml.EntityDescriptor{testSPEntityID: buildSPEntityDescriptor(cert)}},
		SessionProvider:         &mockSessionProvider{nameID: nameID, email: email},
		SignatureMethod:         "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
	}
	currentTestIdP = idp

	metaXML, err := xml.MarshalIndent(idp.Metadata(), "", "  ")
	if err != nil {
		t.Fatalf("IdP metadata 序列化失败: %v", err)
	}
	return string(metaXML), key, cert
}

// buildTestSP 构造 OauthGo SAMLProvider（SP 角色）
func buildTestSP(t *testing.T, idpMetadataXML, certPEM, keyPEM string, extra map[string]interface{}) *SAMLProvider {
	t.Helper()
	return &SAMLProvider{cfg: Config{
		ClientID:    idpMetadataXML,
		RedirectURL: testSPACS,
		Extra:       extra,
		SAMLCertPEM: certPEM,
		SAMLKeyPEM:  keyPEM,
	}}
}

var samlResponseRe = regexp.MustCompile(`name="SAMLResponse" value="([^"]+)"`)

// runIdPSSO 模拟浏览器：带 AuthnRequest 访问 IdP SSO，提取 auto-submit 表单中的 SAMLResponse
func runIdPSSO(t *testing.T, authURL string) string {
	t.Helper()
	req := httptest.NewRequest("GET", authURL, nil)
	rec := httptest.NewRecorder()
	currentTestIdP.ServeSSO(rec, req)
	if rec.Code != http.StatusOK && rec.Code != http.StatusFound {
		t.Fatalf("IdP SSO 响应异常: %d %s", rec.Code, rec.Body.String())
	}
	m := samlResponseRe.FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatalf("IdP 响应中未找到 SAMLResponse: %s", rec.Body.String())
	}
	// crewjam 表单经 html/template 输出，base64 的 + 被转义为 &#43;，需还原
	return html.UnescapeString(m[1])
}

// TestSAMLSPFullFlow SP 发起 → IdP 签发 → SP 验证解析 全链路（含防重放）
func TestSAMLSPFullFlow(t *testing.T) {
	idpMetaXML, idpKey, idpCert := buildTestIdP(t, "zhang.san@corp.example.com", "zhang.san@corp.example.com")
	certPEM, keyPEM := pemEncodePair(idpCert, idpKey)
	sp := buildTestSP(t, idpMetaXML, certPEM, keyPEM, nil)

	// 1. 发起登录：GetAuthURL 生成 Redirect binding 地址
	state := "e2e-state-123"
	authURL := sp.GetAuthURL(state)
	if authURL == "" {
		t.Fatal("GetAuthURL 返回空")
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("跳转地址解析失败: %v", err)
	}
	if !strings.Contains(u.RawQuery, "SAMLRequest=") {
		t.Fatal("跳转地址缺少 SAMLRequest")
	}
	if u.Query().Get("RelayState") != state {
		t.Fatalf("RelayState 不匹配: %s", u.Query().Get("RelayState"))
	}

	// 2. 模拟 IdP 签发 Response（auto-submit 表单）
	samlResponse := runIdPSSO(t, authURL)
	if samlResponse == "" {
		t.Fatal("SAMLResponse 为空")
	}

	// 3. SP 验证：POST form 回调（SAMLResponse + RelayState）
	body := url.Values{"SAMLResponse": {samlResponse}, "RelayState": {state}}
	callbackReq := httptest.NewRequest("POST", testSPACS, strings.NewReader(body.Encode()))
	callbackReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	info, err := sp.ConsumeSAMLResponse(callbackReq)
	if err != nil {
		t.Fatalf("ConsumeSAMLResponse 失败: %v", err)
	}
	if info.OpenID != "zhang.san@corp.example.com" {
		t.Fatalf("OpenID 不匹配: %s", info.OpenID)
	}
	if info.Email != "zhang.san@corp.example.com" {
		t.Fatalf("Email 不匹配: %s", info.Email)
	}

	// 4. 防重放：同一 Response 再次回调（AuthnRequest ID 已消费）应被拒绝
	replayReq := httptest.NewRequest("POST", testSPACS, strings.NewReader(body.Encode()))
	replayReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := sp.ConsumeSAMLResponse(replayReq); err == nil {
		t.Fatal("重放回调未被拒绝")
	}
}

// TestSAMLSPTransientNameIDRejected transient NameID 无法作为唯一标识，应拒绝并提示配置 attr_id
func TestSAMLSPTransientNameIDRejected(t *testing.T) {
	assertion := &saml.Assertion{
		Subject: &saml.Subject{
			NameID: &saml.NameID{Value: "abc123", Format: string(saml.TransientNameIDFormat)},
		},
	}
	if _, err := samlInfoFromAssertion(Config{}, assertion, ""); err == nil {
		t.Fatal("transient NameID 未被拒绝")
	}
	// 配置了 attr_id 属性后可用属性做主键
	assertion.AttributeStatements = []saml.AttributeStatement{{
		Attributes: []saml.Attribute{{Name: "uid", Values: []saml.AttributeValue{{Value: "alice"}}}},
	}}
	info, err := samlInfoFromAssertion(Config{}, assertion, "uid")
	if err != nil {
		t.Fatalf("配置 attr_id 后仍失败: %v", err)
	}
	if info.OpenID != "alice" {
		t.Fatalf("OpenID 不匹配: %s", info.OpenID)
	}
}

// TestSAMLSPAttrMapping 属性映射：显式 attr_* 覆盖 + 默认候选回退
func TestSAMLSPAttrMapping(t *testing.T) {
	assertion := &saml.Assertion{
		Subject: &saml.Subject{NameID: &saml.NameID{Value: "alice", Format: "urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified"}},
		AttributeStatements: []saml.AttributeStatement{{
			Attributes: []saml.Attribute{
				{Name: "mail", Values: []saml.AttributeValue{{Value: "alice@corp.example.com"}}},
				{Name: "displayName", Values: []saml.AttributeValue{{Value: "爱丽丝"}}},
				{Name: "sAMAccountName", Values: []saml.AttributeValue{{Value: "alice.ad"}}},
			},
		}},
	}
	// 默认候选：昵称取 displayName、邮箱取 mail、主键取 NameID
	info, err := samlInfoFromAssertion(Config{}, assertion, "")
	if err != nil {
		t.Fatalf("默认映射失败: %v", err)
	}
	if info.Nickname != "爱丽丝" || info.Email != "alice@corp.example.com" || info.OpenID != "alice" {
		t.Fatalf("默认映射结果不符: %+v", info)
	}
	// 显式 attr_id 覆盖：主键改取 sAMAccountName
	info2, err := samlInfoFromAssertion(Config{}, assertion, "sAMAccountName")
	if err != nil {
		t.Fatalf("显式映射失败: %v", err)
	}
	if info2.OpenID != "alice.ad" {
		t.Fatalf("显式 attr_id 未生效: %s", info2.OpenID)
	}
}

// TestSAMLSPMetadataFromURL IdP Metadata 以 URL 配置时拉取并缓存（httptest 模拟元数据端点）
func TestSAMLSPMetadataFromURL(t *testing.T) {
	idpMetaXML, _, idpCert := buildTestIdP(t, "u@example.com", "u@example.com")
	certPEM, keyPEM := pemEncodePair(idpCert, mustKeyOf(t, idpCert))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(idpMetaXML))
	}))
	defer srv.Close()

	sp := buildTestSP(t, "", certPEM, keyPEM, nil)
	sp.cfg.ClientID = srv.URL + "/metadata"

	// 第一次：拉取并缓存
	meta, err := sp.idpMetadata()
	if err != nil {
		t.Fatalf("URL metadata 拉取失败: %v", err)
	}
	if meta.EntityID == "" {
		t.Fatal("metadata EntityID 为空")
	}
	// 第二次：命中缓存（关掉服务器也能拿到）
	srv.Close()
	if _, err := sp.idpMetadata(); err != nil {
		t.Fatalf("metadata 缓存未生效: %v", err)
	}
}

// mustKeyOf 从证书反查不现实，测试里直接配对生成（供 URL 用例简化）
func mustKeyOf(t *testing.T, cert *x509.Certificate) *rsa.PrivateKey {
	t.Helper()
	// cert 由 samlTestKeyPair 生成并自带密钥关联，这里为满足测试签名重建无意义 ——
	// 直接生成一对并重新构造：SP 只用 cert/key 对做 SP metadata 与 AuthnRequest 签名，
	// 与 IdP 无关，因此独立生成即可。
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	return key
}
