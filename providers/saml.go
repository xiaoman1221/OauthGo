package providers

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
)

// SAMLProvider SAML 2.0 统一认证渠道（SP 角色，HTTP-Redirect 发起 / HTTP-POST 回调）。
//
// 协议流程（Web Browser SSO Profile）：
//  1. SP 构造 AuthnRequest（Redirect binding，SAMLRequest=deflate+base64，RelayState=state）302 跳 IdP
//  2. IdP 验证用户后以 HTTP-POST 表单回传 SAMLResponse（base64 编码的签名 Response）
//  3. SP 验证签名（IdP 证书 / audience / 时间窗 / InResponseTo）后解析属性完成登录
//
// 配置：ClientID 存 IdP Metadata（Metadata URL 或 XML 原文，以 "<?xml"/"<" 开头视为原文）；
// Extra：name_id_format（请求的 NameID 格式）、attr_id/attr_nickname/attr_email/attr_avatar
// 属性映射（同名约定与 LDAP 渠道一致）。
// SP 证书由系统全局 SAML 证书提供（Config.SAMLKeyPEM / SAMLCertPEM，handlers 注入），
// 用于 AuthnRequest 签名（Redirect binding query 签名）与 IdP 侧识别本 SP。
type SAMLProvider struct {
	cfg    Config
	client *http.Client
}

func (p *SAMLProvider) Name() string { return "saml" }

func (p *SAMLProvider) httpClient() *http.Client {
	if p.client != nil {
		return p.client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

const (
	defaultSAMLNameIDFormat = "urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified"
	samlTransientFormat     = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient"
)

// ---------- IdP Metadata 加载（带内存缓存） ----------

type idpMetadataEntry struct {
	descriptor *saml.EntityDescriptor
	fetchedAt  time.Time
}

var (
	idpMetadataMu    sync.Mutex
	idpMetadataCache = map[string]idpMetadataEntry{}
)

const idpMetadataTTL = 30 * time.Minute

// idpMetadata 解析 ClientID：XML 原文直接解析；URL 则拉取（30 分钟内存缓存，避免每次登录都请求 IdP）
func (p *SAMLProvider) idpMetadata() (*saml.EntityDescriptor, error) {
	raw := strings.TrimSpace(p.cfg.ClientID)
	if raw == "" {
		return nil, fmt.Errorf("IdP Metadata 未配置")
	}
	if strings.HasPrefix(raw, "<?xml") || strings.HasPrefix(raw, "<") {
		descriptor, err := samlsp.ParseMetadata([]byte(raw))
		if err != nil {
			return nil, fmt.Errorf("IdP Metadata XML 解析失败: %w", err)
		}
		return descriptor, nil
	}

	idpMetadataMu.Lock()
	defer idpMetadataMu.Unlock()
	if entry, ok := idpMetadataCache[raw]; ok && time.Since(entry.fetchedAt) < idpMetadataTTL {
		return entry.descriptor, nil
	}

	resp, err := p.httpClient().Get(raw)
	if err != nil {
		return nil, fmt.Errorf("拉取 IdP Metadata 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取 IdP Metadata 失败: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 IdP Metadata 失败: %w", err)
	}
	descriptor, err := samlsp.ParseMetadata(body)
	if err != nil {
		return nil, fmt.Errorf("IdP Metadata 解析失败: %w", err)
	}
	idpMetadataCache[raw] = idpMetadataEntry{descriptor: descriptor, fetchedAt: time.Now()}
	return descriptor, nil
}

// ---------- SP 证书解析 ----------

func (p *SAMLProvider) spKeyPair() (*rsa.PrivateKey, *x509.Certificate, error) {
	block, _ := pem.Decode([]byte(p.cfg.SAMLKeyPEM))
	if block == nil {
		return nil, nil, fmt.Errorf("SAML 证书私钥未配置（系统未生成全局 SAML 证书）")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		// 兼容 PKCS8
		if k8, err8 := x509.ParsePKCS8PrivateKey(block.Bytes); err8 == nil {
			if rk, ok := k8.(*rsa.PrivateKey); ok {
				key = rk
				err = nil
			} else {
				err = fmt.Errorf("SAML 私钥不是 RSA 密钥")
			}
		}
		if err != nil {
			return nil, nil, fmt.Errorf("SAML 证书私钥解析失败: %w", err)
		}
	}
	certBlock, _ := pem.Decode([]byte(p.cfg.SAMLCertPEM))
	if certBlock == nil {
		return nil, nil, fmt.Errorf("SAML 证书未配置")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("SAML 证书解析失败: %w", err)
	}
	return key, cert, nil
}

// ---------- SP 构造 ----------

// serviceProvider 构造 crewjam SP：EntityID/ACS 默认取回调地址（去 query）
func (p *SAMLProvider) serviceProvider() (*saml.ServiceProvider, error) {
	meta, err := p.idpMetadata()
	if err != nil {
		return nil, err
	}
	key, cert, err := p.spKeyPair()
	if err != nil {
		return nil, err
	}
	acs, err := url.Parse(p.cfg.RedirectURL)
	if err != nil {
		return nil, fmt.Errorf("回调地址无效: %w", err)
	}
	if i := strings.IndexByte(p.cfg.RedirectURL, '?'); i > 0 {
		acs, err = url.Parse(p.cfg.RedirectURL[:i])
		if err != nil {
			return nil, fmt.Errorf("回调地址无效: %w", err)
		}
	}
	// SignatureMethod 使用 RSA-SHA256（goxmldsig 的标准 URI）
	// AuthnNameIDFormat：默认 unspecified 并显式发送（crewjam 默认 transient，
	// 而 transient NameID 每次验证都会变化，无法作为账号唯一标识）
	return &saml.ServiceProvider{
		Key:                         key,
		Certificate:                 cert,
		EntityID:                    acs.String(),
		AcsURL:                      *acs,
		IDPMetadata:                 meta,
		SignatureMethod:             "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
		AuthnNameIDFormat:           saml.NameIDFormat(p.nameIDFormat()),
		SendUnspecifiedNameIDFormat: p.nameIDFormat() == defaultSAMLNameIDFormat,
	}, nil
}

func (p *SAMLProvider) nameIDFormat() string {
	if v := strings.TrimSpace(p.cfg.ExtraString("name_id_format")); v != "" {
		return v
	}
	return defaultSAMLNameIDFormat
}

// ---------- AuthnRequest ID 存储（state → InResponseTo） ----------

type samlRequestEntry struct {
	id        string
	createdAt time.Time
}

var (
	samlRequestMu    sync.Mutex
	samlRequestStore = map[string]samlRequestEntry{}
)

const samlRequestTTL = 10 * time.Minute

func samlRequestSave(state, requestID string) {
	samlRequestMu.Lock()
	defer samlRequestMu.Unlock()
	// 顺手清理过期项，防止长期运行内存膨胀
	now := time.Now()
	for k, v := range samlRequestStore {
		if now.Sub(v.createdAt) > samlRequestTTL {
			delete(samlRequestStore, k)
		}
	}
	samlRequestStore[state] = samlRequestEntry{id: requestID, createdAt: now}
}

// samlRequestTake 一次性取回（存在并发同 state 请求时只有第一个能取到，
// 与「一次授权对应一次回调」的语义一致）
func samlRequestTake(state string) string {
	samlRequestMu.Lock()
	defer samlRequestMu.Unlock()
	entry, ok := samlRequestStore[state]
	if !ok || time.Since(entry.createdAt) > samlRequestTTL {
		return ""
	}
	delete(samlRequestStore, state)
	return entry.id
}

// ---------- Provider 接口实现 ----------

// GetAuthURL 生成跳转 IdP 的地址（HTTP-Redirect binding，携带 SAMLRequest + RelayState=state）
func (p *SAMLProvider) GetAuthURL(state string) string {
	sp, err := p.serviceProvider()
	if err != nil {
		return ""
	}
	req, err := sp.MakeAuthenticationRequest(
		sp.GetSSOBindingLocation(saml.HTTPRedirectBinding),
		saml.HTTPRedirectBinding,
		saml.HTTPPostBinding,
	)
	if err != nil {
		return ""
	}
	samlRequestSave(state, req.ID)
	redirectURL, err := req.Redirect(state, sp)
	if err != nil {
		return ""
	}
	return redirectURL.String()
}

// GetUserInfo SAML 渠道不适用标准 code 换取；统一回调走 ConsumeSAMLResponse。
func (p *SAMLProvider) GetUserInfo(code string) (*UserInfo, error) {
	return nil, fmt.Errorf("SAML 渠道必须通过回调流程验证 SAMLResponse")
}

// ConsumeSAMLResponse 实现 SamlResponseProvider：验证并解析 IdP 回传的 SAML 响应。
// 从请求的 SAMLResponse（form/query）+ RelayState（发起时 state，用于取回 AuthnRequest ID
// 做 InResponseTo 校验）完成防重放与防注入校验。
func (p *SAMLProvider) ConsumeSAMLResponse(r *http.Request) (*UserInfo, error) {
	// POST binding 的响应在表单体中：显式解析（幂等），gin handler 直接传 c.Request 时
	// Form 可能尚未填充，缺失此步会永远读不到 SAMLResponse。
	if err := r.ParseForm(); err != nil {
		return nil, fmt.Errorf("解析回调参数失败: %w", err)
	}
	encoded := strings.TrimSpace(r.Form.Get("SAMLResponse"))
	if encoded == "" {
		return nil, fmt.Errorf("回调未携带 SAMLResponse")
	}
	sp, err := p.serviceProvider()
	if err != nil {
		return nil, err
	}

	possibleRequestIDs := []string{}
	if reqID := samlRequestTake(r.Form.Get("RelayState")); reqID != "" {
		possibleRequestIDs = append(possibleRequestIDs, reqID)
	}

	assertion, err := sp.ParseResponse(r, possibleRequestIDs)
	if err != nil {
		var detail string
		if ivErr, ok := err.(*saml.InvalidResponseError); ok {
			detail = ivErr.PrivateErr.Error()
		} else {
			detail = err.Error()
		}
		return nil, fmt.Errorf("SAML 响应验证失败: %s", detail)
	}
	return samlInfoFromAssertion(p.cfg, assertion, strings.TrimSpace(p.cfg.ExtraString("attr_id")))
}

// SamlMetadata 实现 SamlMetadataProvider：导出本 SP 的 metadata XML
// （登记到外部 IdP 时可直接填本地址或粘贴 XML）
func (p *SAMLProvider) SamlMetadata() ([]byte, error) {
	sp, err := p.serviceProvider()
	if err != nil {
		return nil, err
	}
	return xml.MarshalIndent(sp.Metadata(), "", "  ")
}

// ---------- 断言属性映射 ----------

// samlInfoFromAssertion 把断言映射为 UserInfo：
//   - 唯一标识：优先 attr_id 指定属性；否则用 NameID（transient NameID 每次都变，直接拒绝并提示配置）
//   - 昵称 / 邮箱 / 头像：attr_nickname 等显式指定优先，否则按常见属性名回退
func samlInfoFromAssertion(cfg Config, assertion *saml.Assertion, attrID string) (*UserInfo, error) {
	attrs := map[string][]string{}
	for _, stmt := range assertion.AttributeStatements {
		for _, a := range stmt.Attributes {
			for _, v := range a.Values {
				if vv := strings.TrimSpace(v.Value); vv != "" {
					attrs[a.Name] = append(attrs[a.Name], vv)
				}
			}
		}
	}

	openID := ""
	if attrID != "" {
		openID = firstMulti(attrs, attrID)
	}
	if openID == "" && assertion.Subject != nil && assertion.Subject.NameID != nil {
		if strings.Contains(strings.ToLower(assertion.Subject.NameID.Format), "transient") {
			return nil, fmt.Errorf("IdP 返回 transient NameID（每次会变），请在渠道扩展配置的「唯一标识属性」中指定稳定属性（如 uid / sAMAccountName / eduPersonPrincipalName）")
		}
		openID = strings.TrimSpace(assertion.Subject.NameID.Value)
	}
	if openID == "" {
		return nil, fmt.Errorf("SAML 断言中缺少用户唯一标识")
	}

	info := &UserInfo{OpenID: openID, Extra: map[string]interface{}{}}
	nickKeys := []string{"displayName", "givenName", "cn", "name", "nickname"}
	emailKeys := []string{"mail", "email", "urn:oid:0.9.2342.19200300.100.1.3"}
	avatarKeys := []string{"jpegPhoto", "photo", "avatar", "photoURL"}
	if v := strings.TrimSpace(cfg.ExtraString("attr_nickname")); v != "" {
		info.Nickname = firstMulti(attrs, v)
	} else {
		info.Nickname = firstMulti(attrs, nickKeys...)
	}
	if v := strings.TrimSpace(cfg.ExtraString("attr_email")); v != "" {
		info.Email = firstMulti(attrs, v)
	} else {
		info.Email = firstMulti(attrs, emailKeys...)
	}
	if v := strings.TrimSpace(cfg.ExtraString("attr_avatar")); v != "" {
		info.Avatar = firstMulti(attrs, v)
	} else if a := firstMulti(attrs, avatarKeys...); len(a) < 1024 {
		// 头像字段可能是二进制内容（jpegPhoto base64），过大时忽略避免写库膨胀
		info.Avatar = a
	}
	if len(attrs) > 0 {
		info.Extra["attributes"] = attrs
	}
	return info, nil
}

// firstMulti 按顺序取第一个非空属性值
func firstMulti(attrs map[string][]string, keys ...string) string {
	for _, k := range keys {
		if vs, ok := attrs[k]; ok {
			for _, v := range vs {
				if v != "" {
					return v
				}
			}
		}
	}
	return ""
}
