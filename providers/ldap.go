package providers

import (
	"crypto/tls"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	goldap "github.com/go-ldap/ldap/v3"
)

// LDAPProvider LDAP / Active Directory 直连验证渠道。
//
// LDAP 不是重定向协议：用户在账密表单输入企业账号密码后，服务端直接连接
// LDAP 服务器完成验证（搜索用户 DN → 以用户 DN bind 密码 → 读取属性）。
// 因此 GetAuthURL 返回空（不出现在第三方跳转按钮里），实际入口是账密登录
// 路径的 LDAP 回退（见 handlers.tryLDAPLogin）。
//
// 配置（ClientID 存「主机:端口」）：
//   - base_dn        必填，搜索基础 DN
//   - bind_dn        服务账号 DN（可空 = 匿名搜索）
//   - bind_password  服务账号密码
//   - use_ssl        "true" 走 LDAPS（默认端口 636）
//   - use_starttls   "true" 在明文连接上升级 StartTLS（默认端口 389）
//   - user_filter    用户搜索过滤器模板，%s 会替换为转义后的账号，默认 (uid=%s)；AD 常用 (sAMAccountName=%s)
//   - attr_id        作为唯一标识的属性，默认 uid；AD 建议 sAMAccountName
//   - attr_nickname / attr_email / attr_avatar  资料属性映射（默认 displayName / mail / 无）
type LDAPProvider struct {
	cfg Config
}

func (p *LDAPProvider) Name() string { return "ldap" }

// GetAuthURL LDAP 无浏览器跳转，返回空（与微信小程序同型）
func (p *LDAPProvider) GetAuthURL(state string) string { return "" }

// GetUserInfo LDAP 渠道不适用（凭据是用户密码而非授权码）
func (p *LDAPProvider) GetUserInfo(code string) (*UserInfo, error) {
	return nil, errors.New("LDAP 渠道通过账号密码直连验证，不支持授权码换用户信息")
}

// Validate 渠道配置测试：实际连接目录服务器，验证地址可达、
// 服务账号可绑定（或匿名可搜索）、Base DN 有效
func (p *LDAPProvider) Validate() error {
	cfg, err := parseLDAPConfig(p.cfg)
	if err != nil {
		return err
	}
	conn, err := goldap.DialURL(
		ldapDialAddr(cfg),
		goldap.DialWithTLSConfig(&tls.Config{InsecureSkipVerify: false, MinVersion: tls.VersionTLS12}),
	)
	if err != nil {
		return fmt.Errorf("连接失败: %w", err)
	}
	defer conn.Close()
	if cfg.UseStartTLS && !cfg.UseSSL {
		if err := conn.StartTLS(&tls.Config{MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("StartTLS 升级失败: %w", err)
		}
	}
	if cfg.BindDN != "" {
		if err := conn.Bind(cfg.BindDN, cfg.BindPassword); err != nil {
			return fmt.Errorf("服务账号绑定失败: %w", err)
		}
	}
	search := goldap.NewSearchRequest(cfg.BaseDN, goldap.ScopeBaseObject, goldap.NeverDerefAliases,
		1, 0, false, "(objectClass=*)", []string{"dn"}, nil)
	if _, err := conn.Search(search); err != nil {
		return fmt.Errorf("Base DN 不可达: %w", err)
	}
	return nil
}

// ldapConfig 结构化的 LDAP 连接配置
type ldapConfig struct {
	Host         string
	Port         int
	UseSSL       bool
	UseStartTLS  bool
	BaseDN       string
	BindDN       string
	BindPassword string
	UserFilter   string
	AttrID       string
	AttrNickname string
	AttrEmail    string
	AttrAvatar   string
	Timeout      time.Duration
}

// parseLDAPConfig 从渠道配置解析连接参数（host:port 来自 ClientID）
func parseLDAPConfig(cfg Config) (*ldapConfig, error) {
	addr := strings.TrimSpace(cfg.ClientID)
	if addr == "" {
		return nil, errors.New("LDAP 服务器地址未配置")
	}
	host, portStr := addr, ""
	if idx := strings.LastIndex(addr, ":"); idx >= 0 {
		// 允许 IPv6 字面量（[::1]:389）
		if !strings.Contains(addr[idx:], "]") || strings.HasPrefix(addr, "[") {
			host, portStr = strings.TrimSpace(addr[:idx]), strings.TrimSpace(addr[idx+1:])
		}
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}

	// 连接方式：优先 conn_mode（'' / starttls / ldaps，前端下拉统一键），
	// 兼容直接的 use_ssl / use_starttls 布尔键
	useSSL := false
	useStartTLS := false
	switch strings.TrimSpace(cfg.ExtraString("conn_mode")) {
	case "ldaps":
		useSSL = true
	case "starttls":
		useStartTLS = true
	default:
		useSSL = cfg.ExtraBoolValue("use_ssl")
		useStartTLS = cfg.ExtraBoolValue("use_starttls")
	}
	port := 0
	if portStr != "" {
		if v, err := strconv.Atoi(portStr); err == nil && v > 0 && v < 65536 {
			port = v
		}
	}
	if port == 0 {
		if useSSL {
			port = 636
		} else {
			port = 389
		}
	}

	baseDN := strings.TrimSpace(cfg.ExtraString("base_dn"))
	if baseDN == "" {
		return nil, errors.New("LDAP Base DN 未配置")
	}

	filter := strings.TrimSpace(cfg.ExtraString("user_filter"))
	if filter == "" {
		filter = "(uid=%s)"
	}
	if !strings.HasPrefix(filter, "(") || !strings.HasSuffix(filter, ")") {
		return nil, errors.New("LDAP 用户过滤器必须是括号包裹的完整表达式，如 (uid=%s)")
	}

	attrID := strings.TrimSpace(cfg.ExtraString("attr_id"))
	if attrID == "" {
		attrID = "uid"
	}

	return &ldapConfig{
		Host:         host,
		Port:         port,
		UseSSL:       useSSL,
		UseStartTLS:  useStartTLS,
		BaseDN:       baseDN,
		BindDN:       strings.TrimSpace(cfg.ExtraString("bind_dn")),
		BindPassword: cfg.ExtraString("bind_password"),
		UserFilter:   filter,
		AttrID:       attrID,
		AttrNickname: firstNonEmpty(cfg.ExtraString("attr_nickname"), "displayName"),
		AttrEmail:    firstNonEmpty(cfg.ExtraString("attr_email"), "mail"),
		AttrAvatar:   cfg.ExtraString("attr_avatar"),
		Timeout:      15 * time.Second,
	}, nil
}

// ldapDialAddr 规整拨号地址：localhost 在 Windows/部分系统上优先解析为 IPv6
// （::1），而多数 LDAP 服务默认只监听 IPv4，显式替换为 127.0.0.1 避免连接失败。
func ldapDialAddr(cfg *ldapConfig) string {
	host := cfg.Host
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("ldap%s://%s:%d", map[bool]string{true: "s", false: ""}[cfg.UseSSL], host, cfg.Port)
}

// VerifyPassword 实现 PasswordVerifier：直连 LDAP 验证账号密码并返回映射后的用户信息
func (p *LDAPProvider) VerifyPassword(username, password string) (*UserInfo, error) {
	cfg, err := parseLDAPConfig(p.cfg)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(username) == "" || password == "" {
		return nil, errors.New("账号或密码为空")
	}

	conn, err := goldap.DialURL(
		ldapDialAddr(cfg),
		goldap.DialWithTLSConfig(&tls.Config{InsecureSkipVerify: false, MinVersion: tls.VersionTLS12}),
	)
	if err != nil {
		return nil, fmt.Errorf("连接 LDAP 服务器失败: %w", err)
	}
	defer conn.Close()
	conn.SetTimeout(cfg.Timeout)

	if cfg.UseStartTLS && !cfg.UseSSL {
		if err := conn.StartTLS(&tls.Config{MinVersion: tls.VersionTLS12}); err != nil {
			return nil, fmt.Errorf("StartTLS 升级失败: %w", err)
		}
	}

	// 服务账号 bind（未配置则匿名，由目录 ACL 决定是否可搜索）
	if cfg.BindDN != "" {
		if err := conn.Bind(cfg.BindDN, cfg.BindPassword); err != nil {
			return nil, fmt.Errorf("服务账号绑定失败: %w", err)
		}
	}

	// 防注入：账号值必须转义后再填入过滤器模板
	filter := fmt.Sprintf(cfg.UserFilter, goldap.EscapeFilter(username))
	search := goldap.NewSearchRequest(
		cfg.BaseDN,
		goldap.ScopeWholeSubtree,
		goldap.NeverDerefAliases,
		2, 0, false, // SizeLimit=2：命中多条时视为配置歧义
		filter,
		[]string{cfg.AttrID, cfg.AttrNickname, cfg.AttrEmail, cfg.AttrAvatar, "displayName", "cn", "mail", "sAMAccountName", "userPrincipalName"},
		nil,
	)
	result, err := conn.Search(search)
	if err != nil {
		return nil, fmt.Errorf("搜索用户失败: %w", err)
	}
	if len(result.Entries) == 0 {
		return nil, errors.New("LDAP 中未找到该用户")
	}
	if len(result.Entries) > 1 {
		return nil, errors.New("用户过滤器命中多个账号，请检查 LDAP 配置")
	}
	entry := result.Entries[0]

	// 以用户 DN + 用户密码 bind 完成验证
	if err := conn.Bind(entry.DN, password); err != nil {
		return nil, errors.New("LDAP 账号或密码错误")
	}

	// 唯一标识：优先指定属性，回退常见属性
	ident := firstLDAPAttr(entry.Attributes, cfg.AttrID, "uid", "sAMAccountName", "userPrincipalName")
	if ident == "" {
		return nil, errors.New("LDAP 用户缺少唯一标识属性")
	}
	info := &UserInfo{
		OpenID: ident,
		Extra:  map[string]interface{}{"dn": entry.DN},
	}
	info.Nickname = firstLDAPAttr(entry.Attributes, cfg.AttrNickname, "displayName", "cn")
	info.Email = firstLDAPAttr(entry.Attributes, cfg.AttrEmail, "mail")
	if cfg.AttrAvatar != "" {
		info.Avatar = firstLDAPAttr(entry.Attributes, cfg.AttrAvatar)
	}
	return info, nil
}

// firstLDAPAttr 在 LDAP 属性结果中按顺序取第一个非空值
func firstLDAPAttr(attrs []*goldap.EntryAttribute, names ...string) string {
	for _, want := range names {
		want = strings.TrimSpace(want)
		if want == "" {
			continue
		}
		for _, a := range attrs {
			if strings.EqualFold(a.Name, want) && len(a.Values) > 0 && strings.TrimSpace(a.Values[0]) != "" {
				return strings.TrimSpace(a.Values[0])
			}
		}
	}
	return ""
}
