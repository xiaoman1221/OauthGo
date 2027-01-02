package handlers

import (
	"fmt"
	"html"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// CAS 服务端（对外提供 CAS 协议 SSO）：
//
//	GET  /cas/login               已登录签发 ST 302 回 service；未登录渲染登录页
//	POST /cas/login               登录页账密提交（本地账密 + LDAP 回退）
//	GET  /cas/logout              单点登出：销毁平台会话 + 向该会话已发放过 ST 的
//	                              service 逐个 back-channel POST 登出通知（Single Sign-Out）
//	GET/POST /cas/validate        CAS 1.0 票据校验（纯文本 yes/no）
//	GET/POST /cas/serviceValidate CAS 2.0 票据校验（XML）
//	GET/POST /cas/p3/serviceValidate CAS 3.0 票据校验（XML + 属性）
//
// service 白名单在应用管理配置（App.CASServices），CAS 规范要求逐字节精确匹配。

const casXMLNamespace = "http://www.yale.edu/tp/cas"

// casCleanupGate 过期票据清理的限频闸门（Unix 秒）：每个未登录的 /cas/login
// 都会带起一次清理，用原子时间戳把频率限制到每分钟最多一次，避免高并发下
// 大量 goroutine 同时 DELETE。
var casCleanupGate atomic.Int64

// CASLogin GET：登录入口
func CASLogin(c *gin.Context) {
	service := c.Query("service")
	// CAS 规范：无 service 的登录请求仅在已登录时提示；未登录无 service 视为无效请求
	if service == "" {
		if sessionFromCookie(c) != nil {
			renderCASMessage(c, "您已登录本平台", "")
			return
		}
		renderCASMessage(c, "缺少 service 参数", "请从接入的应用发起登录")
		return
	}
	if !services.CASValidateService(service) {
		renderCASMessage(c, "该应用未接入 CAS 服务", "请确认 service 地址与应用管理中登记的白名单一致")
		return
	}
	if session := sessionFromCookie(c); session != nil {
		casIssueTicketAndRedirect(c, session, service)
		return
	}
	// 清理过期票据（限频：每分钟最多一次，避免每个请求都起 goroutine）
	if now := time.Now().Unix(); casCleanupGate.Load()+60 < now {
		casCleanupGate.Store(now)
		go services.CASCleanupTickets()
	}
	renderCASLogin(c, service, "")
}

// CASLoginPost POST：登录页账密提交
func CASLoginPost(c *gin.Context) {
	service := strings.TrimSpace(c.Request.FormValue("service"))
	username := strings.TrimSpace(c.Request.FormValue("username"))
	password := c.Request.FormValue("password")
	back := func(msg string) {
		if msg != "" {
			renderCASLogin(c, service, msg)
			return
		}
		if session := sessionFromCookie(c); session != nil && service != "" && services.CASValidateService(service) {
			casIssueTicketAndRedirect(c, session, service)
			return
		}
		renderCASLogin(c, service, msg)
	}
	if service == "" || !services.CASValidateService(service) {
		renderCASMessage(c, "该应用未接入 CAS 服务", "service 地址必须在应用管理的 CAS 白名单中")
		return
	}
	if username == "" || password == "" {
		back("请输入用户名和密码")
		return
	}
	accountKey := "login:account:" + username
	if !services.AllowAttempt("login:ip:"+c.ClientIP(), loginIPLimit, loginWindow) ||
		!services.AllowAttempt(accountKey, loginAccountLimit, loginWindow) {
		back("登录尝试过于频繁，请稍后再试")
		return
	}

	u, err := findUserByAccount(username)
	if err != nil || !utils.CheckPassword(u.Password, password) {
		if ldapUser, ldapErr := tryLDAPLogin(c, username, password); ldapErr == nil && ldapUser != nil {
			u = ldapUser
		} else {
			services.RecordSecurityEvent(c, "security.login_failed", services.AuditResultDenied, "CAS 登录失败: "+username)
			back("用户名或密码错误")
			return
		}
	}
	services.ResetAttempts(accountKey)
	if services.IsUserBanned(u.ID) {
		back("账号已被封禁")
		return
	}

	establishSession(c, u.ID)
	// establishSession 刚下发的会话 Cookie 在响应头中（请求尚未经过浏览器回带），
	// 从 Set-Cookie 提取会话 ID 用于 CAS ST 绑定（SAML 流程是 302 后重放，无此需求）
	sessionID := responseSessionID(c)
	if sessionID == "" {
		back("会话建立失败，请重试")
		return
	}
	services.RecordAudit(services.AuditEntry{
		UserID: u.ID, Username: u.Username,
		Action: "auth.cas.login", Result: services.AuditResultSuccess,
		Resource: "cas", Method: c.Request.Method, Path: "/cas/login",
		IP: c.ClientIP(), UserAgent: c.Request.UserAgent(), Status: http.StatusOK,
		Message: "CAS 登录成功, service: " + service,
	})
	ticket, err := services.CASServiceTicket(u.ID, service, sessionID)
	if err != nil {
		renderCASMessage(c, "票据签发失败", err.Error())
		return
	}
	sep := "?"
	if strings.Contains(service, "?") {
		sep = "&"
	}
	c.Redirect(http.StatusFound, service+sep+"ticket="+ticket)
}

// responseSessionID 从本请求刚下发的 Set-Cookie 中提取会话 ID
func responseSessionID(c *gin.Context) string {
	for _, ck := range c.Writer.Header().Values("Set-Cookie") {
		if strings.HasPrefix(ck, services.SessionCookieName+"=") {
			parts := strings.SplitN(ck[len(services.SessionCookieName)+1:], ";", 2)
			if len(parts) > 0 && parts[0] != "" {
				return parts[0]
			}
		}
	}
	return ""
}

// casIssueTicketAndRedirect 为已登录会话签发 ST 并 302 回 service
func casIssueTicketAndRedirect(c *gin.Context, session *models.UserSession, service string) {
	ticket, err := services.CASServiceTicket(session.UserID, service, session.ID)
	if err != nil {
		renderCASMessage(c, "票据签发失败", err.Error())
		return
	}
	sep := "?"
	if strings.Contains(service, "?") {
		sep = "&"
	}
	c.Redirect(http.StatusFound, service+sep+"ticket="+ticket)
}

// CASLogout 单点登出：销毁平台会话并向该会话已发过 ST 的全部 service
// back-channel POST CAS Single Sign-Out 通知（logoutRequest 表单）。
// 支持 ?service= 登出后回跳（同样要求白名单）。
func CASLogout(c *gin.Context) {
	service := c.Query("service")
	sessionID := ""
	if old, err := c.Cookie(services.SessionCookieName); err == nil {
		sessionID = old
	}
	if sessionID != "" {
		services.DeleteSession(sessionID)
		// CAS Single Sign-Out：通知该会话关联的所有 client 销毁应用侧会话
		services.CASSignOutSession(sessionID)
	}
	clearSessionCookie(c)
	if ids := accountIDs(c); len(ids) > 0 {
		setAccountsCookie(c, ids, time.Now().Add(services.SessionTTL))
	} else {
		clearAccountsCookie(c)
	}
	services.RecordAudit(services.AuditEntry{
		Action: "auth.cas.logout", Result: services.AuditResultSuccess,
		Resource: "cas", Method: c.Request.Method, Path: "/cas/logout",
		IP: c.ClientIP(), UserAgent: c.Request.UserAgent(), Status: http.StatusOK,
		Message: "CAS 单点登出（含 Single Sign-Out 通知）",
	})
	if service != "" && services.CASValidateService(service) {
		c.Redirect(http.StatusFound, service)
		return
	}
	renderCASMessage(c, "已退出登录", "已向本次会话登录过的应用发送单点登出通知")
}

// CASValidate CAS 1.0 票据校验：成功 "yes\n<username>\n"，失败 "no\n"
func CASValidate(c *gin.Context) {
	user, err := consumeCASTicket(c)
	if err != nil || user == nil {
		c.String(http.StatusOK, "no\n")
		return
	}
	c.String(http.StatusOK, "yes\n%s\n", user.Username)
}

// CASServiceValidate CAS 2.0 票据校验（XML，仅用户名）
func CASServiceValidate(c *gin.Context) {
	casServiceValidate(c, false)
}

// CASP3ServiceValidate CAS 3.0 票据校验（XML + 属性）
func CASP3ServiceValidate(c *gin.Context) {
	casServiceValidate(c, true)
}

func casServiceValidate(c *gin.Context, withAttrs bool) {
	user, err := consumeCASTicket(c)
	if err != nil || user == nil {
		code := "INVALID_TICKET"
		msg := "ticket 校验失败"
		if err != nil {
			if i := strings.Index(err.Error(), ":"); i > 0 && strings.HasPrefix(err.Error(), "INVALID_") {
				code = err.Error()[:i]
				msg = err.Error()[i+2:]
			} else {
				msg = err.Error()
			}
		}
		casXML(c, fmt.Sprintf(
			"<cas:serviceResponse xmlns:cas=%q>\r\n  <cas:authenticationFailure code=%q>%s</cas:authenticationFailure>\r\n</cas:serviceResponse>",
			casXMLNamespace, code, casXMLEscape(msg)))
		return
	}
	display := user.Nickname
	if display == "" {
		display = user.Username
	}
	// CAS 规范要求固定结构 <cas:serviceResponse>，map 序列化无法生成带命名空间前缀的
	// 元素名，这里手工构造协议 XML（服务端在应用管理登记后由标准 CAS 客户端解析）
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("<cas:serviceResponse xmlns:cas=%q>\r\n", casXMLNamespace))
	sb.WriteString("  <cas:authenticationSuccess>\r\n")
	sb.WriteString(fmt.Sprintf("    <cas:user>%s</cas:user>\r\n", casXMLEscape(user.Username)))
	if withAttrs {
		sb.WriteString("    <cas:attributes>\r\n")
		sb.WriteString(fmt.Sprintf("      <cas:username>%s</cas:username>\r\n", casXMLEscape(user.Username)))
		sb.WriteString(fmt.Sprintf("      <cas:nickname>%s</cas:nickname>\r\n", casXMLEscape(display)))
		sb.WriteString(fmt.Sprintf("      <cas:email>%s</cas:email>\r\n", casXMLEscape(user.Email)))
		sb.WriteString(fmt.Sprintf("      <cas:uid>%d</cas:uid>\r\n", user.ID))
		sb.WriteString(fmt.Sprintf("      <cas:role>%s</cas:role>\r\n", casXMLEscape(user.Role)))
		sb.WriteString("    </cas:attributes>\r\n")
	}
	sb.WriteString("  </cas:authenticationSuccess>\r\n</cas:serviceResponse>")
	casXML(c, sb.String())
}

// casXML 输出 CAS 协议 XML 响应
func casXML(c *gin.Context, body string) {
	c.Header("Content-Type", "application/xml; charset=utf-8")
	c.String(http.StatusOK, body)
}

// casXMLEscape CAS XML 文本转义
func casXMLEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

// consumeCASTicket 从请求参数校验并消费 ST（service 必须命中白名单）
func consumeCASTicket(c *gin.Context) (*models.User, error) {
	ticket := c.Query("ticket")
	service := c.Query("service")
	if ticket == "" {
		if v := c.Request.FormValue("ticket"); v != "" {
			ticket = v
		}
	}
	if service == "" {
		if v := c.Request.FormValue("service"); v != "" {
			service = v
		}
	}
	if !services.CASValidateService(service) {
		return nil, fmt.Errorf("INVALID_SERVICE: service 未在白名单中")
	}
	_, user, err := services.CASConsumeTicket(ticket, service)
	if err == nil {
		services.RecordAudit(services.AuditEntry{
			UserID: user.ID, Username: user.Username,
			Action: "auth.cas.validate", Result: services.AuditResultSuccess,
			Resource: "cas", Method: c.Request.Method, Path: c.Request.URL.Path,
			IP: c.ClientIP(), UserAgent: c.Request.UserAgent(), Status: http.StatusOK,
			Message: "CAS 票据校验成功: " + service,
		})
	}
	return user, err
}

// ---------- 页面渲染 ----------

// renderCASLogin CAS 登录页（与 SAML SSO 登录页同风格）
func renderCASLogin(c *gin.Context, service, errMsg string) {
	b := &strings.Builder{}
	b.WriteString("<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>登录 · OauthGo</title><style>")
	b.WriteString("body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;background:#f4f4f5;color:#18181b;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:20px}")
	b.WriteString(".card{background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:28px;width:100%;max-width:420px;box-shadow:0 10px 30px rgba(0,0,0,.06)}")
	b.WriteString("h1{font-size:18px;margin:0 0 6px}.sub{color:#71717a;font-size:13px;margin:0 0 18px}")
	b.WriteString("label{display:block;font-size:13px;color:#52525b;margin:12px 0 4px}")
	b.WriteString("input{width:100%;box-sizing:border-box;padding:9px 12px;border:1px solid #d4d4d8;border-radius:8px;font-size:14px}")
	b.WriteString("input:focus{outline:2px solid #18181b22;border-color:#18181b55}")
	b.WriteString("button{width:100%;margin-top:18px;padding:10px;background:#18181b;color:#fff;border:0;border-radius:8px;font-size:14px;cursor:pointer}")
	b.WriteString("button:hover{opacity:.9}.err{color:#dc2626;font-size:13px;margin:0 0 4px}")
	b.WriteString(".foot{color:#a1a1aa;font-size:12px;text-align:center;margin-top:14px}</style></head><body><div class=\"card\">")
	b.WriteString("<h1>统一认证</h1><p class=\"sub\">应用 <strong>" + html.EscapeString(displayServiceHost(service)) + "</strong> 请求登录</p>")
	if errMsg != "" {
		b.WriteString("<p class=\"err\">" + html.EscapeString(errMsg) + "</p>")
	}
	b.WriteString(fmt.Sprintf("<form method=\"post\" action=\"/cas/login\">"+
		"<input type=\"hidden\" name=\"service\" value=\"%s\">"+
		"<label>用户名</label><input name=\"username\" autocomplete=\"username\" required>"+
		"<label>密码</label><input type=\"password\" name=\"password\" autocomplete=\"current-password\" required>"+
		"<button type=\"submit\">登录并授权</button></form>", html.EscapeString(service)))
	b.WriteString("<p class=\"foot\">OauthGo · CAS 统一认证</p></div></body></html>")
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, b.String())
}

// renderCASMessage CAS 提示页
func renderCASMessage(c *gin.Context, title, detail string) {
	b := &strings.Builder{}
	b.WriteString("<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>OauthGo</title><style>")
	b.WriteString("body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;background:#f4f4f5;color:#18181b;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:20px}")
	b.WriteString(".card{background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:28px;width:100%;max-width:420px;box-shadow:0 10px 30px rgba(0,0,0,.06)}")
	b.WriteString("h1{font-size:18px;margin:0 0 6px}.sub{color:#71717a;font-size:13px;margin:0}")
	b.WriteString(".foot{color:#a1a1aa;font-size:12px;text-align:center;margin-top:14px}</style></head><body><div class=\"card\">")
	b.WriteString("<h1>" + html.EscapeString(title) + "</h1><p class=\"sub\">" + html.EscapeString(detail) + "</p>")
	b.WriteString("<p class=\"foot\">OauthGo · CAS 统一认证</p></div></body></html>")
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, b.String())
}

// displayServiceHost 提取 service 展示名（host 部分，避免泄露完整 query）
func displayServiceHost(service string) string {
	if service == "" {
		return "未知应用"
	}
	if i := strings.Index(service, "://"); i >= 0 {
		rest := service[i+3:]
		if j := strings.IndexAny(rest, "/?"); j >= 0 {
			return rest[:j]
		}
		return rest
	}
	return service
}

// CASClientInfo 暴露给管理端的 CAS 服务端点信息
func CASClientInfo(c *gin.Context) {
	host := baseHost()
	utils.Success(c, gin.H{
		"base_url": host,
		"endpoints": gin.H{
			"login":            host + "/cas/login",
			"logout":           host + "/cas/logout",
			"validate":         host + "/cas/validate",
			"service_validate": host + "/cas/serviceValidate",
			"p3_validate":      host + "/cas/p3/serviceValidate",
		},
		"note": "service 白名单在各应用编辑弹窗「高级参数 → CAS service 白名单」中配置；登录成功签发 ST（30 秒一次性），支持 CAS 1.0/2.0/3.0 校验与 Single Sign-Out",
	})
}
