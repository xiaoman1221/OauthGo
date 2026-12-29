package services

import (
	"strings"
	"testing"

	"OauthGo/models"
)

// TestNormalizeSchemes scheme 白名单规整：分隔符、大小写去重、格式校验
func TestNormalizeSchemes(t *testing.T) {
	got, msg := NormalizeSchemes("MyApp\ncom.example.app, OTHER://\nmyapp")
	if msg != "" {
		t.Fatalf("合法输入不应报错: %s", msg)
	}
	if got != "myapp\ncom.example.app\nother" {
		t.Fatalf("规整结果不符合预期: %q", got)
	}
	if _, msg := NormalizeSchemes("bad scheme!!"); msg == "" {
		t.Fatalf("非法 scheme 应报错")
	}
	if _, msg := NormalizeSchemes("123start"); msg == "" {
		t.Fatalf("数字开头的 scheme 应报错")
	}
	if got, _ := NormalizeSchemes(""); got != "" {
		t.Fatalf("空输入应得到空列表: %q", got)
	}
}

// TestValidSchemeRedirect scheme 回跳校验：平台、scheme 白名单、http(s) 排除
func TestValidSchemeRedirect(t *testing.T) {
	app := &models.App{Platform: PlatformAndroid, Schemes: "myapp\ncom.demo"}

	if !ValidSchemeRedirect(app, "myapp://oauth/callback?code=1") {
		t.Fatalf("已登记 scheme 的回跳应通过")
	}
	if ValidSchemeRedirect(app, "unknown://oauth/callback") {
		t.Fatalf("未登记 scheme 应拒绝")
	}
	if ValidSchemeRedirect(app, "https://example.com/cb") {
		t.Fatalf("http(s) 地址不应走 scheme 校验")
	}
	web := &models.App{Platform: PlatformWeb, Schemes: "myapp"}
	if ValidSchemeRedirect(web, "myapp://oauth/callback") {
		t.Fatalf("Web 平台不应允许 scheme 回跳")
	}
	pc := &models.App{Platform: PlatformPC, Schemes: "demoapp"}
	if !ValidSchemeRedirect(pc, "DEMOAPP://oauth/callback") {
		t.Fatalf("scheme 大小写不敏感，PC 平台应通过")
	}
}

// TestValidAppRedirect 平台感知回跳：web 域名白名单 / 移动端 scheme
func TestValidAppRedirect(t *testing.T) {
	webApp := &models.App{Platform: PlatformWeb, Domains: "target.example.com"}
	if !ValidAppRedirect(webApp, "https://target.example.com/cb") {
		t.Fatalf("Web 域名白名单内应通过")
	}
	if ValidAppRedirect(webApp, "https://evil.example.com/cb") {
		t.Fatalf("白名单外域名应拒绝")
	}
	mobile := &models.App{Platform: PlatformIOS, Schemes: "myapp", Domains: "allowed.example.com"}
	if !ValidAppRedirect(mobile, "myapp://oauth/callback") {
		t.Fatalf("移动端 scheme 回跳应通过")
	}
	if !ValidAppRedirect(mobile, "https://allowed.example.com/cb") {
		t.Fatalf("移动端同时配置的域名白名单仍应生效")
	}
	if ValidAppRedirect(mobile, "https://other.example.com/cb") {
		t.Fatalf("域名白名单外的 http(s) 回跳应拒绝")
	}
}

// TestPlatformValidation 平台取值与彩虹协议平台限制
func TestPlatformValidation(t *testing.T) {
	for _, p := range []string{"web", "ios", "android", "harmonyos", "pc"} {
		if !ValidPlatform(p) {
			t.Fatalf("平台 %s 应合法", p)
		}
	}
	if ValidPlatform("tvos") {
		t.Fatalf("未知平台应不合法")
	}
	if PlatformSupportsRainbow(PlatformAndroid) {
		t.Fatalf("彩虹协议不应支持非 Web 平台")
	}
	if !PlatformSupportsScheme(PlatformHarmonyOS) || !PlatformSupportsScheme(PlatformPC) {
		t.Fatalf("HarmonyOS / PC 应支持 scheme 回跳")
	}
}

// TestNormalizeUserCode 用户输入的短码规整
func TestNormalizeUserCode(t *testing.T) {
	if got := NormalizeUserCode("abcd-1234"); got != "ABCD-1234" {
		t.Fatalf("小写应转大写并保留分隔: %q", got)
	}
	if got := NormalizeUserCode(" ab cd 1234 "); got != "ABCD-1234" {
		t.Fatalf("空白与分隔符应被剥离后重排: %q", got)
	}
	if got := NormalizeUserCode("abc"); got != "ABC" {
		t.Fatalf("长度不足时原样返回大写: %q", got)
	}
	if !strings.Contains(NormalizeUserCode("abcd1234"), "-") {
		t.Fatal("8 位输入应自动补分隔符")
	}
}
