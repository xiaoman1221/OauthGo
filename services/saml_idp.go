package services

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"OauthGo/config"
	"OauthGo/database"
	"OauthGo/models"

	"github.com/crewjam/saml"
)

// SAML 全局证书：IdP 对外签发断言与 SAML 渠道（SP 角色）签发 AuthnRequest 共用一对
// RSA 2048 自签证书。持久化在系统设置（saml_cert / saml_key），首次使用自动生成。

// SAMLKeyPEM 读取全局 SAML 私钥（PEM）
func SAMLKeyPEM() string { return GetSetting("saml_key", "") }

// SAMLCertPEM 读取全局 SAML 证书（PEM）
func SAMLCertPEM() string { return GetSetting("saml_cert", "") }

// EnsureSAMLCert 确保全局 SAML 证书存在；不存在时自动生成并持久化。
// 返回 (certPEM, keyPEM, newlyGenerated, error)
func EnsureSAMLCert() (string, string, bool, error) {
	certPEM, keyPEM := SAMLCertPEM(), SAMLKeyPEM()
	if certPEM != "" && keyPEM != "" {
		return certPEM, keyPEM, false, nil
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", false, fmt.Errorf("生成 RSA 密钥失败: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", "", false, fmt.Errorf("生成序列号失败: %w", err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "OauthGo SAML", Organization: []string{"OauthGo"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return "", "", false, fmt.Errorf("生成自签证书失败: %w", err)
	}

	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	if err := SetSetting("saml_cert", certPEM); err != nil {
		return "", "", false, fmt.Errorf("保存 SAML 证书失败: %w", err)
	}
	if err := SetSetting("saml_key", keyPEM); err != nil {
		return "", "", false, fmt.Errorf("保存 SAML 私钥失败: %w", err)
	}
	return certPEM, keyPEM, true, nil
}

// RegenerateSAMLCert 重新生成全局 SAML 证书（轮换）。
// 断言即签即验、无长期令牌，旧证书在所有已签发 Response 消费完后自然失效，轮换安全。
func RegenerateSAMLCert() error {
	if err := SetSetting("saml_cert", ""); err != nil {
		return err
	}
	if err := SetSetting("saml_key", ""); err != nil {
		return err
	}
	_, _, _, err := EnsureSAMLCert()
	return err
}

// parseSAMLKeyPair 解析 PEM 证书与私钥（确保证书存在，缺失时自动生成）
func ParseSAMLKeyPair() (*rsa.PrivateKey, *x509.Certificate, error) {
	certPEM, keyPEM, _, err := EnsureSAMLCert()
	if err != nil {
		return nil, nil, err
	}
	keyBlock, _ := pem.Decode([]byte(keyPEM))
	if keyBlock == nil {
		return nil, nil, errors.New("SAML 私钥格式错误")
	}
	key, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("SAML 私钥解析失败: %w", err)
	}
	certBlock, _ := pem.Decode([]byte(certPEM))
	if certBlock == nil {
		return nil, nil, errors.New("SAML 证书格式错误")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("SAML 证书解析失败: %w", err)
	}
	return key, cert, nil
}

// ---------- SP 注册解析（ServiceProviderProvider 实现） ----------

// samlSPProvider crewjam IdentityProvider 按请求的 Issuer（entityID）查注册的 SP
type samlSPProvider struct{}

// GetServiceProvider 实现 saml.ServiceProviderProvider：SP 不存在/禁用时必须返回 os.ErrNotExist
func (p *samlSPProvider) GetServiceProvider(r *http.Request, serviceProviderID string) (*saml.EntityDescriptor, error) {
	var sp models.SAMLSP
	if err := database.DB.Where("entity_id = ?", serviceProviderID).First(&sp).Error; err != nil {
		return nil, os.ErrNotExist
	}
	if !sp.Enabled {
		return nil, os.ErrNotExist
	}

	acsURL, err := url.Parse(sp.ACSURL)
	if err != nil || acsURL.String() == "" {
		return nil, fmt.Errorf("SP %s 的 ACS 地址无效", sp.EntityID)
	}
	isDefault := true
	// SSODescriptor 一并构造：KeyDescriptor（SP 签名证书，验证签名过的
	// AuthnRequest/LogoutRequest）与 SingleLogoutServices（SLO 端点）都在其中。
	// 注意不能先设字段再覆盖 SSODescriptor——嵌入结构整体赋值会清掉已设字段。
	sso := saml.SSODescriptor{}
	// SP 配置了签名证书时加入 KeyDescriptor，IdP 据此验证签名过的 AuthnRequest
	if cert := parseSAMLSPPublicCert(sp.SpCert); cert != nil {
		sso.KeyDescriptors = []saml.KeyDescriptor{
			{
				Use: "signing",
				KeyInfo: saml.KeyInfo{
					X509Data: saml.X509Data{
						X509Certificates: []saml.X509Certificate{
							{Data: base64.StdEncoding.EncodeToString(cert.Raw)},
						},
					},
				},
			},
		}
	}
	// SP 配置了 SLO 地址时声明其 SingleLogoutService（HTTP-POST + HTTP-Redirect），
	// SP 即可向 /saml/slo 发 LogoutRequest，IdP 也会向该地址传播登出
	if slo := strings.TrimSpace(sp.SLOURL); slo != "" {
		if sloURL, err := url.Parse(slo); err == nil && sloURL.String() != "" {
			sso.SingleLogoutServices = []saml.Endpoint{
				{
					Binding:  saml.HTTPPostBinding,
					Location: sloURL.String(),
				},
				{
					Binding:  saml.HTTPRedirectBinding,
					Location: sloURL.String(),
				},
			}
		}
	}
	descriptor := saml.SPSSODescriptor{
		SSODescriptor: sso,
		AssertionConsumerServices: []saml.IndexedEndpoint{
			{
				Binding:   saml.HTTPPostBinding,
				Location:  acsURL.String(),
				IsDefault: &isDefault,
				Index:     1,
			},
		},
	}
	if cert := parseSAMLSPPublicCert(sp.SpCert); cert != nil {
		descriptor.AuthnRequestsSigned = &isDefault
	}
	return &saml.EntityDescriptor{
		EntityID:         sp.EntityID,
		SPSSODescriptors: []saml.SPSSODescriptor{descriptor},
	}, nil
}

// parseSAMLSPPublicCert 解析 SP 配置的签名证书 PEM（无效返回 nil，不影响 descriptor 构造）
func parseSAMLSPPublicCert(certPEM string) *x509.Certificate {
	certPEM = strings.TrimSpace(certPEM)
	if certPEM == "" {
		return nil
	}
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return cert
}

// BuildSAMLIdP 构造 crewjam IdentityProvider（metadata/sso 地址由部署 HOST 决定）。
// SessionProvider 由 handlers 注入（OauthGo 会话 / 登录页渲染在 handlers 层完成）。
// LogoutURL 开启 IdP 端 SLO：SP 发来的 LogoutRequest 在 /saml/slo 处理；
// LogoutStateKey 用于登出传播过程的防篡改状态 Cookie。
func BuildSAMLIdP(baseHost string, sessionProvider saml.SessionProvider) (*saml.IdentityProvider, error) {
	key, cert, err := ParseSAMLKeyPair()
	if err != nil {
		return nil, err
	}
	metadataURL, err := url.Parse(baseHost + "/saml/metadata")
	if err != nil {
		return nil, fmt.Errorf("HOST 配置无效: %w", err)
	}
	ssoURL, err := url.Parse(baseHost + "/saml/sso")
	if err != nil {
		return nil, fmt.Errorf("HOST 配置无效: %w", err)
	}
	sloURL, err := url.Parse(baseHost + "/saml/slo")
	if err != nil {
		return nil, fmt.Errorf("HOST 配置无效: %w", err)
	}
	return &saml.IdentityProvider{
		Key:                     key,
		Certificate:             cert,
		MetadataURL:             *metadataURL,
		SSOURL:                  *ssoURL,
		LogoutURL:               *sloURL,
		LogoutStateKey:          samlLogoutStateKey(),
		ServiceProviderProvider: &samlSPProvider{},
		SessionProvider:         sessionProvider,
		SignatureMethod:         "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
	}, nil
}

// samlLogoutStateKey 由控制台 JWT 密钥派生 crewjam 登出状态 Cookie 密钥（32 字节）
func samlLogoutStateKey() []byte {
	sum := sha256.Sum256([]byte("oauthgo-saml-slo:" + config.AppConfig.JWTKey))
	return sum[:]
}
