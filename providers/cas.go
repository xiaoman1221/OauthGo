package providers

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// CASProvider CAS（Central Authentication Service）统一认证渠道。
//
// 协议流程（CAS 2.0/3.0，HTTP 前端）：
//  1. 跳转 IdP：{server}/login?service={回调URL}
//  2. IdP 验证后回跳回调 URL 并拼接 ticket
//  3. SP 服务端调 {server}/serviceValidate（v2）或 /p3/serviceValidate（v3，含 attributes）
//     校验 ticket，service 必须与发起时逐字节一致
//
// 配置：ClientID 存 CAS 服务器基础地址（如 https://cas.example.com/cas）；
// Extra.cas_version 选协议版本（"2" / "3"，默认 "3" 以便获取用户属性）。
type CASProvider struct {
	cfg    Config
	client *http.Client
}

func (p *CASProvider) Name() string { return "cas" }

func (p *CASProvider) httpClient() *http.Client {
	if p.client != nil {
		return p.client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// casServer 规整服务器地址（去尾部斜杠）
func (p *CASProvider) casServer() string {
	return strings.TrimRight(strings.TrimSpace(p.cfg.ClientID), "/")
}

// casVersion 协议版本："2" / "3"（默认 3）
func (p *CASProvider) casVersion() string {
	v := strings.TrimSpace(p.cfg.ExtraString("cas_version"))
	if v == "2" {
		return "2"
	}
	return "3"
}

// serviceForState 发起登录时的 service URL：回调地址 + state 编码进 query，
// CAS 服务器回跳时会把 service 原样带回（含 state）并追加 ticket。
func (p *CASProvider) serviceForState(state string) string {
	sep := "?"
	if strings.Contains(p.cfg.RedirectURL, "?") {
		sep = "&"
	}
	return p.cfg.RedirectURL + sep + "state=" + url.QueryEscape(state)
}

// GetAuthURL 生成 CAS 登录跳转地址
func (p *CASProvider) GetAuthURL(state string) string {
	server := p.casServer()
	if server == "" {
		return ""
	}
	service := p.serviceForState(state)
	return server + "/login?service=" + url.QueryEscape(service)
}

// ServiceForState 实现 ServiceTicketProvider：返回发起时的 service URL
func (p *CASProvider) ServiceForState(state string) string {
	return p.serviceForState(state)
}

// GetUserInfo CAS 渠道不适用（必须携带发起时的 service URL 校验 ticket）。
// 统一回调会走 GetUserInfoWithService。
func (p *CASProvider) GetUserInfo(code string) (*UserInfo, error) {
	return nil, fmt.Errorf("CAS 渠道必须通过回调流程校验 ticket")
}

// GetUserInfoWithService 实现 ServiceTicketProvider：用 ticket + 发起时 service URL 获取用户信息
func (p *CASProvider) GetUserInfoWithService(credential, service string) (*UserInfo, error) {
	server := p.casServer()
	if server == "" {
		return nil, fmt.Errorf("CAS 服务器地址未配置")
	}
	ticket := strings.TrimSpace(credential)
	if ticket == "" || service == "" {
		return nil, fmt.Errorf("ticket 或 service 为空")
	}

	// CAS 3.0 用 p3/serviceValidate 携带属性；2.0 回退 serviceValidate
	path := "/p3/serviceValidate"
	if p.casVersion() == "2" {
		path = "/serviceValidate"
	}
	valURL := server + path + "?ticket=" + url.QueryEscape(ticket) + "&service=" + url.QueryEscape(service)

	req, err := http.NewRequest("GET", valURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 CAS 校验端点失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 CAS 响应失败: %w", err)
	}
	return parseCASResponse(body)
}

// casServiceResponse CAS serviceValidate 的 XML 响应骨架。
// 属性部分形态不一（CAS 3.0 原生子标签 / SAML 1.1 风格），统一走标签提取。
type casServiceResponse struct {
	XMLName xml.Name `xml:"serviceResponse"`
	Failure struct {
		Code    string `xml:"code,attr"`
		Message string `xml:",chardata"`
	} `xml:"authenticationFailure"`
	Success struct {
		User string `xml:"user"`
	} `xml:"authenticationSuccess"`
}

// parseCASResponse 解析 serviceValidate 的 XML 响应。
// 支持两种属性形态：
//   - CAS 3.0 原生：<cas:attributes><cas:email>x</cas:email>...</cas:attributes>
//   - SAML 1.1 风格：<Attribute AttributeName="email"><AttributeValue>x</AttributeValue></Attribute>
func parseCASResponse(body []byte) (*UserInfo, error) {
	trimmed := strings.TrimSpace(string(body))
	// CAS XML 根节点带命名空间前缀（如 <cas:serviceResponse>），各家实现前缀不一，
	// 统一剥离标签名前缀后按裸名解析。
	cleaned := stripXMLPrefix(trimmed)

	var parsed casServiceResponse
	if err := xml.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, fmt.Errorf("CAS 响应解析失败: %w", err)
	}
	if parsed.Failure.Code != "" || strings.TrimSpace(parsed.Failure.Message) != "" {
		msg := strings.TrimSpace(parsed.Failure.Message)
		if msg == "" {
			msg = parsed.Failure.Code
		}
		return nil, fmt.Errorf("CAS 校验失败: %s", msg)
	}
	user := strings.TrimSpace(parsed.Success.User)
	if user == "" {
		// 兜底：个别实现省略 authenticationSuccess 骨架时直接找 <user>
		user = extractXMLTagValue(cleaned, "user")
	}
	if user == "" {
		return nil, fmt.Errorf("CAS 校验成功但未返回用户名")
	}

	info := &UserInfo{OpenID: user, Extra: map[string]interface{}{}}
	attrs := map[string]string{}

	// SAML 1.1 风格属性：<Attribute AttributeName="x"><AttributeValue>v</AttributeValue></Attribute>
	for _, m := range samlAttrRe.FindAllStringSubmatch(cleaned, -1) {
		name, inner := strings.TrimSpace(m[1]), m[2]
		if v := extractXMLTagValue(inner, "AttributeValue"); v != "" {
			attrs[strings.TrimSpace(name)] = v
		}
	}
	// CAS 3.0 原生属性标签：<cas:email>、<cas:displayName> 等（已剥前缀）
	for _, m := range []struct{ key, tag string }{
		{"email", "email"}, {"email", "mail"}, {"email", "urn:oid:0.9.2342.19200300.100.1.3"},
		{"nickname", "displayName"}, {"nickname", "cn"}, {"nickname", "name"}, {"nickname", "nickname"},
		{"avatar", "avatar"}, {"avatar", "photo"},
	} {
		if v := extractXMLTagValue(cleaned, m.tag); v != "" && attrs[m.key] == "" {
			attrs[m.key] = v
		}
	}
	info.Nickname = firstOf(attrs, "nickname")
	info.Email = firstOf(attrs, "email")
	info.Avatar = firstOf(attrs, "avatar")
	if len(attrs) > 0 {
		raw, _ := json.Marshal(attrs)
		info.Extra["attributes"] = json.RawMessage(raw)
	}
	return info, nil
}

// xmlTagPrefixRe 匹配紧跟标签起始（< 或 </）的命名空间前缀（如 cas: / saml1:），
// 不触碰属性名与文本内容
var xmlTagPrefixRe = regexp.MustCompile(`(?s)<(/?)([A-Za-z][\w.-]*):`)

// samlAttrRe 提取 SAML 1.1 风格属性：AttributeName="x" 与其 Value 子元素
var samlAttrRe = regexp.MustCompile(`(?s)<Attribute AttributeName="([^"]+)"[^>]*>(.*?)</Attribute>`)

// stripXMLPrefix 剥离 XML 标签的命名空间前缀：<cas:serviceResponse> → <serviceResponse>。
// 属性值（如 xmlns:cas='http://...'）与文本内容中的冒号不受影响。
func stripXMLPrefix(s string) string {
	return xmlTagPrefixRe.ReplaceAllString(s, "<$1")
}

// extractXMLTagValue 提取第一个匹配标签的文本值（要求传入已去前缀的 XML）
func extractXMLTagValue(xmlStr, tag string) string {
	open := "<" + tag + ">"
	close := "</" + tag + ">"
	start := strings.Index(xmlStr, open)
	if start < 0 {
		return ""
	}
	start += len(open)
	end := strings.Index(xmlStr[start:], close)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(xmlStr[start : start+end])
}

// firstOf 按顺序取第一个非空值
func firstOf(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}
