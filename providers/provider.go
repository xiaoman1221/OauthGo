package providers

import (
	"fmt"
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
