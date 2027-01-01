package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"OauthGo/models"
	"OauthGo/providers"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// 目标站点登录选择页：目标站点（彩虹 / REST 协议）发起的登录可返回本页地址，
// 用户在页面上选择第三方渠道（App 勾选的登录类型）或使用平台账号密码登录（兜底）。
//
// 与 OAuth2 授权选择页（oauth2ConsentPage）能力对齐：
//   - 渠道按钮：/app-login/go?session=&provider= → 校验勾选类型与渠道可用性后 302 到第三方授权页；
//   - 账号密码表单：POST /app-login/password → 签发一次性 code 302 回目标站点（与第三方回调一致）；
//   - 任何失败（渠道不可用 / 授权被拒 / 会话过期）都回到本页展示可读原因，不会让用户卡死。

const appLoginTypeFallback = "account"

// appSessionFromQuery 读取并校验登录会话；无效时返回 nil 并渲染错误页。
func appSessionFromQuery(c *gin.Context, sessionID string) (*models.App, *services.AppSession, bool) {
	sess, ok := services.GetAppSession(sessionID)
	if !ok {
		appLoginErrorPage(c, sessionID, "", "登录会话已失效，请回到应用重新发起登录")
		return nil, nil, false
	}
	app, err := services.GetAppByID(sess.AppID)
	if err != nil {
		appLoginErrorPage(c, sessionID, "", "应用不存在或已禁用")
		return nil, nil, false
	}
	return app, &sess, true
}

// AppLoginPage 登录方式选择页（目标站点用户可见）
// GET /app-login?session=<state>&error=
func AppLoginPage(c *gin.Context) {
	sessionID := c.Query("session")
	app, sess, ok := appSessionFromQuery(c, sessionID)
	if !ok {
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, appLoginPageHTML(app, sess, sessionID, c.Query("error")))
}

// AppLoginRedirect 选择页点击第三方渠道：校验勾选类型与渠道可用性后跳转第三方授权页。
// GET /app-login/go?session=<state>&provider=qq
func AppLoginRedirect(c *gin.Context) {
	sessionID := c.Query("session")
	providerName := strings.TrimSpace(c.Query("provider"))
	app, sess, ok := appSessionFromQuery(c, sessionID)
	if !ok {
		return
	}

	backToPage := func(msg string) {
		c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/app-login",
			map[string]string{"session": sessionID, "error": msg}))
	}

	// 渠道必须在应用勾选的登录类型中（兼容彩虹类型名 wx / provider 名 wechat 两种写法）
	resolved, ok := services.ResolveType(providerName, app.Mode)
	if !ok || !services.AppSupportsType(app, resolved) {
		backToPage("该应用未开启此登录类型: " + providerName)
		return
	}
	prov, ok := loadProvider(resolved)
	if !ok {
		backToPage("登录渠道未配置或未启用，可使用下方账号密码登录")
		return
	}
	state := services.CreateAppSession(sess.AppID, resolved, providerName, sess.RedirectURI)
	authURL := prov.GetAuthURL(state)
	if authURL == "" {
		backToPage("该登录类型不支持网页跳转，可使用下方账号密码登录")
		return
	}
	c.Redirect(http.StatusFound, authURL)
}

// AppLoginPassword 选择页账号密码登录（兜底）：校验平台账密后签发一次性 code 回目标站点。
// POST /app-login/password  form: session, username, password
func AppLoginPassword(c *gin.Context) {
	sessionID := c.Request.FormValue("session")
	app, sess, ok := appSessionFromQuery(c, sessionID)
	if !ok {
		return
	}
	backToPage := func(msg string) {
		c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/app-login",
			map[string]string{"session": sessionID, "error": msg}))
	}

	username := strings.TrimSpace(c.Request.FormValue("username"))
	password := c.Request.FormValue("password")
	if username == "" || password == "" {
		backToPage("请输入用户名和密码")
		return
	}

	// 与 /api/auth/login 同等级限流（按 IP 与账号双维度）
	accountKey := "login:account:" + username
	if !services.AllowAttempt("login:ip:"+c.ClientIP(), loginIPLimit, loginWindow) ||
		!services.AllowAttempt(accountKey, loginAccountLimit, loginWindow) {
		backToPage("登录尝试过于频繁，请稍后再试")
		return
	}
	u, err := findUserByAccount(username)
	if err != nil || !utils.CheckPassword(u.Password, password) {
		// LDAP 回退：本地密码验证失败（或用户不存在）时尝试企业目录验证
		if ldapUser, ldapErr := tryLDAPLogin(c, username, password); ldapErr == nil && ldapUser != nil {
			u = ldapUser
		} else {
			services.RecordSecurityEvent(c, "security.login_failed", services.AuditResultDenied, "目标站点账密登录失败: "+username)
			backToPage("用户名或密码错误")
			return
		}
	}
	services.ResetAttempts(accountKey)
	if services.IsUserBanned(u.ID) {
		backToPage("账号已被封禁")
		return
	}

	// 回跳协议语义与第三方回调完全一致：
	// LoginCode.Type 沿用发起时的 type（未传时 account），保证接入方 act=callback / query 按 type 过滤时能命中。
	typeName := strings.TrimSpace(sess.Type)
	if typeName == "" {
		typeName = appLoginTypeFallback
	}
	info := &providers.UserInfo{
		OpenID:   fmt.Sprintf("uid_%d", u.ID),
		Nickname: u.Nickname,
		Avatar:   u.Avatar,
		Email:    u.Email,
	}
	record, err := services.IssueLoginCode(sess.AppID, typeName, "password", info, c.ClientIP())
	if err != nil {
		backToPage("签发登录码失败，请稍后重试")
		return
	}

	_ = services.RecordLogin(app.ID, app.Name, models.LoginRecord{
		Username:  u.Username,
		Nickname:  u.Nickname,
		Avatar:    u.Avatar,
		Platform:  typeName,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    1,
	})
	services.RecordAudit(services.AuditEntry{
		UserID:    u.ID,
		Username:  u.Username,
		Action:    "app_login.password",
		Result:    services.AuditResultSuccess,
		Resource:  "app_login",
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    http.StatusFound,
		Message:   "应用: " + app.Name + "，type: " + typeName,
	})

	params := map[string]string{
		"type": typeName,
		"code": record.Code,
	}
	params["sign"] = services.ComputeSign(params, app.AppKey)
	c.Redirect(http.StatusFound, buildRedirectURL(sess.RedirectURI, params))
}

// appLoginErrorPage 会话无效时的独立错误页（无法回选择页）
func appLoginErrorPage(c *gin.Context, sessionID, title, msg string) {
	if title == "" {
		title = "登录会话失效"
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, simpleErrorHTML(title, msg))
}

// simpleErrorHTML 最小错误页（与设备页风格一致）
func simpleErrorHTML(title, msg string) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>" + htmlEscape(title) + " · OauthGo</title><style>")
	b.WriteString("body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;background:#f4f4f5;color:#18181b;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:20px}")
	b.WriteString(".card{background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:28px;width:100%;max-width:420px;box-shadow:0 10px 30px rgba(0,0,0,.06)}")
	b.WriteString("h1{font-size:18px;margin:0 0 8px}.err{color:#dc2626;font-size:14px;margin:0}")
	b.WriteString("</style></head><body><div class=\"card\"><h1>" + htmlEscape(title) + "</h1>")
	b.WriteString("<p class=\"err\">" + htmlEscape(msg) + "</p></div></body></html>")
	return b.String()
}

// appLoginPageHTML 渲染目标站点登录方式选择页
func appLoginPageHTML(app *models.App, sess *services.AppSession, sessionID, errMsg string) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>登录 · " + htmlEscape(app.Name) + "</title><style>")
	b.WriteString("body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;background:#f4f4f5;color:#18181b;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:20px}")
	b.WriteString(".card{background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:28px;width:100%;max-width:420px;box-shadow:0 10px 30px rgba(0,0,0,.06)}")
	b.WriteString("h1{font-size:18px;margin:0 0 4px}h2{font-size:13px;color:#71717a;font-weight:600;margin:22px 0 8px;text-transform:uppercase;letter-spacing:.05em}")
	b.WriteString(".sub{color:#71717a;font-size:13px;margin:0 0 18px}.err{color:#dc2626;font-size:13px;margin-top:8px}")
	b.WriteString("a.btn{display:flex;align-items:center;justify-content:center;padding:10px 14px;border:1px solid #e4e4e7;border-radius:8px;text-decoration:none;color:#18181b;font-size:14px;margin-bottom:8px;transition:background .15s}")
	b.WriteString("a.btn:hover{background:#f4f4f5}")
	// 输入框字号 16px 起：小于 16px 会触发 iOS Safari 聚焦时自动放大页面（移动端体验问题）
	b.WriteString("input{width:100%;box-sizing:border-box;padding:9px 11px;border:1px solid #d4d4d8;border-radius:8px;font-size:16px;margin-bottom:8px}")
	b.WriteString("button{width:100%;padding:10px 14px;border:none;border-radius:8px;background:#18181b;color:#fff;font-size:14px;cursor:pointer}")
	b.WriteString(".divider{display:flex;align-items:center;gap:12px;margin:18px 0 4px;color:#a1a1aa;font-size:12px}.divider::before,.divider::after{content:\"\";flex:1;height:1px;background:#e4e4e7}")
	b.WriteString(".hint{color:#a1a1aa;font-size:12px;margin-top:14px;line-height:1.7}")
	// 移动端 / 小屏适配：收紧留白，避免卡片贴边或撑满
	b.WriteString("@media (max-width:480px){body{padding:12px}.card{padding:20px}h1{font-size:17px}}")
	b.WriteString("</style></head><body><div class=\"card\">")
	b.WriteString("<h1>登录 · " + htmlEscape(app.Name) + "</h1>")
	b.WriteString("<p class=\"sub\">选择一种方式继续，登录完成后将自动回到应用。</p>")
	if errMsg != "" {
		b.WriteString("<p class=\"err\">" + htmlEscape(errMsg) + "</p>")
	}

	// 第三方渠道：仅列出应用勾选（types）且当前可用的渠道
	type opt struct{ Name, DisplayName string }
	var opts []opt
	var types []string
	_ = json.Unmarshal([]byte(app.Types), &types)
	for _, t := range types {
		resolved, ok := services.ResolveType(t, app.Mode)
		if !ok {
			continue
		}
		if !services.AppSupportsType(app, resolved) {
			continue
		}
		prov, ok := loadProvider(resolved)
		if !ok || prov.GetAuthURL("") == "" {
			continue
		}
		if meta, ok := providers.FindMeta(resolved); ok {
			opts = append(opts, opt{resolved, meta.DisplayName})
		}
	}
	if len(opts) > 0 {
		b.WriteString("<h2>第三方登录</h2>")
		for _, o := range opts {
			href := "/app-login/go?session=" + url.QueryEscape(sessionID) + "&provider=" + url.QueryEscape(o.Name)
			b.WriteString("<a class=\"btn\" href=\"" + htmlEscape(href) + "\">使用 " + htmlEscape(o.DisplayName) + " 登录</a>")
		}
		b.WriteString("<div class=\"divider\">或使用账号密码登录</div>")
	}

	// 账号密码登录（兜底）：无论第三方渠道状态如何始终可用
	b.WriteString("<form method=\"post\" action=\"/app-login/password\">")
	b.WriteString("<input type=\"hidden\" name=\"session\" value=\"" + htmlEscape(sessionID) + "\">")
	b.WriteString("<input name=\"username\" autocomplete=\"username\" placeholder=\"用户名 / 邮箱 / 手机号\" required>")
	b.WriteString("<input name=\"password\" type=\"password\" autocomplete=\"current-password\" placeholder=\"密码\" required>")
	b.WriteString("<button type=\"submit\">登录</button>")
	b.WriteString("</form>")
	b.WriteString("<p class=\"hint\">没有账号？请到 " + htmlEscape(baseHost()) + "/register 注册，或使用上方第三方渠道快捷登录。</p>")
	b.WriteString("</div></body></html>")
	return b.String()
}
