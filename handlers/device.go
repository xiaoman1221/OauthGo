package handlers

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/providers"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// ---------- 标准 RFC 8628 端点 ----------

// DeviceAuthorize 设备授权端点（RFC 8628 §3.1 / §3.2）
// POST /device/authorize  （application/x-www-form-urlencoded，client_id + client_secret 必填）
//
//	响应：{ device_code, user_code, verification_uri, verification_uri_complete, expires_in, interval }
//
// 需要 client_secret：设备码流无法像授权码流那样靠 scheme 落点绑定客户端，
// 公开客户端可直接发起的设备码会被用于跨设备钓鱼（诱导用户批准攻击者发起的请求）；
// 本平台的桌面/移动接入方按既有生态内嵌 AppKey，与彩虹 / REST 协议一致。
func DeviceAuthorize(c *gin.Context) {
	if err := c.Request.ParseForm(); err != nil {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_request", "无法解析请求体")
		return
	}
	clientID := oauth2AuthParam(c, "client_id", "appid", "app_id")
	clientSecret := oauth2AuthParam(c, "client_secret", "appkey", "app_key", "app_secret")
	if clientID == "" {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_request", "缺少 client_id")
		return
	}
	app, err := services.GetAppByID(clientID)
	if err != nil || !oauth2SecretEqual(app.AppKey, clientSecret) {
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_client", "客户端认证失败")
		return
	}
	if app.Mode != services.ModeOAuth2 && app.Mode != services.ModeCompat {
		oauth2TokenError(c, http.StatusForbidden, "unauthorized_client", "该应用未开启 OAuth2/OIDC 协议")
		return
	}

	scope := strings.TrimSpace(oauth2AuthParam(c, "scope"))
	if scope == "" {
		scope = "openid profile"
	}
	dc, err := services.CreateDeviceAuth(app, scope)
	if err != nil {
		oauth2TokenError(c, http.StatusInternalServerError, "server_error", "签发设备码失败")
		return
	}

	verURI := baseHost() + "/device"
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"device_code":                dc.DeviceCode,
		"user_code":                  dc.UserCode,
		"verification_uri":           verURI,
		"verification_uri_complete":  verURI + "?user_code=" + dc.UserCode,
		"expires_in":                 int(services.DeviceCodeTTL / time.Second),
		"interval":                   int(services.DevicePollInterval / time.Second),
	})
}

// oauth2TokenByDevice 设备码 grant（RFC 8628 §3.4 / §3.5）：
// grant_type=urn:ietf:params:oauth:grant-type:device_code
func oauth2TokenByDevice(c *gin.Context, app *models.App) {
	result, err := services.PollDeviceCode(app, c.Request.Form.Get("device_code"))
	if err != nil {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", err.Error())
		return
	}
	switch result.Status {
	case "slow_down":
		oauth2TokenError(c, http.StatusBadRequest, "slow_down", "轮询过快，请增大间隔后重试")
		return
	case "pending":
		oauth2TokenError(c, http.StatusBadRequest, "authorization_pending", "用户尚未完成授权")
		return
	case "expired":
		oauth2TokenError(c, http.StatusBadRequest, "expired_token", "设备码已过期，请重新发起")
		return
	case "denied":
		oauth2TokenError(c, http.StatusBadRequest, "access_denied", "用户拒绝了授权")
		return
	}
	dc := result.Code
	// 封禁用户不允许通过设备码取得令牌
	if services.IsUserBanned(dc.UserID) {
		oauth2TokenError(c, http.StatusBadRequest, "access_denied", "账号已被封禁")
		return
	}
	var user models.User
	if err := database.DB.First(&user, dc.UserID).Error; err != nil {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "用户不存在")
		return
	}
	resp, err := createOAuth2TokenResponse(database.DB, app, dc.UserID, dc.Scope, "", "")
	if err != nil {
		oauth2TokenError(c, http.StatusInternalServerError, "server_error", "签发令牌失败")
		return
	}
	_ = services.RecordLogin(app.ID, app.Name, models.LoginRecord{
		Username:  user.Username,
		Nickname:  user.Nickname,
		Avatar:    user.Avatar,
		Platform:  "device_code",
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    1,
	})
	oauth2TokenOK(c, resp)
}

// ---------- 浏览器审批页 ----------

// DevicePage 设备码审批页（verification_uri）
// GET /device?user_code=XXXX-XXXX
// 未登录 → 密码登录表单；已登录 → 批准 / 拒绝。
// SameSite=Lax 会话 Cookie：跨站 POST 不携带 Cookie，无法借受害者会话为他人设备授权。
func DevicePage(c *gin.Context) {
	userCode := services.NormalizeUserCode(c.Query("user_code"))
	uid := uint(0)
	var displayName string
	if sess := sessionFromCookie(c); sess != nil {
		var u models.User
		if err := database.DB.First(&u, sess.UserID).Error; err == nil && !services.IsUserBanned(u.ID) {
			uid = u.ID
			displayName = u.Nickname
			if displayName == "" {
				displayName = u.Username
			}
		}
	}

	var appName, msg, state string
	showConfirm := false
	if userCode != "" {
		dc, err := services.FindPendingDeviceByUserCode(userCode)
		switch {
		case err != nil:
			state = "invalid"
			msg = err.Error()
		case uid == 0:
			state = "need_login"
		default:
			if app, appErr := services.GetAppByID(dc.AppID); appErr == nil {
				appName = app.Name
			} else {
				appName = dc.AppID
			}
			state = "confirm"
			showConfirm = true
		}
	} else {
		state = "input"
	}
	// 第三方登录失败 / 账密登录失败会以 error 参数回到本页，展示可读原因
	if errMsg := strings.TrimSpace(c.Query("error")); errMsg != "" && state != "invalid" {
		msg = errMsg
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, devicePageHTML(userCode, appName, displayName, state, msg, showConfirm))
}

// devicePageHTML 渲染设备码审批页（复用授权页的视觉风格）
func devicePageHTML(userCode, appName, displayName, state, msg string, showConfirm bool) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>设备登录确认 · OauthGo</title><style>")
	b.WriteString("body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;background:#f4f4f5;color:#18181b;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:20px}")
	b.WriteString(".card{background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:28px;width:100%;max-width:420px;box-shadow:0 10px 30px rgba(0,0,0,.06)}")
	b.WriteString("h1{font-size:18px;margin:0 0 4px}h2{font-size:13px;color:#71717a;font-weight:600;margin:22px 0 8px;text-transform:uppercase;letter-spacing:.05em}")
	b.WriteString(".sub{color:#71717a;font-size:13px;margin:0 0 18px}.code{font-size:24px;letter-spacing:2px;font-weight:600;font-family:ui-monospace,monospace}")
	// 仅设备码输入框大写显示（配合服务端 NormalizeUserCode 规整），
	// 用户名 / 密码等账号输入框保持原样，避免视觉上「把输入的字符全转大写」误导用户。
	// 输入框字号 16px 起：小于 16px 会触发 iOS Safari 聚焦时自动放大页面（移动端体验问题）。
	b.WriteString("input{width:100%;box-sizing:border-box;padding:9px 11px;border:1px solid #d4d4d8;border-radius:8px;font-size:16px;margin-bottom:8px}")
	b.WriteString("#user_code{text-transform:uppercase}")
	b.WriteString("button{width:100%;padding:10px 14px;border:none;border-radius:8px;background:#18181b;color:#fff;font-size:14px;cursor:pointer}")
	b.WriteString("button.ghost{background:#fff;color:#18181b;border:1px solid #e4e4e7;margin-top:6px}button:disabled{opacity:.5;cursor:not-allowed}")
	b.WriteString(".ok{color:#059669}.err{color:#dc2626;font-size:13px;margin-top:8px}.hint{color:#a1a1aa;font-size:12px;margin-top:14px;line-height:1.7}")
	b.WriteString(".oauths{display:flex;flex-direction:column;gap:8px;margin-top:10px}")
	b.WriteString("a.oauth{display:block;padding:10px 14px;border:1px solid #e4e4e7;border-radius:8px;background:#fff;color:#18181b;font-size:14px;text-align:center;text-decoration:none}")
	b.WriteString("a.oauth:hover{border-color:#a1a1aa}")
	b.WriteString(".divider{display:flex;align-items:center;gap:12px;margin:18px 0 4px;color:#a1a1aa;font-size:12px}.divider::before,.divider::after{content:\"\";flex:1;height:1px;background:#e4e4e7}")
	// 移动端 / 小屏适配：收紧留白，避免卡片贴边或撑满
	b.WriteString("@media (max-width:480px){body{padding:12px}.card{padding:20px}h1{font-size:17px}.code{font-size:22px}}")
	b.WriteString("</style></head><body><div class=\"card\"><h1>设备登录确认</h1>")
	b.WriteString("<p class=\"sub\">在桌面 / 移动应用中发起的登录请求正在等待你的确认。</p>")

	switch {
	case state == "invalid":
		b.WriteString("<p class=\"err\">" + htmlEscape(msg) + "</p>")
		deviceInputForm(&b)
	case state == "input" || (state == "need_login" && userCode == ""):
		deviceInputForm(&b)
	case state == "need_login":
		b.WriteString("<p class=\"code\">" + htmlEscape(userCode) + "</p>")
		if msg != "" {
			b.WriteString("<p class=\"err\">" + htmlEscape(msg) + "</p>")
		}
		b.WriteString("<p class=\"sub\">请先登录 OauthGo 账号，再确认该设备的登录请求。</p>")
		// 第三方登录：使用主站已开通渠道，登录成功后自动回到本页继续确认
		if ps := deviceOAuthProviders(); len(ps) > 0 {
			b.WriteString("<div class=\"oauths\">")
			for _, p := range ps {
				href := "/api/oauth/" + url.PathEscape(p.Name) + "/login?device=1&user_code=" + url.QueryEscape(userCode)
				b.WriteString("<a class=\"oauth\" href=\"" + htmlEscape(href) + "\">使用 " + htmlEscape(p.DisplayName) + " 登录</a>")
			}
			b.WriteString("</div>")
			b.WriteString("<div class=\"divider\">或使用账号密码</div>")
		}
		b.WriteString("<form method=\"post\" action=\"/device/login\">")
		b.WriteString("<input type=\"hidden\" name=\"user_code\" value=\"" + htmlEscape(userCode) + "\">")
		b.WriteString("<input name=\"username\" autocomplete=\"username\" placeholder=\"用户名 / 邮箱 / 手机号\" required>")
		b.WriteString("<input name=\"password\" type=\"password\" autocomplete=\"current-password\" placeholder=\"密码\" required>")
		b.WriteString("<button type=\"submit\">登录并继续</button>")
		b.WriteString("</form>")
	case showConfirm:
		b.WriteString("<h2>当前登录</h2><p class=\"sub\"><b>" + htmlEscape(displayName) + "</b></p>")
		if msg != "" {
			b.WriteString("<p class=\"err\">" + htmlEscape(msg) + "</p>")
		}
		b.WriteString("<h2>待确认设备</h2><p class=\"code\">" + htmlEscape(userCode) + "</p>")
		b.WriteString("<p class=\"sub\">应用 <strong>" + htmlEscape(appName) + "</strong> 请求获取您的登录身份。</p>")
		b.WriteString("<form method=\"post\" action=\"/device/confirm\" style=\"margin-top:16px\">")
		b.WriteString("<input type=\"hidden\" name=\"user_code\" value=\"" + htmlEscape(userCode) + "\">")
		b.WriteString("<button type=\"submit\" name=\"action\" value=\"approve\">确认登录</button>")
		b.WriteString("<button class=\"ghost\" type=\"submit\" name=\"action\" value=\"deny\">拒绝</button>")
		b.WriteString("</form>")
		b.WriteString("<p class=\"hint\">确认后请回到应用继续，本页面无需其他操作。</p>")
	}
	b.WriteString("</div></body></html>")
	return b.String()
}

// deviceOAuthProviders 列出可用于设备审批页登录的第三方渠道：
// 已启用、应用于主站登录、支持网页跳转（纯小程序等无跳转渠道排除）。
func deviceOAuthProviders() []models.Provider {
	var ps []models.Provider
	if err := database.DB.Where("enabled = ? AND main_site = ?", true, true).Order("sort").Find(&ps).Error; err != nil {
		return nil
	}
	out := make([]models.Provider, 0, len(ps))
	for _, p := range ps {
		prov, ok := loadProvider(p.Name)
		if !ok {
			continue
		}
		if prov.GetAuthURL("state") == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func deviceInputForm(b *strings.Builder) {
	b.WriteString("<form method=\"get\" action=\"/device\">")
	b.WriteString("<label class=\"sub\" for=\"user_code\">输入应用上显示的设备码</label>")
	b.WriteString("<input id=\"user_code\" name=\"user_code\" placeholder=\"XXXX-XXXX\" maxlength=\"9\" required autofocus>")
	b.WriteString("<button type=\"submit\">下一步</button>")
	b.WriteString("</form>")
}

// DeviceLogin 设备码审批页的登录（成功后回到审批页）
// POST /device/login  form: user_code, username, password
func DeviceLogin(c *gin.Context) {
	userCode := services.NormalizeUserCode(c.Request.FormValue("user_code"))
	username := strings.TrimSpace(c.Request.FormValue("username"))
	password := c.Request.FormValue("password")

	// 设备码有效性前置校验（无效短码不消耗登录尝试）
	if _, err := services.FindPendingDeviceByUserCode(userCode); err != nil {
		devicePageError(c, userCode, err.Error())
		return
	}
	// 与 /api/auth/login 同等级限流
	accountKey := "login:account:" + username
	if !services.AllowAttempt("login:ip:"+c.ClientIP(), loginIPLimit, loginWindow) ||
		!services.AllowAttempt(accountKey, loginAccountLimit, loginWindow) {
		devicePageError(c, userCode, "登录尝试过于频繁，请稍后再试")
		return
	}
	u, err := findUserByAccount(username)
	if err != nil || !utils.CheckPassword(u.Password, password) {
		// LDAP 回退：本地密码验证失败（或用户不存在）时尝试企业目录验证
		if ldapUser, ldapErr := tryLDAPLogin(c, username, password); ldapErr == nil && ldapUser != nil {
			u = ldapUser
		} else {
			devicePageError(c, userCode, "用户名或密码错误")
			return
		}
	}
	services.ResetAttempts(accountKey)
	if services.IsUserBanned(u.ID) {
		devicePageError(c, userCode, "账号已被封禁")
		return
	}
	establishSession(c, u.ID)
	c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/device", map[string]string{"user_code": userCode}))
}

// DeviceConfirm 批准 / 拒绝设备码请求
// POST /device/confirm  form: user_code, action(approve|deny)
func DeviceConfirm(c *gin.Context) {
	userCode := services.NormalizeUserCode(c.Request.FormValue("user_code"))
	action := c.Request.FormValue("action")

	sess := sessionFromCookie(c)
	if sess == nil {
		c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/device", map[string]string{"user_code": userCode}))
		return
	}
	var u models.User
	if err := database.DB.First(&u, sess.UserID).Error; err != nil {
		devicePageError(c, userCode, "登录会话无效，请刷新重试")
		return
	}

	var msg string
	if action == "deny" {
		if err := services.DenyDeviceCode(userCode); err != nil {
			devicePageError(c, userCode, err.Error())
			return
		}
		msg = "已拒绝该设备的登录请求"
		services.RecordAudit(services.AuditEntry{
			UserID: u.ID, Username: u.Username,
			Action: "device.confirm", Result: services.AuditResultDenied,
			Resource: "device", Method: c.Request.Method, Path: c.Request.URL.Path,
			IP: c.ClientIP(), UserAgent: c.Request.UserAgent(), Status: http.StatusOK,
			Message: "用户拒绝设备码 " + userCode,
		})
	} else {
		dc, err := services.ApproveDeviceCode(userCode, u.ID)
		if err != nil {
			devicePageError(c, userCode, err.Error())
			return
		}
		appName := dc.AppID
		if app, appErr := services.GetAppByID(dc.AppID); appErr == nil {
			appName = app.Name
		}
		msg = "已确认，请回到应用继续"
		services.RecordAudit(services.AuditEntry{
			UserID: u.ID, Username: u.Username,
			Action: "device.confirm", Result: services.AuditResultSuccess,
			Resource: "device", Method: c.Request.Method, Path: c.Request.URL.Path,
			IP: c.ClientIP(), UserAgent: c.Request.UserAgent(), Status: http.StatusOK,
			Message: "批准应用「" + appName + "」的设备码登录 " + userCode,
		})
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>设备登录确认 · OauthGo</title></head>")
	b.WriteString("<body style=\"font-family:system-ui;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:16px;box-sizing:border-box;background:#f4f4f5;color:#18181b\">")
	b.WriteString("<div style=\"background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:24px;width:100%;max-width:420px\">")
	b.WriteString("<h1 style=\"font-size:18px;margin:0 0 8px\">" + htmlEscape(msg) + "</h1>")
	b.WriteString("<p style=\"color:#71717a;font-size:14px;margin:0\">本页面可以关闭。</p></div></body></html>")
	c.String(http.StatusOK, b.String())
}

// devicePageError 带错误信息重新渲染审批页
func devicePageError(c *gin.Context, userCode, msg string) {
	uid := uint(0)
	var displayName string
	if sess := sessionFromCookie(c); sess != nil {
		var u models.User
		if err := database.DB.First(&u, sess.UserID).Error; err == nil {
			uid = u.ID
			displayName = u.Nickname
			if displayName == "" {
				displayName = u.Username
			}
		}
	}
	state := "input"
	if userCode != "" {
		if uid == 0 {
			state = "need_login"
		} else {
			// 有效码 + 已登录 → 重新走确认流程并展示错误
			state = "invalid"
		}
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, devicePageHTML(userCode, "", displayName, state, msg, false))
}

// ---------- REST 风格设备码端点（与标准端点共用同一套状态机） ----------

// RESTDeviceAuthorize 设备码授权（REST 协议风格）
// POST /api/v1/device/authorize  body: {appid, appkey, scope?}
// 响应 data: { device_code, user_code, verification_uri, verification_uri_complete, expires_in, interval }
func RESTDeviceAuthorize(c *gin.Context) {
	params := restParams(c)
	app, errMsg := resolveApp(params["appid"], params["appkey"], services.ModeREST, services.ModeCompat, services.ModeOAuth2)
	if app == nil {
		services.RecordSecurityEvent(c, "security.app_auth_failed", services.AuditResultDenied, errMsg)
		restFail(c, 1, errMsg)
		return
	}
	scope := strings.TrimSpace(params["scope"])
	if scope == "" {
		scope = "openid profile"
	}
	dc, err := services.CreateDeviceAuth(app, scope)
	if err != nil {
		restFail(c, 1, "签发设备码失败")
		return
	}
	verURI := baseHost() + "/device"
	restOK(c, gin.H{
		"device_code":                dc.DeviceCode,
		"user_code":                  dc.UserCode,
		"verification_uri":           verURI,
		"verification_uri_complete":  verURI + "?user_code=" + dc.UserCode,
		"expires_in":                 int(services.DeviceCodeTTL / time.Second),
		"interval":                   int(services.DevicePollInterval / time.Second),
	})
}

// RESTDevicePoll 设备轮询（REST 协议风格）
// POST /api/v1/device/poll  body: {appid, appkey, device_code}
// 响应 data.status: pending / ok / denied / expired；ok 时附带一次性 code（换 userinfo 用）
func RESTDevicePoll(c *gin.Context) {
	params := restParams(c)
	app, errMsg := resolveApp(params["appid"], params["appkey"], services.ModeREST, services.ModeCompat, services.ModeOAuth2)
	if app == nil {
		services.RecordSecurityEvent(c, "security.app_auth_failed", services.AuditResultDenied, errMsg)
		restFail(c, 1, errMsg)
		return
	}
	result, err := services.PollDeviceCode(app, params["device_code"])
	if err != nil {
		restFail(c, 1, err.Error())
		return
	}
	switch result.Status {
	case "slow_down":
		restOK(c, gin.H{"status": "slow_down", "interval": int(services.DevicePollInterval / time.Second)})
	case "pending":
		restOK(c, gin.H{"status": "pending", "interval": int(services.DevicePollInterval / time.Second)})
	case "expired":
		restOK(c, gin.H{"status": "expired"})
	case "denied":
		restOK(c, gin.H{"status": "denied"})
	case "approved":
		dc := result.Code
		if services.IsUserBanned(dc.UserID) {
			restFail(c, 1, "账号已被封禁")
			return
		}
		var user models.User
		if err := database.DB.First(&user, dc.UserID).Error; err != nil {
			restFail(c, 1, "用户不存在")
			return
		}
		// 签发一次性 code，SDK 用 /api/v1/oauth/userinfo 换取用户信息
		info := &providers.UserInfo{
			OpenID:   fmt.Sprintf("uid_%d", user.ID),
			Nickname: user.Nickname,
			Avatar:   user.Avatar,
			Email:    user.Email,
		}
		codeRec, err := services.IssueLoginCode(app.AppID, "device", "device_code", info, c.ClientIP())
		if err != nil {
			restFail(c, 1, "签发登录码失败")
			return
		}
		_ = services.RecordLogin(app.ID, app.Name, models.LoginRecord{
			Username:  user.Username,
			Nickname:  user.Nickname,
			Avatar:    user.Avatar,
			Platform:  "device_code",
			IP:        c.ClientIP(),
			UserAgent: c.Request.UserAgent(),
			Status:    1,
		})
		restOK(c, gin.H{
			"status": "ok",
			"code":   codeRec.Code,
			"type":   "device",
			"sign":   services.ComputeSign(map[string]string{"type": "device", "code": codeRec.Code}, app.AppKey),
		})
	}
}
