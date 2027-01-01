package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"OauthGo/config"
	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/providers"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// PublicProviders 登录页获取已启用且应用于主站登录的渠道
func PublicProviders(c *gin.Context) {
	var list []models.Provider
	if err := database.DB.Where("enabled = ? AND main_site = ?", true, true).Order("sort asc").Find(&list).Error; err != nil {
		utils.FailInternal(c, "查询失败")
		return
	}

	result := make([]gin.H, 0, len(list))
	for _, p := range list {
		// 直连验证 / 接口直登渠道（LDAP 等）无跳转地址，不出现在第三方按钮里
		if meta, ok := providers.FindMeta(p.Name); ok && meta.NoRedirect {
			continue
		}
		result = append(result, gin.H{
			"name":         p.Name,
			"display_name": p.DisplayName,
			"category":     p.Category,
		})
	}
	utils.Success(c, result)
}

// ListProviders 渠道配置列表（管理员）
func ListProviders(c *gin.Context) {
	var list []models.Provider
	if err := database.DB.Order("sort asc").Find(&list).Error; err != nil {
		utils.FailInternal(c, "查询失败")
		return
	}
	result := make([]gin.H, 0, len(list))
	for _, p := range list {
		result = append(result, gin.H{
			"id":           p.ID,
			"name":         p.Name,
			"display_name": p.DisplayName,
			"category":     p.Category,
			"client_id":    p.ClientID,
			// 密钥不原文回传（与系统设置的敏感项遮罩保持一致）：
			// 前端只据此显示「已配置/未配置」，留空提交即表示不修改。
			"client_secret":     maskSecret(p.ClientSecret),
			"client_secret_set": p.ClientSecret != "",
			"config":            p.Config,
			"enabled":           p.Enabled,
			"main_site":         p.MainSite,
			"sort":              p.Sort,
			// 回调地址统一由 HOST 拼接，不支持自定义
			"callback_url": callbackURL(p.Name),
		})
	}
	utils.Success(c, gin.H{"list": result})
}

// maskedSecret 敏感字段在接口中的占位值（与系统设置一致）
const maskedSecret = "********"

// maskSecret 已配置的密钥只回占位符，未配置返回空串
func maskSecret(secret string) string {
	if secret == "" {
		return ""
	}
	return maskedSecret
}

// ProviderRequest 更新渠道配置请求
type ProviderRequest struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Config       string `json:"config"`
	Enabled      *bool  `json:"enabled"`
	MainSite     *bool  `json:"main_site"`
}

// UpdateProvider 更新渠道配置（管理员）
func UpdateProvider(c *gin.Context) {
	name := c.Param("name")

	var p models.Provider
	if err := database.DB.Where("name = ?", name).First(&p).Error; err != nil {
		utils.FailNotFound(c, "登录渠道不存在")
		return
	}

	var req ProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误："+err.Error())
		return
	}

	updates := map[string]interface{}{}
	if req.ClientID != "" {
		updates["client_id"] = req.ClientID
	}
	// 前端回传的占位符或空值都表示「不修改」
	if req.ClientSecret != "" && req.ClientSecret != maskedSecret {
		updates["client_secret"] = req.ClientSecret
	}
	if req.Config != "" {
		if !json.Valid([]byte(req.Config)) {
			utils.FailBadRequest(c, "扩展配置必须是合法的 JSON")
			return
		}
		updates["config"] = req.Config
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	if req.MainSite != nil {
		updates["main_site"] = *req.MainSite
	}
	if len(updates) == 0 {
		utils.FailBadRequest(c, "没有需要更新的字段")
		return
	}

	if err := database.DB.Model(&p).Updates(updates).Error; err != nil {
		utils.FailInternal(c, "保存失败")
		return
	}
	utils.SuccessMsg(c, "保存成功")
}

// OAuthLogin 发起第三方登录
// GET:  生成 state 并 302 跳转到渠道授权页
// POST: 无跳转渠道（如微信小程序），body 传入 {code: "js_code"} 直接登录
func OAuthLogin(c *gin.Context) {
	name := c.Param("provider")
	// 主站登录只允许「已启用 且 应用于主站」的渠道：
	// 否则管理员在主站关掉的渠道仍可通过直连 URL 登入控制台。
	prov, reason := providerForMainSite(name)
	if prov == nil {
		if c.Request.Method == http.MethodGet {
			// 设备审批页发起：失败回审批页（而非 /login）展示原因
			if c.Query("device") == "1" {
				deviceOAuthErrorRedirect(c, name, services.NormalizeUserCode(c.Query("user_code")), reason)
				return
			}
			// 浏览器直接访问：回到登录页给出可操作的原因，而不是把 JSON 留在地址栏
			loginStartError(c, name, reason)
			return
		}
		utils.Fail(c, http.StatusForbidden, reason)
		return
	}

	if c.Request.Method == http.MethodPost {
		var req struct {
			Code string `json:"code" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			utils.FailBadRequest(c, "缺少 code 参数")
			return
		}
		info, err := prov.GetUserInfo(req.Code)
		if err != nil {
			utils.FailInternal(c, "获取用户信息失败："+err.Error())
			return
		}
		user, err := finishLogin(c, name, info)
		if err != nil {
			utils.FailInternal(c, "登录失败："+err.Error())
			return
		}
		token, err := utils.GenerateToken(user.ID, user.Role, user.TokenVersion)
		if err != nil {
			utils.FailInternal(c, "生成令牌失败")
			return
		}
		utils.Success(c, gin.H{"token": token})
		return
	}

	state := services.NewLoginState()
	// 设备码审批页的第三方登录：device=1 + user_code，登录成功建立会话后回审批页继续确认
	if c.Query("device") == "1" {
		userCode := services.NormalizeUserCode(c.Query("user_code"))
		if _, err := services.FindPendingDeviceByUserCode(userCode); err != nil {
			c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/device", map[string]string{
				"user_code": userCode, "error": "设备码无效或已过期，请重新在应用中发起登录",
			}))
			return
		}
		state = services.CreateDeviceLoginState(userCode)
	}
	authURL := prov.GetAuthURL(state)
	if authURL == "" {
		utils.FailBadRequest(c, "该渠道不支持网页跳转登录，请调用登录接口")
		return
	}
	c.Redirect(302, authURL)
}

// fetchUserInfo 统一获取第三方用户信息。
// CAS 等渠道（ServiceTicketProvider）校验凭据时必须携带与发起时逐字节一致的
// service URL：用回调请求中的 state 重建发起时的 service（state 已编码在
// service query 中，CAS 服务器会原样回带），其余渠道直接按凭据换取。
func fetchUserInfo(c *gin.Context, prov providers.Provider, credential string) (*providers.UserInfo, error) {
	// SAML：IdP 以 HTTP-POST 回传签名响应（SAMLResponse + RelayState），验证与解析都在渠道内完成
	if sm, ok := prov.(providers.SamlResponseProvider); ok {
		return sm.ConsumeSAMLResponse(c.Request)
	}
	if sp, ok := prov.(providers.ServiceTicketProvider); ok {
		return sp.GetUserInfoWithService(credential, sp.ServiceForState(c.Request.FormValue("state")))
	}
	return prov.GetUserInfo(credential)
}

// OAuthCallback 第三方渠道回调
func OAuthCallback(c *gin.Context) {
	name := c.Param("provider")
	// 同时支持 GET query 与表单 POST（如 Apple 的 response_mode=form_post）。
	// 授权码参数名并不统一：钉钉回传 authCode、支付宝回传 auth_code、CAS 回传 ticket、
	// SAML 回传 base64 编码的 SAMLResponse，其余渠道为标准 code。
	code := c.Request.FormValue("code")
	if code == "" {
		code = c.Request.FormValue("authCode")
	}
	if code == "" {
		code = c.Request.FormValue("auth_code")
	}
	if code == "" {
		code = c.Request.FormValue("ticket")
	}
	if code == "" {
		code = c.Request.FormValue("SAMLResponse")
	}
	state := c.Request.FormValue("state")
	// SAML 绑定规范：发起时的 state 由 RelayState 原样带回
	if state == "" {
		state = c.Request.FormValue("RelayState")
	}

	// state 一次性消费后按 Kind 分派（目标站点登录 / 账号绑定 / OAuth2 授权 / 主站登录）
	data, ok := services.TakeState(state)
	if !ok {
		utils.FailBadRequest(c, "state 校验失败，请重新发起登录")
		return
	}
	switch data.Kind {
	case services.StateKindApp:
		// 回调渠道必须与会话发起的渠道一致，防止把授权码提交到错误渠道端点
		if data.App.Provider != name {
			utils.FailBadRequest(c, "回调渠道与发起登录渠道不一致")
			return
		}
		handleAppCallback(c, data.App, code)
		return
	case services.StateKindBind:
		if data.Bind.Provider != name {
			utils.FailBadRequest(c, "回调渠道与发起绑定渠道不一致")
			return
		}
		handleBindCallback(c, name, data.Bind, code)
		return
	case services.StateKindOAuth:
		handleOAuthCallback(c, data.OAuth, name, code)
		return
	case services.StateKindDevice:
		handleDeviceOAuthCallback(c, name, data.Device, code)
		return
	case services.StateKindLogin:
		// 主站登录：从发起到回跳之间管理员可能已关闭该渠道的主站开关，这里再校验一次
		if _, reason := providerForMainSite(name); reason != "" {
			loginErrorRedirect(c, name, reason)
			return
		}
	default:
		utils.FailBadRequest(c, "state 校验失败，请重新发起登录")
		return
	}

	// 渠道回传错误：用户在授权页点「拒绝」时（飞书 / Google / GitHub 等会带 error 参数）
	if errCode := c.Request.FormValue("error"); errCode != "" {
		desc := c.Request.FormValue("error_description")
		if desc == "" {
			desc = errCode
		}
		loginErrorRedirect(c, name, "第三方授权未完成："+desc, errCode)
		return
	}
	if code == "" {
		loginErrorRedirect(c, name, "未获取到授权码，请重新登录")
		return
	}

	prov, ok := loadProvider(name)
	if !ok {
		loginErrorRedirect(c, name, "登录渠道不存在或未启用")
		return
	}

	info, err := fetchUserInfo(c, prov, code)
	if err != nil {
		// 具体错误只写审计日志，页面上给用户可理解的提示
		loginErrorRedirect(c, name, "获取第三方用户信息失败，请检查渠道配置", err.Error())
		return
	}

	user, err := finishLogin(c, name, info)
	if err != nil {
		loginErrorRedirect(c, name, err.Error())
		return
	}

	// 以一次性 code 回跳前端，由前端兑换 JWT：避免平台 JWT 出现在跳转 URL（浏览器历史）中。
	// 回调页同时兼容旧的 ?token= 参数（自动适配）。
	loginCode, err := services.IssuePlatformLoginCode(user.ID)
	if err != nil {
		loginErrorRedirect(c, name, "签发登录码失败，请稍后重试", err.Error())
		return
	}

	// 记录一次成功的第三方登录（回调是 302，审计中间件默认不记录成功的读请求）
	services.RecordAudit(services.AuditEntry{
		UserID:    user.ID,
		Username:  user.Username,
		Action:    "auth.oauth.callback",
		Result:    services.AuditResultSuccess,
		Resource:  "auth",
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    http.StatusFound,
		Message:   "渠道: " + name,
	})

	c.Redirect(302, buildRedirectURL(baseHost()+"/oauth-callback", map[string]string{"code": loginCode}))
}

// deviceOAuthErrorRedirect 设备审批页第三方登录失败：回审批页（而非 /login）展示原因。
// 错误通过 error 参数显示在审批页顶部；user_code 已被 state 校验过，回显是安全的。
func deviceOAuthErrorRedirect(c *gin.Context, providerName, userCode, userMessage string, details ...string) {
	auditMessage := "device_oauth/" + providerName + ": " + userMessage
	if len(details) > 0 && details[0] != "" {
		auditMessage += " | " + details[0]
	}
	services.RecordAudit(services.AuditEntry{
		Action:    "device.oauth.callback",
		Result:    services.AuditResultFailed,
		Resource:  "device",
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    http.StatusFound,
		Message:   auditMessage,
	})
	c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/device", map[string]string{
		"user_code": userCode, "error": userMessage,
	}))
}

// handleDeviceOAuthCallback 设备码审批页的第三方登录回调：
// 获取第三方用户信息 → finishLogin 建立本地账号 → establishSession 下发会话 Cookie → 回审批页继续确认。
// 与主站登录（签发一次性 code 交前端换 JWT）不同，审批页是服务端渲染页面，直接用会话 Cookie。
func handleDeviceOAuthCallback(c *gin.Context, providerName string, session services.DeviceSession, providerCode string) {
	userCode := services.NormalizeUserCode(session.UserCode)

	// 回调渠道必须与发起渠道一致；发起时已校验 main_site 开关，回调时再校验一次（期间可能被关闭）
	if _, reason := providerForMainSite(providerName); reason != "" {
		deviceOAuthErrorRedirect(c, providerName, userCode, reason)
		return
	}
	if errCode := c.Request.FormValue("error"); errCode != "" {
		desc := c.Request.FormValue("error_description")
		if desc == "" {
			desc = errCode
		}
		deviceOAuthErrorRedirect(c, providerName, userCode, "第三方授权未完成："+desc)
		return
	}
	if providerCode == "" {
		deviceOAuthErrorRedirect(c, providerName, userCode, "未获取到授权码，请重新登录")
		return
	}
	prov, ok := loadProvider(providerName)
	if !ok {
		deviceOAuthErrorRedirect(c, providerName, userCode, "登录渠道不存在或未启用")
		return
	}
	info, err := fetchUserInfo(c, prov, providerCode)
	if err != nil {
		deviceOAuthErrorRedirect(c, providerName, userCode, "获取第三方用户信息失败，请检查渠道配置", err.Error())
		return
	}
	user, err := finishLogin(c, providerName, info)
	if err != nil {
		deviceOAuthErrorRedirect(c, providerName, userCode, err.Error())
		return
	}

	establishSession(c, user.ID)
	services.RecordAudit(services.AuditEntry{
		UserID:    user.ID,
		Username:  user.Username,
		Action:    "device.oauth.callback",
		Result:    services.AuditResultSuccess,
		Resource:  "device",
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    http.StatusFound,
		Message:   "渠道: " + providerName + "，设备码: " + userCode,
	})
	c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/device", map[string]string{"user_code": userCode}))
}

// loginStartError 发起主站第三方登录失败（渠道未启用/未开放主站等）：
// 回到登录页展示原因，避免浏览器停留在接口地址上看到一段 JSON。
func loginStartError(c *gin.Context, providerName, userMessage string) {	services.RecordAudit(services.AuditEntry{
		Action:    "auth.oauth.login",
		Result:    services.AuditResultFailed,
		Resource:  "auth",
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    http.StatusFound,
		Message:   providerName + ": " + userMessage,
	})
	c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/login", map[string]string{"error": userMessage}))
}

// loginErrorRedirect 主站第三方登录失败时回到登录页并展示原因。
//
// 早期实现直接返回 500 JSON：浏览器会停在渠道回调地址上（表现为「登录后不跳转」），
// 而用户刷新时 state 已被消费，只会看到「state 校验失败」。改成 302 回 /login?error=，
// 既能让用户看到可读的失败原因，也避免把错误页留在回调地址上。
//
// 详细原因（可能包含渠道接口返回）只写审计日志，不放到 URL 里。
func loginErrorRedirect(c *gin.Context, providerName, userMessage string, details ...string) {
	auditMessage := providerName + ": " + userMessage
	if len(details) > 0 && details[0] != "" {
		auditMessage += " | " + details[0]
	}
	services.RecordAudit(services.AuditEntry{
		Action:    "auth.oauth.callback",
		Result:    services.AuditResultFailed,
		Resource:  "auth",
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    http.StatusFound,
		Message:   auditMessage,
	})
	c.Redirect(http.StatusFound, buildRedirectURL(baseHost()+"/login", map[string]string{"error": userMessage}))
}

// handleAppCallback 目标站点登录回调：签发授权码并跳回目标站点
func handleAppCallback(c *gin.Context, session services.AppSession, providerCode string) {
	prov, ok := loadProvider(session.Provider)
	redirectTarget := func(params map[string]string) {
		c.Redirect(302, buildRedirectURL(session.RedirectURI, params))
	}

	if !ok {
		redirectTarget(map[string]string{"code": "0", "msg": "登录渠道未配置或未启用"})
		return
	}

	info, err := fetchUserInfo(c, prov, providerCode)
	if err != nil {
		redirectTarget(map[string]string{"type": session.Type, "code": "0", "msg": "获取用户信息失败"})
		return
	}

	app, err := services.GetAppByID(session.AppID)
	if err != nil {
		redirectTarget(map[string]string{"type": session.Type, "code": "0", "msg": err.Error()})
		return
	}

	record, err := services.IssueLoginCode(session.AppID, session.Type, session.Provider, info, c.ClientIP())
	if err != nil {
		redirectTarget(map[string]string{"type": session.Type, "code": "0", "msg": "签发授权码失败"})
		return
	}

	displayName := app.Name
	_ = services.RecordLogin(app.ID, displayName, models.LoginRecord{
		OpenID:   info.OpenID,
		UnionID:  info.UnionID,
		Nickname: info.Nickname,
		Avatar:   info.Avatar,
		// platform 统一记录 provider 名（session.Type 只是接入方使用的彩虹类型名，
		// 两种值混在同一列会让 act=query 的过滤语义变得含糊）
		Platform:  session.Provider,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    1,
	})

	params := map[string]string{
		"type": session.Type,
		"code": record.Code,
	}
	// 附带服务端签名，便于目标站点服务端二次校验
	params["sign"] = services.ComputeSign(params, app.AppKey)
	redirectTarget(params)
}

// handleBindCallback 用户中心绑定回调：获取第三方信息并绑定到当前用户后跳回前端
func handleBindCallback(c *gin.Context, providerName string, session services.BindSession, providerCode string) {
	redirect := func(params map[string]string) {
		c.Redirect(302, buildRedirectURL(baseHost()+"/user-center", params))
	}

	prov, ok := loadProvider(providerName)
	if !ok {
		redirect(map[string]string{"bind": "fail", "msg": "登录渠道未配置或未启用"})
		return
	}

	info, err := fetchUserInfo(c, prov, providerCode)
	if err != nil {
		redirect(map[string]string{"bind": "fail", "msg": "获取用户信息失败"})
		return
	}

	if err := services.BindProviderAccount(session.UserID, providerName, info); err != nil {
		redirect(map[string]string{"bind": "fail", "msg": err.Error()})
		return
	}
	redirect(map[string]string{"bind": "success", "provider": providerName})
}

// finishLogin 绑定第三方账号与本地用户并记录登录日志。
// 返回用户，由调用方决定签发 JWT（JSON 响应）或一次性登录码（URL 回跳）。
func finishLogin(c *gin.Context, providerName string, info *providers.UserInfo) (*models.User, error) {
	user, err := bindProviderUser(providerName, info)
	if err != nil {
		return nil, err
	}
	if services.IsUserBanned(user.ID) {
		return nil, errors.New("账号已被封禁")
	}

	// 用户中心直登不经过 App，App 名留空（展示为 NULL）
	_ = services.RecordLogin(0, "", models.LoginRecord{
		OpenID:    info.OpenID,
		UnionID:   info.UnionID,
		Nickname:  info.Nickname,
		Avatar:    info.Avatar,
		Platform:  providerName,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    1,
	})
	return user, nil
}

// bindProviderUser 按第三方 openid 查找或创建本地用户
func bindProviderUser(providerName string, info *providers.UserInfo) (*models.User, error) {
	// 需要至少一个标识
	if info.OpenID == "" && info.UnionID == "" {
		return nil, errors.New("未获取到第三方用户唯一标识")
	}

	var account models.ProviderAccount
	// 优先按 union_id 查找（若可用），保证同一用户跨应用一致
	if info.UnionID != "" {
		if err := database.DB.Where("provider = ? AND union_id = ?", providerName, info.UnionID).First(&account).Error; err == nil {
			var user models.User
			if err := database.DB.First(&user, account.UserID).Error; err != nil {
				return nil, err
			}
			updates := map[string]interface{}{
				"nickname": info.Nickname,
				"avatar":   info.Avatar,
				"email":    info.Email,
			}
			if info.OpenID != "" {
				updates["open_id"] = info.OpenID
			}
			database.DB.Model(&account).Updates(updates)
			return &user, nil
		}
	}

	// 回退按 open_id 查找
	if info.OpenID != "" {
		if err := database.DB.Where("provider = ? AND open_id = ?", providerName, info.OpenID).First(&account).Error; err == nil {
			var user models.User
			if err := database.DB.First(&user, account.UserID).Error; err != nil {
				return nil, err
			}
			updates := map[string]interface{}{
				"nickname": info.Nickname,
				"avatar":   info.Avatar,
				"email":    info.Email,
			}
			if info.UnionID != "" {
				updates["union_id"] = info.UnionID
			}
			database.DB.Model(&account).Updates(updates)
			return &user, nil
		}
	}

	// 新用户：生成随机密码（无法通过密码登录），绑定渠道账号
	password := utils.RandomString(32)
	hash, err := utils.HashPassword(password)
	if err != nil {
		return nil, err
	}

	ident := info.OpenID
	if ident == "" {
		ident = info.UnionID
	}
	username := fmt.Sprintf("%s_%s", providerName, shortHash(ident))
	user := models.User{
		Username:    username,
		Nickname:    info.Nickname,
		Avatar:      info.Avatar,
		Password:    hash,
		PasswordSet: false,
		Role:        "user",
		Email:       info.Email,
	}
	if err := database.DB.Create(&user).Error; err != nil {
		return nil, err
	}

	account = models.ProviderAccount{
		UserID:   user.ID,
		Provider: providerName,
		OpenID:   info.OpenID,
		UnionID:  info.UnionID,
		Nickname: info.Nickname,
		Avatar:   info.Avatar,
		Email:    info.Email,
	}
	if err := database.DB.Create(&account).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// callbackURL 返回渠道回调地址（统一由 HOST 拼接，不支持自定义）
func callbackURL(name string) string {
	return baseHost() + "/api/oauth/" + name + "/callback"
}

// providerForMainSite 加载主站（控制台）登录渠道，并返回不可用时的具体原因。
// 主站登录要求「渠道已启用」且「应用于主站登录」；目标站点登录、账号绑定走 loadProvider，
// 不受 main_site 影响。
func providerForMainSite(name string) (providers.Provider, string) {
	var p models.Provider
	if err := database.DB.Where("name = ?", name).First(&p).Error; err != nil {
		return nil, "登录渠道不存在：" + name
	}
	if !p.Enabled {
		return nil, "登录渠道「" + p.DisplayName + "」已禁用，请先在「登录渠道」页面启用"
	}
	if !p.MainSite {
		return nil, "登录渠道「" + p.DisplayName + "」未开启「应用于主站登录」，无法用于控制台登录"
	}
	prov, ok := loadProvider(name)
	if !ok {
		return nil, "登录渠道「" + p.DisplayName + "」配置不完整或不可用"
	}
	return prov, ""
}

// loadProvider 从数据库加载渠道配置并构建适配器
func loadProvider(name string) (providers.Provider, bool) {
	var p models.Provider
	if err := database.DB.Where("name = ?", name).First(&p).Error; err != nil || !p.Enabled {
		return nil, false
	}

	p.RedirectURL = callbackURL(name)

	var extra map[string]interface{}
	_ = json.Unmarshal([]byte(p.Config), &extra)

	cfg := providers.Config{
		ClientID:     p.ClientID,
		ClientSecret: p.ClientSecret,
		RedirectURL:  p.RedirectURL,
		Extra:        extra,
		// 代理需同时满足：系统设置「启用 SOCKS5 代理」+ 渠道扩展配置「使用代理」
		UseProxy: extraBool(extra, "use_proxy") && services.GetBoolSetting("proxy_enabled", false),
		Proxy: providers.ProxyConfig{
			Address:  services.GetSetting("proxy_addr", ""),
			Username: services.GetSetting("proxy_username", ""),
			Password: services.GetSetting("proxy_password", ""),
		},
	}
	// SAML 渠道注入全局证书（私钥签发 AuthnRequest、证书随 SP metadata 发布）
	if name == samlChannelName {
		cfg.SAMLKeyPEM = services.SAMLKeyPEM()
		cfg.SAMLCertPEM = services.SAMLCertPEM()
	}
	prov, err := providers.New(name, cfg)
	if err != nil {
		return nil, false
	}
	return prov, true
}

// extraBool 读取扩展配置中的布尔值
func extraBool(extra map[string]interface{}, key string) bool {
	if extra == nil {
		return false
	}
	switch v := extra[key].(type) {
	case bool:
		return v
	case string:
		b, err := strconv.ParseBool(v)
		return err == nil && b
	}
	return false
}

// TestProvider 测试渠道配置（管理员）：校验必填项并尝试构建授权地址
func TestProvider(c *gin.Context) {
	name := c.Param("name")

	meta, ok := providers.FindMeta(name)
	if !ok {
		utils.FailNotFound(c, "不支持的登录渠道")
		return
	}

	var p models.Provider
	if err := database.DB.Where("name = ?", name).First(&p).Error; err != nil {
		utils.FailNotFound(c, "登录渠道不存在")
		return
	}

	var req struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		Config       string `json:"config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误："+err.Error())
		return
	}

	clientID := req.ClientID
	if clientID == "" {
		clientID = p.ClientID
	}
	clientSecret := req.ClientSecret
	if clientSecret == "" || clientSecret == maskedSecret {
		clientSecret = p.ClientSecret
	}
	configJSON := req.Config
	if configJSON == "" {
		configJSON = p.Config
	}

	if clientID == "" {
		utils.FailBadRequest(c, fmt.Sprintf("请先填写「%s」的 %s", meta.DisplayName, meta.IDLabel))
		return
	}

	var extra map[string]interface{}
	_ = json.Unmarshal([]byte(configJSON), &extra)

	// 各渠道必填扩展字段校验
	switch name {
	case "alipay":
		if strings.TrimSpace(providers.Config{Extra: extra}.ExtraString("app_private_key")) == "" {
			utils.FailBadRequest(c, "支付宝渠道必须填写「应用私钥」")
			return
		}
	case "wecom":
		if strings.TrimSpace(providers.Config{Extra: extra}.ExtraString("agent_id")) == "" {
			utils.FailBadRequest(c, "企业微信渠道必须填写「AgentId」")
			return
		}
	case "apple":
		if strings.TrimSpace(providers.Config{Extra: extra}.ExtraString("team_id")) == "" {
			utils.FailBadRequest(c, "Apple 渠道必须填写「Team ID」")
			return
		}
		if strings.TrimSpace(providers.Config{Extra: extra}.ExtraString("key_id")) == "" {
			utils.FailBadRequest(c, "Apple 渠道必须填写「Key ID」")
			return
		}
		if strings.TrimSpace(providers.Config{Extra: extra}.ExtraString("client_secret_key")) == "" {
			utils.FailBadRequest(c, "Apple 渠道必须填写「私钥（.p8）」")
			return
		}
	}

	prov, err := providers.New(name, providers.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  callbackURL(name),
		Extra:        extra,
		// 与 loadProvider 一致：代理需系统设置与渠道配置同时开启
		UseProxy: extraBool(extra, "use_proxy") && services.GetBoolSetting("proxy_enabled", false),
		Proxy: providers.ProxyConfig{
			Address:  services.GetSetting("proxy_addr", ""),
			Username: services.GetSetting("proxy_username", ""),
			Password: services.GetSetting("proxy_password", ""),
		},
	})
	if err != nil {
		utils.FailBadRequest(c, "渠道配置错误："+err.Error())
		return
	}

	// 通用 OAuth2/OIDC 渠道：校验端点配置并实际触发一次 discovery 拉取
	if name == providers.OAuth2ChannelName {
		if v, ok := prov.(interface{ Validate() error }); ok {
			if err := v.Validate(); err != nil {
				utils.FailBadRequest(c, "渠道配置错误："+err.Error())
				return
			}
		}
	}
	// LDAP 渠道：实际连接目录服务器验证配置（地址可达 / 服务账号可绑定 / Base DN 有效）
	if name == ldapProviderName {
		if v, ok := prov.(interface{ Validate() error }); ok {
			if err := v.Validate(); err != nil {
				utils.FailBadRequest(c, "LDAP 配置错误："+err.Error())
				return
			}
		}
	}
	// SAML 渠道：实际拉取/解析 IdP Metadata 并生成 SP metadata（证书与端点有效性）
	if name == samlChannelName {
		if v, ok := prov.(providers.SamlMetadataProvider); ok {
			if _, err := v.SamlMetadata(); err != nil {
				utils.FailBadRequest(c, "SAML 配置错误："+err.Error())
				return
			}
		}
	}
	// 测试用的 state 不落内存污染正式流程？——GetAuthURL 会往 samlRequestStore 写一项，
	// 有 10 分钟 TTL 且 key 为一次性随机 state，可安全忽略
	authURL := prov.GetAuthURL(services.NewLoginState())
	if authURL == "" {
		utils.Success(c, gin.H{"message": "配置有效（该渠道无需网页跳转，前端直接传 code 登录）"})
		return
	}
	utils.Success(c, gin.H{"message": "配置有效，授权地址可正常生成", "auth_url": authURL})
}

// buildRedirectURL 拼接跳转地址，query 参数排序保证顺序稳定。
// 目标站点的 redirect_uri 可能已经携带 query 串（如 moeupcloud.com 配的
// ?juhe=1），此时新参数应当追加在已有 query 之后并用 & 分隔，
// 否则会把 URL 拼成两个 ?。
func buildRedirectURL(base string, params map[string]string) string {
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	encoded := q.Encode()
	if encoded == "" {
		return base
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + encoded
}

// baseHost 返回前端站点地址（配置的 HOST）
func baseHost() string {
	host := strings.TrimSuffix(config.AppConfig.Host, "/")
	if host == "" {
		return "http://localhost:8080"
	}
	return host
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}
