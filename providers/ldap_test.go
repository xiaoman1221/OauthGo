package providers

import (
	"strings"
	"testing"

	goldap "github.com/go-ldap/ldap/v3"
)

func TestParseLDAPConfigDefaults(t *testing.T) {
	cfg, err := parseLDAPConfig(Config{
		ClientID: "ldap.example.com:389",
		Extra: map[string]interface{}{
			"base_dn": "dc=example,dc=com",
		},
	})
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if cfg.Host != "ldap.example.com" || cfg.Port != 389 {
		t.Fatalf("host=%q port=%d", cfg.Host, cfg.Port)
	}
	if cfg.UseSSL || cfg.UseStartTLS {
		t.Fatal("默认应为明文 389")
	}
	if cfg.UserFilter != "(uid=%s)" {
		t.Fatalf("默认过滤器 = %q", cfg.UserFilter)
	}
	if cfg.AttrID != "uid" {
		t.Fatalf("默认 id 属性 = %q", cfg.AttrID)
	}
	if cfg.AttrNickname != "displayName" || cfg.AttrEmail != "mail" {
		t.Fatalf("默认资料属性映射错误")
	}
}

func TestParseLDAPConfigLDAPS(t *testing.T) {
	// 未指定端口时 LDAPS 默认 636
	cfg, err := parseLDAPConfig(Config{
		ClientID: "ad.corp.example.com",
		Extra: map[string]interface{}{
			"base_dn": "DC=corp,DC=example,DC=com",
			"use_ssl": "true",
			// AD 典型配置：过滤器与服务账号
			"user_filter":     "(sAMAccountName=%s)",
			"bind_dn":         "CN=svc-oauthgo,OU=Service,DC=corp,DC=example,DC=com",
			"bind_password":   "svc-pass",
			"attr_id":         "sAMAccountName",
		},
	})
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !cfg.UseSSL || cfg.Port != 636 {
		t.Fatalf("LDAPS 端口推断错误: port=%d ssl=%v", cfg.Port, cfg.UseSSL)
	}
	if cfg.AttrID != "sAMAccountName" || cfg.BindDN == "" {
		t.Fatal("AD 配置解析错误")
	}
}

func TestParseLDAPConfigIPv6(t *testing.T) {
	cfg, err := parseLDAPConfig(Config{
		ClientID: "[::1]:389",
		Extra:    map[string]interface{}{"base_dn": "dc=x"},
	})
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if cfg.Host != "::1" || cfg.Port != 389 {
		t.Fatalf("host=%q port=%d", cfg.Host, cfg.Port)
	}
}

func TestParseLDAPConfigErrors(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"缺少地址", Config{Extra: map[string]interface{}{"base_dn": "dc=x"}}},
		{"缺少BaseDN", Config{ClientID: "ldap.example.com"}},
		{"过滤器缺括号", Config{ClientID: "h:389", Extra: map[string]interface{}{"base_dn": "dc=x", "user_filter": "uid=%s"}}},
	}
	for _, tc := range cases {
		if _, err := parseLDAPConfig(tc.cfg); err == nil {
			t.Fatalf("%s: 期望报错", tc.name)
		}
	}
	// 端口非法时宽松回退默认端口，不报错
	if cfg, err := parseLDAPConfig(Config{ClientID: "h:notaport", Extra: map[string]interface{}{"base_dn": "dc=x"}}); err != nil || cfg.Port != 389 {
		t.Fatalf("非法端口应回退 389, 得到 port=%d err=%v", cfg.Port, err)
	}
}

func TestLDAPFilterEscaping(t *testing.T) {
	// LDAP 注入防护：特殊字符必须转义后再进入过滤器模板
	template := "(uid=%s)"
	malicious := "*)(objectClass=*"
	escaped := goldap.EscapeFilter(malicious)
	filter := strings.Replace(template, "%s", escaped, 1)
	if strings.Contains(filter, ")(objectClass") {
		t.Fatalf("过滤器未转义，存在注入风险: %s", filter)
	}
	if !strings.Contains(filter, `\2a\29\28objectClass=\2a`) && !strings.Contains(filter, `\2a`) {
		t.Fatalf("期望 go-ldap 转义结果，得到: %s", filter)
	}
}

func TestFirstLDAPAttr(t *testing.T) {
	attrs := []*goldap.EntryAttribute{
		{Name: "cn", Values: []string{"李华"}},
		{Name: "MAIL", Values: []string{"lihua@example.com"}},
	}
	if v := firstLDAPAttr(attrs, "mail", "cn"); v != "lihua@example.com" {
		t.Fatalf("大小写不敏感匹配失败: %q", v)
	}
	if v := firstLDAPAttr(attrs, "sAMAccountName", "cn"); v != "李华" {
		t.Fatalf("回退顺序失败: %q", v)
	}
	if v := firstLDAPAttr(attrs, "nonexistent"); v != "" {
		t.Fatalf("缺失属性应返回空: %q", v)
	}
}

func TestLDAPProviderRejectsAuthCode(t *testing.T) {
	p := &LDAPProvider{cfg: Config{}}
	if _, err := p.GetUserInfo("any"); err == nil {
		t.Fatal("LDAP 渠道不应支持授权码换用户信息")
	}
	if p.GetAuthURL("x") != "" {
		t.Fatal("LDAP 渠道无跳转地址")
	}
}
