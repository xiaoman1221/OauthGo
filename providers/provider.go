package providers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Config 第三方登录渠道配置
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Extra        map[string]interface{}
	UseProxy     bool
	Proxy        ProxyConfig
	// SAML 渠道专用：全局 SAML 证书（PEM），由 handlers 在构造时注入
	// （私钥用于 AuthnRequest 签名与 IdP 建号识别，证书随 SP metadata 发布）
	SAMLKeyPEM  string
	SAMLCertPEM string
}

// ExtraString 读取扩展配置中的字符串值
func (c Config) ExtraString(key string) string {
	if c.Extra == nil {
		return ""
	}
	if v, ok := c.Extra[key].(string); ok {
		return v
	}
	return ""
}

// ExtraBoolValue 读取扩展配置中的布尔值（兼容字符串 "true"/"1" 与原生布尔）
func (c Config) ExtraBoolValue(key string) bool {
	if c.Extra == nil {
		return false
	}
	switch v := c.Extra[key].(type) {
	case bool:
		return v
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		return err == nil && b
	}
	return false
}

// PasswordVerifier 直连验证型渠道（LDAP）的扩展接口：
// 用户在账密表单输入凭据后由服务端直接连接上游验证，无浏览器跳转。
// 渠道实现方按需断言此接口，登录路径通过类型断言调用，不影响现有渠道。
type PasswordVerifier interface {
	// VerifyPassword 验证账号密码；成功返回映射后的用户信息（OpenID 必须为上游唯一标识）
	VerifyPassword(username, password string) (*UserInfo, error)
}

// ServiceTicketProvider 需要携带完整 service URL 校验凭据的渠道（CAS）扩展接口：
// ticket 校验时 service 必须与发起登录时逐字节一致，因此回调端需能重建该 URL。
type ServiceTicketProvider interface {
	// ServiceForState 返回发起登录时使用的 service URL（含 state 编码）
	ServiceForState(state string) string
	// GetUserInfoWithService 用凭据（ticket）+ 发起时的 service URL 获取用户信息
	GetUserInfoWithService(credential, service string) (*UserInfo, error)
}

// SamlResponseProvider SAML 渠道（SP 角色）扩展接口：
// IdP 以 HTTP-POST 表单回传签名的 SAMLResponse，无法用标准 code 换取用户信息。
// 回调端从请求中取 SAMLResponse 与 RelayState（发起时 state）完成验证与解析。
type SamlResponseProvider interface {
	// ConsumeSAMLResponse 验证并解析 SAML 响应（签名 / audience / 时间窗 / InResponseTo）
	ConsumeSAMLResponse(r *http.Request) (*UserInfo, error)
}

// SamlMetadataProvider SAML 渠道扩展接口：导出本 SP 的 metadata XML（登记到外部 IdP 用）
type SamlMetadataProvider interface {
	SamlMetadata() ([]byte, error)
}

// UserInfo 第三方渠道返回的用户信息
type UserInfo struct {
	OpenID      string
	UnionID     string
	Nickname    string
	Avatar      string
	Email       string
	AccessToken string
	Extra       map[string]interface{}
}

// Provider 第三方登录渠道适配器
type Provider interface {
	// Name 渠道唯一标识
	Name() string
	// GetAuthURL 生成跳转授权地址；无浏览器跳转的渠道（如微信小程序）返回空字符串
	GetAuthURL(state string) string
	// GetUserInfo 使用 code / js_code 换取用户信息
	GetUserInfo(code string) (*UserInfo, error)
}

// Meta 渠道元数据
type Meta struct {
	Name        string
	DisplayName string
	Category    string // social / enterprise
	IDLabel     string // 界面与错误提示中主凭据的名称（AppID / Client ID / CorpID ...）
	// NoRedirect 直连验证 / 接口直登渠道（LDAP、微信小程序）：
	// 无浏览器跳转授权地址，不出现在登录页第三方按钮里
	NoRedirect bool
}

// channel 渠道注册项：元数据 + 构造函数。
//
// 重构前渠道信息分散在 All() 的列表、New() 的 switch 和 handlers 的
// providerIDLabel() 各写一份，新增渠道要同步改三处且容易漏。现在只有这一张表，
// All / FindMeta / New / 界面文案全部由它派生。
type channel struct {
	Meta
	new func(Config) Provider
}

// channels 所有支持的渠道（顺序即预置排序）
var channels = []channel{
	{meta("wechat", "微信", "social", "AppID"), func(cfg Config) Provider {
		return &WeChatProvider{cfg: cfg}
	}},
	{meta("wechat_miniprogram", "微信小程序", "social", "AppID"), func(cfg Config) Provider {
		return &WeChatMiniProgramProvider{cfg: cfg}
	}},
	{meta("qq", "QQ", "social", "APP ID"), func(cfg Config) Provider {
		return &QQProvider{cfg: cfg}
	}},
	{meta("weibo", "微博", "social", "App Key"), func(cfg Config) Provider {
		return &WeiboProvider{cfg: cfg}
	}},
	{meta("gitee", "Gitee", "social", "ClientID"), func(cfg Config) Provider {
		return &GiteeProvider{cfg: cfg}
	}},
	{meta("douyin", "抖音", "social", "Client Key"), func(cfg Config) Provider {
		return &DouyinProvider{cfg: cfg}
	}},
	{meta("baidu", "百度", "social", "API Key"), func(cfg Config) Provider {
		return &BaiduProvider{cfg: cfg}
	}},
	{meta("alipay", "支付宝", "social", "ClientID"), func(cfg Config) Provider {
		return &AlipayProvider{cfg: cfg}
	}},
	{meta("dingtalk", "钉钉", "enterprise", "ClientID"), func(cfg Config) Provider {
		return &DingTalkProvider{cfg: cfg}
	}},
	{meta("wecom", "企业微信", "enterprise", "CorpID"), func(cfg Config) Provider {
		return &WeComProvider{cfg: cfg}
	}},
	{meta("lark", "飞书", "enterprise", "App ID"), func(cfg Config) Provider {
		return &LarkProvider{cfg: cfg}
	}},
	{meta("infoflow", "如流", "enterprise", "AppID"), func(cfg Config) Provider {
		return &InfoflowProvider{cfg: cfg}
	}},
	{meta("google", "Google", "social", "Client ID"), func(cfg Config) Provider {
		return &GoogleProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("github", "GitHub", "social", "Client ID"), func(cfg Config) Provider {
		return &GitHubProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("microsoft", "Microsoft", "social", "Application (client) ID"), func(cfg Config) Provider {
		return &MicrosoftProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("apple", "Apple", "social", "Services ID"), func(cfg Config) Provider {
		return &AppleProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("discord", "Discord", "social", "Client ID"), func(cfg Config) Provider {
		return &DiscordProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("facebook", "Facebook", "social", "App ID"), func(cfg Config) Provider {
		return &FacebookProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("linkedin", "LinkedIn", "social", "Client ID"), func(cfg Config) Provider {
		return &LinkedInProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("oauth2", "通用 OAuth2/OIDC", "social", "Client ID"), func(cfg Config) Provider {
		return &OAuth2Provider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{meta("cas", "CAS 统一认证", "enterprise", "CAS 服务器地址"), func(cfg Config) Provider {
		return &CASProvider{cfg: cfg}
	}},
	{meta("saml", "SAML 统一认证", "enterprise", "IdP Metadata"), func(cfg Config) Provider {
		return &SAMLProvider{cfg: cfg, client: clientFor(cfg.UseProxy, cfg.Proxy)}
	}},
	{func(m Meta) Meta { m.NoRedirect = true; return m }(meta("ldap", "LDAP / Active Directory", "enterprise", "LDAP 服务器地址")), func(cfg Config) Provider {
		return &LDAPProvider{cfg: cfg}
	}},
}

// firstNonEmpty 返回第一个非空字符串（用于兼容不同版本的接口字段命名）
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func meta(name, displayName, category, idLabel string) Meta {
	return Meta{Name: name, DisplayName: displayName, Category: category, IDLabel: idLabel}
}

// All 返回所有支持的渠道元数据
func All() []Meta {
	list := make([]Meta, 0, len(channels))
	for _, c := range channels {
		list = append(list, c.Meta)
	}
	return list
}

// FindMeta 查找渠道元数据
func FindMeta(name string) (*Meta, bool) {
	for i := range channels {
		if channels[i].Name == name {
			return &channels[i].Meta, true
		}
	}
	return nil, false
}

// New 根据渠道名创建适配器实例
func New(name string, cfg Config) (Provider, error) {
	for i := range channels {
		if channels[i].Name == name {
			return channels[i].new(cfg), nil
		}
	}
	return nil, fmt.Errorf("不支持的登录渠道: %s", name)
}
