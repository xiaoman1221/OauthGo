package providers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestParseCASResponseSuccess(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8"?>
<cas:serviceResponse xmlns:cas="http://www.yale.edu/tp/cas">
  <cas:authenticationSuccess>
    <cas:user>lihua</cas:user>
    <cas:attributes>
      <cas:displayName>李华</cas:displayName>
      <cas:email>lihua@example.com</cas:email>
    </cas:attributes>
  </cas:authenticationSuccess>
</cas:serviceResponse>`

	info, err := parseCASResponse([]byte(body))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if info.OpenID != "lihua" {
		t.Fatalf("OpenID = %q, 期望 lihua", info.OpenID)
	}
	if info.Nickname != "李华" {
		t.Fatalf("Nickname = %q, 期望 李华", info.Nickname)
	}
	if info.Email != "lihua@example.com" {
		t.Fatalf("Email = %q", info.Email)
	}
}

func TestParseCASResponseSamlStyleAttributes(t *testing.T) {
	// SAML 1.1 属性形态（ADFS / Shibboleth 常见）
	body := `<cas:serviceResponse xmlns:cas='http://www.yale.edu/tp/cas' xmlns:saml1='urn:oasis:names:tc:SAML:1.0:assertion'>
  <cas:authenticationSuccess>
    <cas:user>wang</cas:user>
    <cas:attributes>
      <saml1:Attribute AttributeName="email" AttributeNamespace="urn:oid:0.9.2342.19200300.100.1.3">
        <saml1:AttributeValue>wang@example.com</saml1:AttributeValue>
      </saml1:Attribute>
    </cas:attributes>
  </cas:authenticationSuccess>
</cas:serviceResponse>`

	info, err := parseCASResponse([]byte(body))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if info.OpenID != "wang" || info.Email != "wang@example.com" {
		t.Fatalf("OpenID=%q Email=%q", info.OpenID, info.Email)
	}
}

func TestParseCASResponseFailure(t *testing.T) {
	body := `<cas:serviceResponse xmlns:cas='http://www.yale.edu/tp/cas'>
  <cas:authenticationFailure code="INVALID_TICKET">Ticket ST-123 已被使用</cas:authenticationFailure>
</cas:serviceResponse>`

	_, err := parseCASResponse([]byte(body))
	if err == nil || !strings.Contains(err.Error(), "CAS 校验失败") {
		t.Fatalf("期望校验失败错误，得到: %v", err)
	}
}

func TestParseCASResponseNoUser(t *testing.T) {
	body := `<serviceResponse><authenticationSuccess></authenticationSuccess></serviceResponse>`
	if _, err := parseCASResponse([]byte(body)); err == nil {
		t.Fatal("空用户名应报错")
	}
}

func TestCASProviderE2E(t *testing.T) {
	// mock CAS 服务器：/login 跳转 + /p3/serviceValidate 校验
	seenService := ""
	casMux := http.NewServeMux()
	casMux.HandleFunc("/cas/login", func(w http.ResponseWriter, r *http.Request) {
		service := r.FormValue("service")
		if service == "" {
			t.Errorf("登录请求缺少 service 参数")
		}
		// 模拟 CAS 回跳：service 已含 state，追加 ticket
		sep := "&"
		if !strings.Contains(service, "?") {
			sep = "?"
		}
		http.Redirect(w, r, service+sep+"ticket=ST-TEST-1", http.StatusFound)
	})
	casMux.HandleFunc("/cas/p3/serviceValidate", func(w http.ResponseWriter, r *http.Request) {
		seenService = r.FormValue("service")
		if r.FormValue("ticket") != "ST-TEST-1" {
			w.Write([]byte(`<serviceResponse><authenticationFailure code="INVALID_TICKET">bad</authenticationFailure></serviceResponse>`))
			return
		}
		w.Write([]byte(`<cas:serviceResponse xmlns:cas='http://www.yale.edu/tp/cas'>
			<cas:authenticationSuccess>
				<cas:user>lihua</cas:user>
				<cas:attributes><cas:email>lihua@example.com</cas:email></cas:attributes>
			</cas:authenticationSuccess>
		</cas:serviceResponse>`))
	})
	casServer := httptest.NewServer(casMux)
	defer casServer.Close()

	p := &CASProvider{cfg: Config{
		ClientID:    casServer.URL + "/cas",
		RedirectURL: "https://oauthgo.example.com/api/oauth/cas/callback",
	}}

	// 1. 发起登录：authURL 的 service 必须含 state
	state := "st_abc123"
	authURL := p.GetAuthURL(state)
	if authURL == "" {
		t.Fatal("GetAuthURL 返回空")
	}
	u, _ := url.Parse(authURL)
	if u.Path != "/cas/login" {
		t.Fatalf("登录路径 = %q", u.Path)
	}
	svc := u.Query().Get("service")
	if !strings.Contains(svc, "state=st_abc123") {
		t.Fatalf("service 未编码 state: %q", svc)
	}

	// 2. 模拟跟随跳转：校验 302 Location 即回跳回调 URL（携带 ticket 与 state），
	//    不真正跟随（回调域名不可达）
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Get(authURL)
	if err != nil {
		t.Fatalf("请求 CAS 登录失败: %v", err)
	}
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "ticket=ST-TEST-1") || !strings.Contains(loc, "state=st_abc123") {
		t.Fatalf("回跳地址缺少 ticket/state: %q", loc)
	}

	// 3. 用回调里的 ticket + state 重建 service 校验
	info, err := p.GetUserInfoWithService("ST-TEST-1", p.ServiceForState(state))
	if err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	if info.OpenID != "lihua" {
		t.Fatalf("OpenID = %q", info.OpenID)
	}
	// service 必须与发起时逐字节一致
	if seenService != svc {
		t.Fatalf("校验时 service 与发起时不一致:\n发起: %s\n校验: %s", svc, seenService)
	}
}

func TestCASProviderGetAuthURLMissingServer(t *testing.T) {
	p := &CASProvider{cfg: Config{}}
	if p.GetAuthURL("x") != "" {
		t.Fatal("未配置服务器地址时应返回空")
	}
}
