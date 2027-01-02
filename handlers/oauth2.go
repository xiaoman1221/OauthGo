package handlers

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/providers"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

// oauth2SecretEqual 恒定时间比较 client_secret / appkey，避免时序侧信道
func oauth2SecretEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// oauth2AuthParam 读取授权端点参数：合并 query 与 POST 表单，并兼容非标准参数名。
// 部分接入方（如 WPS 企业 SSO）用 redirect_url / app_id 而非标准 redirect_uri / client_id，
// 只认标准名会直接以「缺少 client_id 或 redirect_uri」拒绝。
// names 按优先级排列，返回首个非空值。
func oauth2AuthParam(c *gin.Context, names ...string) string {
	_ = c.Request.ParseForm() // 幂等：把 POST 表单并入 c.Request.Form，GET 则仅解析 query
	for _, n := range names {
		if v := c.Request.Form.Get(n); v != "" {
			return v
		}
	}
	return ""
}

// ---------- 授权端点 ----------

// AuthorizeOAuth2 标准 OAuth2 / OIDC 授权端点（authorization code flow）
//
//	GET/POST /api/oauth2/authorize?response_type=code&client_id={appid}&redirect_uri=...&scope=openid&state=...
//
// 可选：type={渠道} 直接发起第三方渠道授权；不传则返回渠道选择页。
// 支持 PKCE（code_challenge + code_challenge_method=S256|plain，可选）。
// client_id / redirect_uri 兼容 appid、redirect_url 等非标准命名（见 oauth2AuthParam）。
func AuthorizeOAuth2(c *gin.Context) {
	responseType := oauth2AuthParam(c, "response_type")
	clientID := oauth2AuthParam(c, "client_id", "appid", "app_id")
	redirectURI := oauth2AuthParam(c, "redirect_uri", "redirect_url", "redirectUrl", "redirectUri", "callback_url")
	scope := oauth2AuthParam(c, "scope")
	state := oauth2AuthParam(c, "state")
	nonce := oauth2AuthParam(c, "nonce")
	challenge := oauth2AuthParam(c, "code_challenge")
	challengeMethod := oauth2AuthParam(c, "code_challenge_method")

	if responseType == "" {
		responseType = "code"
	}
	if responseType != "code" {
		oauth2ErrorHTML(c, http.StatusBadRequest, "unsupported_response_type", "仅支持 response_type=code")
		return
	}
	if clientID == "" || redirectURI == "" {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "缺少 client_id 或 redirect_uri")
		return
	}
	if scope == "" {
		scope = "openid profile"
	}

	app, err := services.GetAppByID(clientID)
	if err != nil {
		oauth2ErrorHTML(c, http.StatusBadRequest, "unauthorized_client", "应用不存在或已禁用")
		return
	}
	if app.Mode != services.ModeOAuth2 && app.Mode != services.ModeCompat {
		oauth2ErrorHTML(c, http.StatusBadRequest, "unauthorized_client", "该应用未开启 OAuth2/OIDC 协议")
		return
	}
	if !services.ValidOAuthRedirectURI(app, redirectURI) {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "redirect_uri 不在应用回调白名单内")
		return
	}

	// 原生平台（iOS / Android / HarmonyOS / PC）使用自定义 scheme 回跳时必须携带 PKCE
	// （RFC 8252 §8.1）：授权码即使被拦截，缺少 verifier 也无法兑换令牌。
	schemeRedirect := services.IsSchemeRedirectURI(redirectURI)
	if schemeRedirect && !services.AppSupportsScheme(app) {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "该应用平台不支持 scheme 回跳，请使用 http(s) 回调地址")
		return
	}
	if schemeRedirect && challenge == "" {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "原生应用 scheme 回跳必须携带 PKCE（code_challenge）")
		return
	}

	// response_mode：仅支持默认的 query
	if rm := oauth2AuthParam(c, "response_mode"); rm != "" && rm != "query" {
		oauth2ErrorRedirect(c, redirectURI, state, "unsupported_response_mode", "仅支持 response_mode=query")
		return
	}
	// prompt=none：本平台授权采用「每次一键确认」，无静默发码，一律返回 login_required（OIDC Core §3.1.2.1）
	prompt := oauth2AuthParam(c, "prompt")
	if strings.Contains(prompt, "none") {
		oauth2ErrorRedirect(c, redirectURI, state, "login_required", "无法静默授权，需要用户登录")
		return
	}
	// prompt=login：忽略已有登录会话，强制展示登录表单（用于「切换账号」）
	forceLogin := strings.Contains(prompt, "login")

	// 校验 PKCE 参数
	if challenge != "" {
		switch challengeMethod {
		case "", "S256", "plain":
		default:
			oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "不支持的 code_challenge_method: "+challengeMethod)
			return
		}
		if challengeMethod == "" {
			challengeMethod = "plain"
		}
	} else if challengeMethod != "" {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "缺少 code_challenge")
		return
	}

	providerName := strings.TrimSpace(oauth2AuthParam(c, "type"))
	if providerName != "" {
		resolved, ok := services.ResolveType(providerName, app.Mode)
		if !ok || !services.AppSupportsType(app, resolved) {
			oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "该应用未开启此登录类型: "+providerName)
			return
		}
		providerName = resolved
	}

	ctx := services.OAuthCtx{
		ClientID:      app.AppID,
		RedirectURI:   redirectURI,
		Scope:         scope,
		State:         state,
		Nonce:         nonce,
		PKCEChallenge: challenge,
		PKCEMethod:    challengeMethod,
		Provider:      providerName,
	}
	ctxID := services.CreateOAuthCtx(ctx)

	// 未指定渠道 → 返回授权选择页；已有登录会话时展示「一键继续」
	var sessionUser *models.User
	var otherAccounts []gin.H
	if !forceLogin {
		if sess := sessionFromCookie(c); sess != nil {
			var u models.User
			if err := database.DB.First(&u, sess.UserID).Error; err == nil {
				sessionUser = &u
			}
		}
		// 多账户切换（issue #1）：浏览器内保留的其他已登录账户，授权页可直接切换
		if sessionUser != nil {
			raw, _ := c.Cookie(services.AccountsCookieName)
			for _, item := range accountInfos(c, services.ParseAccountCookie(raw)) {
				if cur, _ := item["current"].(bool); !cur {
					otherAccounts = append(otherAccounts, item)
				}
			}
		}
	}
	if providerName == "" {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, oauth2ConsentPage(c, app, ctxID, sessionUser, forceLogin, otherAccounts))
		return
	}

	prov, ok := loadProvider(providerName)
	if !ok {
		oauth2ErrorHTML(c, http.StatusBadRequest, "temporarily_unavailable", "登录渠道未配置或未启用")
		return
	}
	authURL := prov.GetAuthURL(ctxID)
	if authURL == "" {
		oauth2ErrorHTML(c, http.StatusBadRequest, "temporarily_unavailable", "该渠道不支持网页跳转授权")
		return
	}
	c.Redirect(http.StatusFound, authURL)
}

// oauth2ConsentPage 生成 OAuth2 授权选择页 HTML。
// 除列出应用启用的第三方渠道外，还提供「平台账号登录」（密码 / Passkey），
// 使本平台可作为 IDP / CAS：平台账号登录成功后即签发 OIDC 授权码回跳目标站点。
// sessionUser 非空表示浏览器已有登录会话：直接展示「一键继续」+ 账号切换入口；
// otherAccounts 为浏览器内保留的其他可切换账户（多账户模式，切换后刷新本页）。
func oauth2ConsentPage(c *gin.Context, app *models.App, ctxID string, sessionUser *models.User, forceLogin bool, otherAccounts []gin.H) string {
	// 用 ParseForm 后的合并参数（GET query 或 POST 表单）重放本次授权请求，
	// 保证 POST /authorize 进入授权页后，渠道链接仍带着完整参数
	base := c.Request.URL.Path + "?" + c.Request.Form.Encode()
	switchURL := base + "&prompt=login"

	var types []string
	_ = json.Unmarshal([]byte(app.Types), &types)

	type opt struct {
		Name        string
		DisplayName string
	}
	var opts []opt
	for _, t := range types {
		resolved, ok := services.ResolveType(t, app.Mode)
		if !ok {
			continue
		}
		meta, ok := providers.FindMeta(resolved)
		if !ok {
			continue
		}
		if _, ok := loadProvider(resolved); !ok {
			continue
		}
		opts = append(opts, opt{Name: resolved, DisplayName: meta.DisplayName})
	}

	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>授权登录 · OauthGo</title><style>")
	b.WriteString("body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;background:#f4f4f5;color:#18181b;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;padding:20px}")
	b.WriteString(".card{background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:28px;width:100%;max-width:420px;box-shadow:0 10px 30px rgba(0,0,0,.06)}")
	b.WriteString("h1{font-size:18px;margin:0 0 4px}h2{font-size:13px;color:#71717a;font-weight:600;margin:22px 0 8px;text-transform:uppercase;letter-spacing:.05em}")
	b.WriteString(".sub{color:#71717a;font-size:13px;margin:0 0 18px}")
	b.WriteString("a.btn{display:flex;align-items:center;justify-content:center;padding:10px 14px;border:1px solid #e4e4e7;border-radius:8px;text-decoration:none;color:#18181b;font-size:14px;margin-bottom:8px;transition:background .15s}")
	b.WriteString("a.btn:hover{background:#f4f4f5}")
	// 输入框字号 16px 起：小于 16px 会触发 iOS Safari 聚焦时自动放大页面（移动端体验问题）
	b.WriteString("input{width:100%;box-sizing:border-box;padding:9px 11px;border:1px solid #d4d4d8;border-radius:8px;font-size:16px;margin-bottom:8px}")
	b.WriteString("button{width:100%;padding:10px 14px;border:none;border-radius:8px;background:#18181b;color:#fff;font-size:14px;cursor:pointer}")
	b.WriteString("button.ghost{background:#fff;color:#18181b;border:1px solid #e4e4e7;margin-top:6px}button:disabled{opacity:.5;cursor:not-allowed}")
	b.WriteString(".who{display:flex;align-items:center;gap:10px;margin-bottom:12px}.avatar{flex:0 0 38px;height:38px;border-radius:50%;background:#18181b;color:#fff;display:inline-flex;align-items:center;justify-content:center;font-size:15px;font-weight:600}.who-info{display:flex;flex-direction:column;line-height:1.4}.who-info small{color:#a1a1aa;font-size:12px}")
	b.WriteString("a.switch{display:block;text-align:center;color:#71717a;font-size:12.5px;margin-top:12px;text-decoration:none}a.switch:hover{color:#18181b}")
	b.WriteString("button.acct{display:flex;align-items:center;gap:8px;width:100%;margin-top:6px;padding:7px 10px;border:1px solid #e4e4e7;border-radius:8px;background:#fff;color:#18181b;font-size:13px;cursor:pointer;text-align:left}button.acct:hover{background:#f4f4f5}button.acct img{width:22px;height:22px;border-radius:50%;object-fit:cover}button.acct small{margin-left:auto;color:#a1a1aa;font-size:11px}")
	b.WriteString(".sep{height:1px;background:#e4e4e7;margin:22px 0 2px}")
	b.WriteString(".msg{font-size:12px;color:#dc2626;margin-top:6px;display:none}.hint{color:#a1a1aa;font-size:12px;margin-top:14px;line-height:1.7}")
	// 移动端 / 小屏适配：收紧留白，避免卡片贴边或撑满
	b.WriteString("@media (max-width:480px){body{padding:12px}.card{padding:20px}h1{font-size:17px}}")
	b.WriteString("</style></head><body><div class=\"card\"><h1>授权登录</h1>")
	b.WriteString("<p class=\"sub\">应用 <strong>" + htmlEscape(app.Name) + "</strong> 请求获取您的登录身份</p>")

	// 平台账号（IDP / CAS）：有会话 → 一键确认；无会话或 prompt=login → 登录表单
	b.WriteString("<h2>使用 OauthGo 账号</h2>")
	if sessionUser != nil {
		display := sessionUser.Nickname
		if display == "" {
			display = sessionUser.Username
		}
		initial := "U"
		if runes := []rune(display); len(runes) > 0 {
			initial = strings.ToUpper(string(runes[:1]))
		}
		b.WriteString("<div class=\"who\"><span class=\"avatar\">" + htmlEscape(initial) + "</span><div class=\"who-info\"><b>" + htmlEscape(display) + "</b><small>" + htmlEscape(sessionUser.Username) + "</small></div></div>")
		b.WriteString("<form method=\"post\" action=\"/api/oauth2/consent\"><input type=\"hidden\" name=\"ctx_id\" value=\"" + htmlEscape(ctxID) + "\"><button type=\"submit\" id=\"consentBtn\">授权并继续</button></form>")
		if !forceLogin {
			// 浏览器内保留的其他账户（多账户切换）：点击后切换会话并刷新本页
			for _, item := range otherAccounts {
				sid, _ := item["session_id"].(string)
				name, _ := item["nickname"].(string)
				if name == "" {
					name, _ = item["username"].(string)
				}
				av, _ := item["avatar"].(string)
				b.WriteString("<button class=\"acct\" type=\"button\" data-sid=\"" + htmlEscape(sid) + "\"><img src=\"" + htmlEscape(av) + "\" alt=\"\" onerror=\"this.style.display='none'\">" + htmlEscape(name) + "<small>切换到此账户</small></button>")
			}
			if len(otherAccounts) > 0 {
				b.WriteString("<script>Array.prototype.forEach.call(document.querySelectorAll('button.acct'),function(btn){btn.addEventListener('click',function(){btn.disabled=true;btn.textContent='切换中…';fetch('/api/auth/accounts/switch',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({session_id:btn.dataset.sid||btn.getAttribute('data-sid')})}).then(function(r){if(!r.ok)return r.json().then(function(j){throw new Error(j.message||'切换失败')});return r.json();}).then(function(){location.reload();}).catch(function(e){btn.textContent=e.message||'切换失败';btn.disabled=false;});});});</script>")
			}
			b.WriteString("<a class=\"switch\" href=\"" + htmlEscape(switchURL) + "\">使用其他账号登录</a>")
		}
	} else {
		b.WriteString("<form id=\"pwdForm\" method=\"post\" action=\"/api/oauth2/platform-login\">")
		b.WriteString("<input type=\"hidden\" name=\"ctx_id\" value=\"" + htmlEscape(ctxID) + "\">")
		b.WriteString("<input id=\"username\" name=\"username\" autocomplete=\"username webauthn\" placeholder=\"用户名 / 邮箱 / 手机号\" required>")
		b.WriteString("<input id=\"password\" name=\"password\" type=\"password\" autocomplete=\"current-password\" placeholder=\"密码（未设置密码可改用 Passkey）\">")
		b.WriteString("<button type=\"submit\" id=\"pwdSubmit\">登录并授权</button>")
		b.WriteString("</form>")
		b.WriteString("<button class=\"ghost\" type=\"button\" id=\"passkeyBtn\">使用 Passkey / 安全密钥</button>")
		b.WriteString("<div class=\"msg\" id=\"msg\"></div>")
	}

	// 第三方渠道
	b.WriteString("<h2>或使用第三方账号</h2>")
	if len(opts) == 0 {
		b.WriteString("<p style=\"color:#71717a;font-size:13px\">该应用未配置可用的第三方登录渠道。</p>")
	} else {
		for _, o := range opts {
			u := base
			sep := "&"
			if !strings.Contains(u, "?") {
				sep = "?"
			}
			u += sep + "type=" + url.QueryEscape(o.Name)
			b.WriteString("<a class=\"btn\" href=\"" + htmlEscape(u) + "\">通过 " + htmlEscape(o.DisplayName) + " 登录</a>")
		}
	}
	b.WriteString("<p class=\"hint\">登录后平台会向该应用返回一次性授权码（code），用于换取访问令牌。授权地址必须与此前发起时一致。</p>")
	if sessionUser == nil {
		b.WriteString("<script>")
		b.WriteString("function showMsg(s){var m=document.getElementById('msg');m.style.display='block';m.textContent=s;}")
		b.WriteString("function b64u(buf){var bytes=new Uint8Array(buf);var s='';for(var i=0;i<bytes.length;i++){s+=String.fromCharCode(bytes[i]);}return btoa(s).replace(/\\+/g,'-').replace(/\\//g,'_').replace(/=+$/g,'');}")
		b.WriteString("function b64toBytes(b64){b64=b64.replace(/\\-/g,'+').replace(/\\_/g,'/');while(b64.length%4){b64+='=';}var bin=atob(b64);var bytes=new Uint8Array(bin.length);for(var i=0;i<bin.length;i++){bytes[i]=bin.charCodeAt(i);}return bytes;}")
		b.WriteString("function credJSON(c){var r=c.response;var o={id:c.id,rawId:b64u(c.rawId),type:c.type,response:{clientDataJSON:b64u(r.clientDataJSON),attestationObject:b64u(r.attestationObject)}};if(r.getTransports){o.transports=r.getTransports();}return o;}")
		b.WriteString("document.getElementById('pwdForm').addEventListener('submit',function(){var sb=document.getElementById('pwdSubmit');sb.disabled=true;sb.textContent='登录中…';var p=document.getElementById('password').value;if(!p){showMsg('请输入密码');event.preventDefault();sb.disabled=false;sb.textContent='登录并授权';}});")
		b.WriteString("document.getElementById('passkeyBtn').addEventListener('click',function(){var btn=this;btn.disabled=true;var u=document.getElementById('username').value;if(!u){showMsg('请先在上方输入用户名');btn.disabled=false;return;}")
		b.WriteString("fetch('/api/auth/passkey/login/begin?username='+encodeURIComponent(u)).then(function(r){if(!r.ok)return r.json().then(function(j){throw new Error(j.message||'begin 失败')});return r.json();}).then(function(data){var opt=data.data.options;if(opt&&opt.publicKey){opt=opt.publicKey;}if(opt&&opt.challenge){opt.challenge=b64toBytes(opt.challenge);}if(opt&&opt.allowCredentials){for(var i=0;i<opt.allowCredentials.length;i++){opt.allowCredentials[i].id=b64toBytes(opt.allowCredentials[i].id);}}return navigator.credentials.get({publicKey:opt}).then(function(cred){")
		b.WriteString("if(!cred)throw new Error('已取消认证');var body={id:cred.id,rawId:b64u(cred.rawId),type:cred.type,response:{clientDataJSON:b64u(cred.response.clientDataJSON),authenticatorData:b64u(cred.response.authenticatorData),signature:b64u(cred.response.signature)}};if(cred.response.userHandle){body.response.userHandle=b64u(cred.response.userHandle);}")
		b.WriteString("return fetch('/api/auth/passkey/login/finish?session_id='+encodeURIComponent(data.data.session_id),{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});}).then(function(r){return r.json().then(function(j){if(!r.ok)throw new Error(j.message||'finish 失败');return j.data;});});}).then(function(data){")
		b.WriteString("var f=document.createElement('form');f.method='post';f.action='/api/oauth2/platform-login';function add(n,v){var i=document.createElement('input');i.type='hidden';i.name=n;i.value=v;f.appendChild(i);}add('ctx_id','" + htmlEscape(ctxID) + "');add('token',data.token);document.body.appendChild(f);f.submit();}).catch(function(e){showMsg(e.message||'Passkey 登录失败');btn.disabled=false;});});")
		b.WriteString("</script>")
	}
	b.WriteString("</div></body></html>")
	return b.String()
}

// htmlEscape HTML 转义
func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&#39;")
	return r.Replace(s)
}

// oauth2ErrorHTML 在 redirect_uri 不可信时输出错误页
func oauth2ErrorHTML(c *gin.Context, status int, code, desc string) {
	c.Set("audit_message", desc)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(status, "<!DOCTYPE html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><title>授权失败</title></head><body style=\"font-family:system-ui;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f4f4f5;color:#18181b\"><div style=\"background:#fff;border:1px solid #e4e4e7;border-radius:12px;padding:32px;max-width:420px\"><h1 style=\"font-size:18px;margin:0 0 8px\">授权失败 ("+htmlEscape(code)+")</h1><p style=\"color:#71717a;font-size:14px;margin:0\">"+htmlEscape(desc)+"</p></div></body></html>")
}

// oauth2ErrorRedirect 在 redirect_uri 可信时按 RFC 6749 以 query 参数回传错误
func oauth2ErrorRedirect(c *gin.Context, redirectURI, state, code, desc string) {
	c.Set("audit_message", desc)
	params := map[string]string{"error": code}
	if desc != "" {
		params["error_description"] = desc
	}
	if state != "" {
		params["state"] = state
	}
	c.Redirect(http.StatusFound, buildRedirectURL(redirectURI, params))
}

// ---------- 渠道授权回调 ----------

// handleOAuthCallback OAuth2/OIDC 授权回调：渠道授权完成后签发一次性授权码并跳回目标站点
func handleOAuthCallback(c *gin.Context, ctx services.OAuthCtx, providerName, providerCode string) {
	redirectErr := func(desc string) {
		oauth2ErrorRedirect(c, ctx.RedirectURI, ctx.State, "access_denied", desc)
	}
	if providerName != ctx.Provider {
		redirectErr("回调渠道与授权请求不一致")
		return
	}
	prov, ok := loadProvider(providerName)
	if !ok {
		redirectErr("登录渠道未配置或未启用")
		return
	}
	info, err := prov.GetUserInfo(providerCode)
	if err != nil {
		redirectErr("获取用户信息失败")
		return
	}
	user, err := bindProviderUser(providerName, info)
	if err != nil {
		redirectErr("登录失败：" + err.Error())
		return
	}
	if services.IsUserBanned(user.ID) {
		redirectErr("账号已被封禁")
		return
	}
	// 记录登录日志（记录到应用名下，供应用归属者在「登录管理」查看）
	appID, appName := uint(0), ""
	if appRec, appErr := services.GetAppByID(ctx.ClientID); appErr == nil {
		appID, appName = appRec.ID, appRec.Name
	}
	_ = services.RecordLogin(appID, appName, models.LoginRecord{
		OpenID:    info.OpenID,
		UnionID:   info.UnionID,
		Nickname:  info.Nickname,
		Avatar:    info.Avatar,
		Platform:  providerName,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    1,
	})

	code := models.OAuthCode{
		Code:          strings.ToUpper(utils.RandomString(32)),
		ClientID:      ctx.ClientID,
		UserID:        user.ID,
		Scope:         ctx.Scope,
		RedirectURI:   ctx.RedirectURI,
		Nonce:         ctx.Nonce,
		PKCEChallenge: ctx.PKCEChallenge,
		PKCEMethod:    ctx.PKCEMethod,
		ExpiresAt:     time.Now().Add(services.OAuthCodeTTL),
	}
	if err := database.DB.Create(&code).Error; err != nil {
		redirectErr("签发授权码失败")
		return
	}

	params := map[string]string{"code": code.Code}
	if ctx.State != "" {
		params["state"] = ctx.State
	}
	c.Redirect(http.StatusFound, buildRedirectURL(ctx.RedirectURI, params))
}

// ---------- Token 端点 ----------

// TokenOAuth2 标准 OAuth2 Token 端点（RFC 6749 §3.2）
// 支持 grant_type=authorization_code / refresh_token / urn:ietf:params:oauth:grant-type:device_code（RFC 8628）；
// 参数可位于 POST 表单或 GET query（国内平台常用 GET）。
func TokenOAuth2(c *gin.Context) {
	if err := c.Request.ParseForm(); err != nil {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_request", "无法解析请求体")
		return
	}
	clientID, clientSecret, ok := oauth2ClientCredentials(c)
	if !ok {
		oauth2TokenAuthFailLog(c, "缺少客户端凭据")
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_client", "客户端认证失败")
		return
	}
	app, err := services.GetAppByID(clientID)
	if err != nil {
		oauth2TokenAuthFailLog(c, "client_id 未匹配到应用")
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_client", "客户端认证失败")
		return
	}
	// 公共客户端（原生 SDK，不内嵌 client_secret）：仅允许「原生平台 + scheme 回跳 + PKCE」
	// 的授权码兑换。scheme 落点只能回到本 App，且 PKCE 保证授权码无法被他人兑换。
	if clientSecret == "" {
		grantType := c.Request.Form.Get("grant_type")
		ru := oauth2AuthParam(c, "redirect_uri", "redirect_url", "redirectUrl", "redirectUri", "callback_url")
		publicOK := grantType == "authorization_code" &&
			services.IsSchemeRedirectURI(ru) && services.AppSupportsScheme(app)
		if !publicOK {
			oauth2TokenAuthFailLog(c, "公共客户端未授权该 grant_type")
			oauth2TokenError(c, http.StatusUnauthorized, "invalid_client", "客户端认证失败（原生应用请使用 scheme 回跳 + PKCE）")
			return
		}
	} else if !oauth2SecretEqual(app.AppKey, clientSecret) {
		oauth2TokenAuthFailLog(c, "client_secret 不匹配")
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_client", "客户端认证失败")
		return
	}
	if app.Mode != services.ModeOAuth2 && app.Mode != services.ModeCompat {
		oauth2TokenError(c, http.StatusForbidden, "unauthorized_client", "该应用未开启 OAuth2/OIDC 协议")
		return
	}

	grantType := c.Request.Form.Get("grant_type")
	switch grantType {
	case "authorization_code":
		oauth2TokenByCode(c, app)
	case "refresh_token":
		oauth2TokenByRefresh(c, app)
	case "urn:ietf:params:oauth:grant-type:device_code":
		oauth2TokenByDevice(c, app)
	default:
		oauth2TokenError(c, http.StatusBadRequest, "unsupported_grant_type", "不支持的 grant_type")
	}
}

// oauth2ClientCredentials 从 Authorization Basic 或表单提取 client_id / client_secret
func oauth2ClientCredentials(c *gin.Context) (string, string, bool) {
	auth := c.GetHeader("Authorization")
	if strings.HasPrefix(auth, "Basic ") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "Basic "))
		if err == nil {
			parts := strings.SplitN(string(raw), ":", 2)
			if len(parts) == 2 && parts[0] != "" {
				// RFC 6749 §2.3.1：Basic 凭据的 id / secret 先按 application/x-www-form-urlencoded 编码再放入
				return formURLDecode(parts[0]), formURLDecode(parts[1]), true
			}
		}
		return "", "", false
	}
	// 兼容非标准命名：本平台文档中 appid = client_id、appkey = client_secret，
	// 部分接入方（国内平台）直接按这套命名传参；client_id / client_secret 优先。
	id := oauth2AuthParam(c, "client_id", "appid", "app_id")
	secret := oauth2AuthParam(c, "client_secret", "appkey", "app_key", "app_secret")
	if id == "" {
		return "", "", false
	}
	return id, secret, true
}

// oauth2TokenAuthFailLog 记录 token 端点客户端认证失败的上下文，便于定位接入方参数差异
// （参数名不同、密钥为空/不匹配、改用 GET 等）。只记录参数名与 client_id（公开标识），
// 不记录任何密钥值。
func oauth2TokenAuthFailLog(c *gin.Context, reason string) {
	names := make([]string, 0, len(c.Request.Form))
	for k := range c.Request.Form {
		names = append(names, k)
	}
	sort.Strings(names)
	log.Printf("[WARN] token 端点客户端认证失败（%s）：method=%s client_id=%q 收到参数=%v 带 Authorization 头=%t ua=%q",
		reason, c.Request.Method, oauth2AuthParam(c, "client_id", "appid", "app_id"), names,
		c.GetHeader("Authorization") != "", c.Request.UserAgent())
}

// formURLDecode 按 form-urlencoded 解码；非法编码时原样返回（避免把含 % 的密钥解坏）
func formURLDecode(s string) string {
	if v, err := url.QueryUnescape(s); err == nil {
		return v
	}
	return s
}

func oauth2TokenByCode(c *gin.Context, app *models.App) {
	codeVal := c.Request.Form.Get("code")
	if codeVal == "" {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_request", "缺少 code")
		return
	}
	var code models.OAuthCode
	if err := database.DB.Where("code = ? AND client_id = ? AND used = ?", codeVal, app.AppID, false).First(&code).Error; err != nil {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "授权码无效或已使用")
		return
	}
	if time.Now().After(code.ExpiresAt) {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "授权码已过期")
		return
	}
	if ru := oauth2AuthParam(c, "redirect_uri", "redirect_url", "redirectUrl", "redirectUri", "callback_url"); ru != "" && !services.SameOAuthRedirect(ru, code.RedirectURI) {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "redirect_uri 不匹配")
		return
	}
	// PKCE 校验（可选）
	if code.PKCEChallenge != "" {
		verifier := c.Request.Form.Get("code_verifier")
		if verifier == "" {
			oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "缺少 code_verifier")
			return
		}
		if !oauth2VerifyPKCE(code.PKCEMethod, code.PKCEChallenge, verifier) {
			oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "code_verifier 校验失败")
			return
		}
	}
	// 防御纵深：授权码签发后用户可能已被封禁（封禁不吊销未兑换的 code），
	// 与 refresh 分支保持一致，禁止换取令牌
	if services.IsUserBanned(code.UserID) {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "账号已被封禁")
		return
	}
	// 原子占用：防止并发请求把同一个授权码兑换两次（校验全部通过后再占用，失败尝试不消耗 code）
	occupy := database.DB.Model(&models.OAuthCode{}).Where("id = ? AND used = ?", code.ID, false).Update("used", true)
	if occupy.Error != nil || occupy.RowsAffected == 0 {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "授权码已使用")
		return
	}
	resp, err := createOAuth2TokenResponse(database.DB, app, code.UserID, code.Scope, code.Nonce, code.RedirectURI)
	if err != nil {
		log.Printf("[ERROR] 签发 OAuth2 令牌失败: %v", err)
		oauth2TokenError(c, http.StatusInternalServerError, "server_error", "签发令牌失败")
		return
	}
	oauth2TokenOK(c, resp)
}

func oauth2VerifyPKCE(method, challenge, verifier string) bool {
	switch method {
	case "plain":
		return challenge == verifier
	case "S256":
		sum := sha256.Sum256([]byte(verifier))
		return challenge == base64.RawURLEncoding.EncodeToString(sum[:])
	default:
		return false
	}
}

func oauth2TokenByRefresh(c *gin.Context, app *models.App) {
	refresh := c.Request.Form.Get("refresh_token")
	if refresh == "" {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_request", "缺少 refresh_token")
		return
	}
	var rt models.OAuthRefreshToken
	if err := database.DB.Where("token = ? AND client_id = ?", refresh, app.AppID).First(&rt).Error; err != nil {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "refresh_token 无效")
		return
	}
	if time.Now().After(rt.ExpiresAt) {
		database.DB.Delete(&rt)
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "refresh_token 已过期")
		return
	}
	// RFC 6749 §6：刷新请求若携带 redirect_uri，必须与原始授权请求一致
	if ru := oauth2AuthParam(c, "redirect_uri", "redirect_url", "redirectUrl", "redirectUri", "callback_url"); ru != "" && rt.RedirectURI != "" {
		if !services.SameOAuthRedirect(ru, rt.RedirectURI) {
			oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "redirect_uri 不匹配")
			return
		}
	}
	// 封禁用户不允许继续刷新令牌
	if services.IsUserBanned(rt.UserID) {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "账号已被封禁")
		return
	}
	// 预热 id_token 签名密钥：EnsureOAuthSigningKey 首次调用需要写系统设置，
	// 若发生在下面的事务里，会和 SQLite 的写锁互相等待。
	if oauth2ScopeSet(rt.Scope)["openid"] {
		if _, keyErr := services.EnsureOAuthSigningKey(); keyErr != nil {
			log.Printf("[WARN] 初始化 OIDC 签名密钥失败: %v", keyErr)
		}
	}
	// 轮换：删发必须在一个事务里完成。早期版本先删旧令牌再签发，
	// 签发中途失败的用户会永久失去刷新能力（旧令牌已不可恢复）。
	var resp gin.H
	rotated := false
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		del := tx.Where("id = ?", rt.ID).Delete(&models.OAuthRefreshToken{})
		if del.Error != nil {
			return del.Error
		}
		if del.RowsAffected == 0 {
			return nil // 已被并发请求消费
		}
		rotated = true
		// refresh 签发的 id_token 不携带 nonce（nonce 仅属于原始授权请求）
		tokens, txErr := createOAuth2TokenResponse(tx, app, rt.UserID, rt.Scope, "", rt.RedirectURI)
		if txErr != nil {
			return txErr
		}
		resp = tokens
		return nil
	})
	if err != nil {
		log.Printf("[ERROR] 轮换 refresh_token 失败: %v", err)
		oauth2TokenError(c, http.StatusInternalServerError, "server_error", "签发令牌失败")
		return
	}
	if !rotated {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_grant", "refresh_token 已失效")
		return
	}
	oauth2TokenOK(c, resp)
}

// createOAuth2TokenResponse 签发 access / refresh / id_token。
// db 允许传入事务连接，保证 refresh 轮换的删除与签发是原子操作。
func createOAuth2TokenResponse(db *gorm.DB, app *models.App, userID uint, scope, nonce, redirectURI string) (gin.H, error) {
	at := models.OAuthAccessToken{
		Token:     utils.RandomString(48),
		ClientID:  app.AppID,
		UserID:    userID,
		Scope:     scope,
		ExpiresAt: time.Now().Add(services.OAuthAccessTokenTTL),
	}
	if err := db.Create(&at).Error; err != nil {
		return nil, fmt.Errorf("签发访问令牌失败: %w", err)
	}

	resp := gin.H{
		"access_token": at.Token,
		"token_type":   "Bearer",
		"expires_in":   int(services.OAuthAccessTokenTTL / time.Second),
		"scope":        scope,
	}
	// refresh_token：仅在应用开启「签发刷新令牌」时签发
	// （offline_access scope 不再绕过该开关，避免越权获得长期令牌）
	if app.EnableRefresh {
		rt := models.OAuthRefreshToken{
			Token:       utils.RandomString(48),
			ClientID:    app.AppID,
			UserID:      userID,
			Scope:       scope,
			RedirectURI: redirectURI,
			ExpiresAt:   time.Now().Add(services.OAuthRefreshTokenTTL),
		}
		if err := db.Create(&rt).Error; err != nil {
			return nil, fmt.Errorf("签发刷新令牌失败: %w", err)
		}
		resp["refresh_token"] = rt.Token
	}
	// id_token：scope 含 openid 时签发 RS256 JWT（失败不影响 access_token 的签发）
	if oauth2ScopeSet(scope)["openid"] {
		idToken, err := signOAuthIDToken(db, app.AppID, userID, nonce)
		if err != nil {
			log.Printf("[WARN] 签发 id_token 失败: %v", err)
		} else {
			resp["id_token"] = idToken
		}
	}
	return resp, nil
}

func oauth2TokenOK(c *gin.Context, data gin.H) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, data)
}

func oauth2TokenError(c *gin.Context, status int, code, desc string) {
	c.Set("audit_message", desc)
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(status, gin.H{"error": code, "error_description": desc})
}

// ---------- id_token / JWKS / Discovery ----------

// signOAuthIDToken 签发 OIDC id_token（RS256，issuer=HOST）。
// db 传事务连接时，用户信息读取与令牌写入处于同一事务。
func signOAuthIDToken(db *gorm.DB, clientID string, userID uint, nonce string) (string, error) {
	key, err := services.EnsureOAuthSigningKey()
	if err != nil {
		return "", err
	}
	var user models.User
	if err := db.First(&user, userID).Error; err != nil {
		return "", err
	}
	now := time.Now()
	claims := jwt.MapClaims{
		"iss":                services.OAuthIssuer(),
		"sub":                fmt.Sprintf("%d", user.ID),
		"aud":                clientID,
		"exp":                now.Add(time.Hour).Unix(),
		"iat":                now.Unix(),
		"auth_time":          now.Unix(),
		"name":               user.Nickname,
		"preferred_username": user.Username,
	}
	if user.Avatar != "" {
		claims["picture"] = user.Avatar
	}
	if user.Email != "" {
		claims["email"] = user.Email
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = services.OAuthKeyID
	return token.SignedString(key)
}

// OAuth2JWKS 返回平台 RSA 公钥（供第三方验证 id_token）
func OAuth2JWKS(c *gin.Context) {
	key, err := services.EnsureOAuthSigningKey()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error", "error_description": err.Error()})
		return
	}
	pub := &key.PublicKey
	c.JSON(http.StatusOK, gin.H{
		"keys": []gin.H{{
			"kty": "RSA",
			"use": "sig",
			"alg": "RS256",
			"kid": services.OAuthKeyID,
			"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString([]byte{0x01, 0x00, 0x01}),
		}},
	})
}

// OAuth2Discovery OIDC Discovery 文档（RFC 8414 / OIDC Discovery）
// 端点统一发布在 issuer（HOST）根路径下，保证 SDK 能按 issuer 自动发现。
func OAuth2Discovery(c *gin.Context) {
	iss := services.OAuthIssuer()
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                iss,
		"authorization_endpoint":                iss + "/authorize",
		"token_endpoint":                        iss + "/token",
		"userinfo_endpoint":                     iss + "/userinfo",
		"jwks_uri":                              iss + "/jwks",
		"revocation_endpoint":                   iss + "/revoke",
		"introspection_endpoint":                iss + "/introspect",
		"device_authorization_endpoint":         iss + "/device/authorize",
		"response_types_supported":              []string{"code"},
		"response_modes_supported":              []string{"query"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:device_code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256", "plain"},
		"scopes_supported":                      []string{"openid", "profile", "email", "phone", "offline_access"},
		// 只声明 /userinfo 实际会返回的 claims（平台不维护邮箱/手机号的验证状态，故不声明 *_verified）
		"claims_supported":                      []string{"sub", "name", "preferred_username", "nickname", "picture", "email", "phone", "accounts"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
	})
}

// OAuth2Userinfo 受保护资源端点（OIDC Core §5.3）：
// 按 Bearer access_token 返回用户信息，claims 依据授权 scope 过滤。
func OAuth2Userinfo(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	tokenStr := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	if tokenStr == "" || tokenStr == c.GetHeader("Authorization") {
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_token", "缺少 Bearer access_token")
		return
	}
	var at models.OAuthAccessToken
	if err := database.DB.Where("token = ?", tokenStr).First(&at).Error; err != nil {
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_token", "access_token 无效")
		return
	}
	if time.Now().After(at.ExpiresAt) {
		database.DB.Delete(&at)
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_token", "access_token 已过期")
		return
	}
	var user models.User
	if err := database.DB.First(&user, at.UserID).Error; err != nil {
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_token", "用户不存在")
		return
	}
	// 封禁用户立即失效：封禁会吊销会话与 JWT，此处补齐 OAuth2 访问令牌的封禁校验
	if services.IsUserBanned(user.ID) {
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_token", "账号已被封禁")
		return
	}

	scopeSet := oauth2ScopeSet(at.Scope)
	claims := gin.H{
		"sub":   fmt.Sprintf("%d", user.ID),
		"iss":   services.OAuthIssuer(),
		"aud":   []string{at.ClientID},
		"azp":   at.ClientID,
		"exp":   at.ExpiresAt.Unix(),
		"iat":   at.CreatedAt.Unix(),
		"scope": at.Scope,
	}
	// scope=profile：个人资料
	if scopeSet["profile"] {
		claims["name"] = user.Nickname
		claims["preferred_username"] = user.Username
		claims["nickname"] = user.Nickname
		if user.Avatar != "" {
			claims["picture"] = user.Avatar
		}
		// 附带绑定的第三方账号（本平台扩展，便于聚合场景获取 openid / unionid）
		var accounts []models.ProviderAccount
		database.DB.Where("user_id = ?", user.ID).Find(&accounts)
		if len(accounts) > 0 {
			list := make([]gin.H, 0, len(accounts))
			for _, a := range accounts {
				list = append(list, gin.H{
					"provider": a.Provider,
					"openid":   a.OpenID,
					"unionid":  a.UnionID,
					"nickname": a.Nickname,
					"avatar":   a.Avatar,
				})
			}
			claims["accounts"] = list
		}
	}
	// scope=email
	if scopeSet["email"] && user.Email != "" {
		// 平台不维护独立邮箱验证状态，故不输出 email_verified 以避免误导
		claims["email"] = user.Email
	}
	// scope=phone
	if scopeSet["phone"] && user.Phone != "" {
		claims["phone"] = user.Phone
	}
	c.JSON(http.StatusOK, claims)
}

// oauth2ScopeSet 解析空格分隔的 scope 为集合
func oauth2ScopeSet(scope string) map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Fields(scope) {
		m[s] = true
	}
	return m
}

// OAuth2Revoke 撤销 refresh_token / access_token（RFC 7009）
// 要求 client 认证；仅撤销属于该 client 的令牌（RFC 7009 §2.1 建议对不属于本 client 的令牌不执行撤销）
func OAuth2Revoke(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	if err := c.Request.ParseForm(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	clientID, clientSecret, ok := oauth2ClientCredentials(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_client", "error_description": "客户端认证失败"})
		return
	}
	app, err := services.GetAppByID(clientID)
	if err != nil || !oauth2SecretEqual(app.AppKey, clientSecret) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_client", "error_description": "客户端认证失败"})
		return
	}
	tokenStr := c.Request.Form.Get("token")
	if tokenStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "error_description": "缺少 token"})
		return
	}
	hint := c.Request.Form.Get("token_type_hint")
	if hint != "access_token" {
		database.DB.Where("token = ? AND client_id = ?", tokenStr, app.AppID).Delete(&models.OAuthRefreshToken{})
	}
	if hint != "refresh_token" {
		database.DB.Where("token = ? AND client_id = ?", tokenStr, app.AppID).Delete(&models.OAuthAccessToken{})
	}
	c.JSON(http.StatusOK, gin.H{})
}

// OAuth2Introspect 令牌内省端点（RFC 7662）
// 允许受保护资源方使用 client 凭据校验 access_token / refresh_token 是否有效。
func OAuth2Introspect(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	if err := c.Request.ParseForm(); err != nil {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_request", "无法解析请求体")
		return
	}
	clientID, clientSecret, ok := oauth2ClientCredentials(c)
	if !ok {
		oauth2TokenError(c, http.StatusUnauthorized, "invalid_client", "客户端认证失败")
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
	tokenStr := c.Request.Form.Get("token")
	if tokenStr == "" {
		oauth2TokenError(c, http.StatusBadRequest, "invalid_request", "缺少 token")
		return
	}
	_ = c.Request.Form.Get("token_type_hint")

	var user models.User
	now := time.Now()

	// RFC 7662 §2：授权服务器必须拒绝不属于该 client 的令牌查询（返回 active=false，不泄露令牌是否存在）
	var at models.OAuthAccessToken
	if err := database.DB.Where("token = ?", tokenStr).First(&at).Error; err == nil {
		if at.ClientID != app.AppID {
			oauth2TokenOK(c, gin.H{"active": false})
			return
		}
		active := !now.After(at.ExpiresAt)
		if !active {
			database.DB.Delete(&at)
		}
		if err := database.DB.First(&user, at.UserID).Error; err != nil {
			active = false
		}
		// 封禁用户的令牌对外表现为 inactive（不泄露封禁状态细节）
		if active && services.IsUserBanned(at.UserID) {
			active = false
		}
		oauth2TokenOK(c, gin.H{
			"active":     active,
			"scope":      at.Scope,
			"client_id":  at.ClientID,
			"token_type": "access_token",
			"sub":        fmt.Sprintf("%d", at.UserID),
			"exp":        at.ExpiresAt.Unix(),
			"iat":        at.CreatedAt.Unix(),
			"username":   user.Username,
		})
		return
	}

	var rt models.OAuthRefreshToken
	if err := database.DB.Where("token = ?", tokenStr).First(&rt).Error; err == nil {
		if rt.ClientID != app.AppID {
			oauth2TokenOK(c, gin.H{"active": false})
			return
		}
		active := !now.After(rt.ExpiresAt)
		if !active {
			database.DB.Delete(&rt)
		}
		if err := database.DB.First(&user, rt.UserID).Error; err != nil {
			active = false
		}
		if active && services.IsUserBanned(rt.UserID) {
			active = false
		}
		oauth2TokenOK(c, gin.H{
			"active":     active,
			"scope":      rt.Scope,
			"client_id":  rt.ClientID,
			"token_type": "refresh_token",
			"sub":        fmt.Sprintf("%d", rt.UserID),
			"exp":        rt.ExpiresAt.Unix(),
			"iat":        rt.CreatedAt.Unix(),
			"username":   user.Username,
		})
		return
	}

	oauth2TokenOK(c, gin.H{"active": false})
}

// OAuth2PlatformLogin 平台账号授权桥接（IDP / CAS 语义）：
// 使用平台账号（用户名/密码）或平台 JWT（Passkey 登录产物）换取 OAuth2/OIDC 授权码。
// POST /api/oauth2/platform-login  （application/x-www-form-urlencoded 或 JSON）
// 参数：ctx_id 必填 + (username+password) 或 token
func OAuth2PlatformLogin(c *gin.Context) {
	ctxID := strings.TrimSpace(c.Request.FormValue("ctx_id"))
	username := strings.TrimSpace(c.Request.FormValue("username"))
	password := c.Request.FormValue("password")
	tokenStr := strings.TrimSpace(c.Request.FormValue("token"))

	// JSON body 兼容
	if ctxID == "" && c.GetHeader("Content-Type") != "" && strings.Contains(c.GetHeader("Content-Type"), "application/json") {
		var body struct {
			CtxID    string `json:"ctx_id"`
			Username string `json:"username"`
			Password string `json:"password"`
			Token    string `json:"token"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			ctxID = body.CtxID
			username = strings.TrimSpace(body.Username)
			password = body.Password
			tokenStr = body.Token
		}
	}
	if ctxID == "" {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "缺少 ctx_id，请重新发起授权")
		return
	}
	ctx, ok := services.TakeOAuthCtx(ctxID)
	if !ok {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "授权会话无效或已过期，请重新发起授权")
		return
	}

	// 平台账号认证
	var user models.User
	if tokenStr != "" {
		claims, err := utils.ParseToken(tokenStr)
		if err != nil {
			oauth2ErrorHTML(c, http.StatusBadRequest, "access_denied", "登录令牌无效或已过期，请重新登录")
			return
		}
		if err := database.DB.First(&user, claims.UserID).Error; err != nil {
			oauth2ErrorHTML(c, http.StatusBadRequest, "access_denied", "用户不存在")
			return
		}
		// 与 /api/auth/* 保持一致：改密 / 改角色后旧令牌不再可用于授权
		if claims.TokenVersion != user.TokenVersion {
			oauth2ErrorHTML(c, http.StatusBadRequest, "access_denied", "登录令牌已失效，请重新登录")
			return
		}
	} else if username != "" && password != "" {
		// 授权页的平台账号登录同样是密码入口，必须与 /api/auth/login 同等级限流
		accountKey := "login:account:" + username
		if !services.AllowAttempt("login:ip:"+c.ClientIP(), loginIPLimit, loginWindow) ||
			!services.AllowAttempt(accountKey, loginAccountLimit, loginWindow) {
			oauth2ErrorHTML(c, http.StatusTooManyRequests, "temporarily_unavailable", "登录尝试过于频繁，请稍后再试")
			return
		}
		u, err := findUserByAccount(username)
		if err != nil || !utils.CheckPassword(u.Password, password) {
			// LDAP 回退：本地密码验证失败（或用户不存在）时尝试企业目录验证
			if ldapUser, ldapErr := tryLDAPLogin(c, username, password); ldapErr == nil && ldapUser != nil {
				u = ldapUser
			} else {
				oauth2ErrorHTML(c, http.StatusBadRequest, "access_denied", "用户名或密码错误")
				return
			}
		}
		services.ResetAttempts(accountKey)
		user = *u
	} else {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "缺少平台账号凭据（username/password 或 token）")
		return
	}

	// 应用仍有效
	app, err := services.GetAppByID(ctx.ClientID)
	if err != nil || (app.Mode != services.ModeOAuth2 && app.Mode != services.ModeCompat) {
		oauth2ErrorHTML(c, http.StatusBadRequest, "unauthorized_client", "应用不存在或未开启 OAuth2/OIDC 协议")
		return
	}

	// 封禁账号不允许通过授权页登录
	if services.IsUserBanned(user.ID) {
		oauth2ErrorHTML(c, http.StatusForbidden, "access_denied", "账号已被封禁")
		return
	}

	// 建立登录会话：本次在授权页登录后，后续授权免重复登录
	establishSession(c, user.ID)
	issuePlatformCodeAndRedirect(c, ctx, user, app)
}

// issuePlatformCodeAndRedirect 为平台账号签发一次性授权码并 302 回目标站点（含审计记录）
func issuePlatformCodeAndRedirect(c *gin.Context, ctx services.OAuthCtx, user models.User, app *models.App) {
	code := models.OAuthCode{
		Code:          strings.ToUpper(utils.RandomString(32)),
		ClientID:      ctx.ClientID,
		UserID:        user.ID,
		Scope:         ctx.Scope,
		RedirectURI:   ctx.RedirectURI,
		Nonce:         ctx.Nonce,
		PKCEChallenge: ctx.PKCEChallenge,
		PKCEMethod:    ctx.PKCEMethod,
		ExpiresAt:     time.Now().Add(services.OAuthCodeTTL),
	}
	if err := database.DB.Create(&code).Error; err != nil {
		oauth2ErrorHTML(c, http.StatusBadRequest, "server_error", "签发授权码失败")
		return
	}
	// 审计：平台账号授权（IDP/CAS）登录记录
	_ = services.RecordLogin(app.ID, app.Name, models.LoginRecord{
		Username:  user.Username,
		Nickname:  user.Nickname,
		Avatar:    user.Avatar,
		Platform:  "platform_account",
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    1,
	})

	params := map[string]string{"code": code.Code}
	if ctx.State != "" {
		params["state"] = ctx.State
	}
	c.Redirect(http.StatusFound, buildRedirectURL(ctx.RedirectURI, params))
}

// OAuth2Consent 已登录用户一键确认授权（会话 Cookie 即凭据；SameSite=Lax 使跨站 POST 不携带 Cookie，
// 攻击者无法借受害者会话为自己发码）。POST /api/oauth2/consent  form: ctx_id
func OAuth2Consent(c *gin.Context) {
	ctxID := strings.TrimSpace(c.Request.FormValue("ctx_id"))
	if ctxID == "" {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "缺少 ctx_id，请重新发起授权")
		return
	}
	ctx, ok := services.TakeOAuthCtx(ctxID)
	if !ok {
		oauth2ErrorHTML(c, http.StatusBadRequest, "invalid_request", "授权会话无效或已过期，请重新发起授权")
		return
	}
	sess := sessionFromCookie(c)
	if sess == nil {
		oauth2ErrorHTML(c, http.StatusBadRequest, "access_denied", "登录会话无效或已过期，请重新登录")
		return
	}
	var user models.User
	if err := database.DB.First(&user, sess.UserID).Error; err != nil {
		oauth2ErrorHTML(c, http.StatusBadRequest, "access_denied", "用户不存在")
		return
	}
	app, err := services.GetAppByID(ctx.ClientID)
	if err != nil || (app.Mode != services.ModeOAuth2 && app.Mode != services.ModeCompat) {
		oauth2ErrorHTML(c, http.StatusBadRequest, "unauthorized_client", "应用不存在或未开启 OAuth2/OIDC 协议")
		return
	}
	issuePlatformCodeAndRedirect(c, ctx, user, app)
}

// findUserByAccount 按用户名/邮箱/手机号查找平台账号
func findUserByAccount(account string) (*models.User, error) {
	var user models.User
	for _, field := range []string{"username", "email", "phone"} {
		if err := database.DB.Where(field+" = ?", account).First(&user).Error; err == nil {
			return &user, nil
		}
	}
	return nil, fmt.Errorf("账号不存在")
}
