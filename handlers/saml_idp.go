package handlers

import (
	"encoding/xml"
	"fmt"
	"html"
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
	"github.com/crewjam/saml"
)

// SAML IdP（对外提供 SAML 2.0 Web Browser SSO）：
//
//	GET  /saml/metadata        IdP metadata XML（SP 侧导入用）
//	GET/POST /saml/sso         SSO 端点（接收 AuthnRequest，HTTP-Redirect/POST binding）
//	POST /saml/login           SSO 登录页的账密提交（本地账密 + LDAP 回退），成功后 302 回 /saml/sso
//
// 管理端（JWT + AdminOnly）：
//
//	GET/POST/PUT/DELETE /api/saml/sps      SP 注册管理
//	POST /api/saml/sps/:id/test            IdP-initiated 测试登录
//	GET  /api/saml/cert                    证书信息（指纹/有效期）
//	POST /api/saml/cert/regenerate         轮换证书
//
// 已登录用户直接签发断言；未登录渲染本平台风格登录页（账密 + LDAP 回退），
// 遵循 crewjam SessionProvider 契约：无会话时自行完成响应并返回 nil。

const samlChannelName = "saml"

// SAMLSPMetadata 导出 SAML 渠道（SP 角色）的 metadata XML：
// 在外部 IdP（Okta / Azure AD / Keycloak 等）登记本平台时可直接填该地址或粘贴内容
func SAMLSPMetadata(c *gin.Context) {
	prov, ok := loadProvider(samlChannelName)
	if !ok {
		utils.FailBadRequest(c, "SAML 渠道未启用，请先在「登录渠道」中配置")
		return
	}
	mp, ok := prov.(providers.SamlMetadataProvider)
	if !ok {
		utils.FailBadRequest(c, "SAML 渠道不可用")
		return
	}
	data, err := mp.SamlMetadata()
	if err != nil {
		utils.FailBadRequest(c, "生成 SP metadata 失败："+err.Error())
		return
	}
	c.Header("Content-Type", "application/xml; charset=utf-8")
	_, _ = c.Writer.Write(data)
}

// SAMLIdPMetadata 导出 IdP metadata XML（SP 管理端配置时直接填本地址）
func SAMLIdPMetadata(c *gin.Context) {
	idp, err := services.BuildSAMLIdP(baseHost(), samlSessionProvider{})
	if err != nil {
		utils.Fail(c, http.StatusInternalServerError, "SAML IdP 未就绪："+err.Error())
		return
	}
	c.Header("Content-Type", "application/xml; charset=utf-8")
	data, err := xml.MarshalIndent(idp.Metadata(), "", "  ")
	if err != nil {
		utils.Fail(c, http.StatusInternalServerError, "metadata 序列化失败："+err.Error())
		return
	}
	_, _ = c.Writer.Write(data)
}

// SAMLSSO 单点登录端点（SP 发起）
func SAMLSSO(c *gin.Context) {
	idp, err := services.BuildSAMLIdP(baseHost(), samlSessionProvider{})
	if err != nil {
		utils.Fail(c, http.StatusInternalServerError, "SAML IdP 未就绪："+err.Error())
		return
	}
	idp.ServeSSO(c.Writer, c.Request)
}

// SAMLSLO 单点登出端点（SP 发起 SLO）：
// SP 发来 LogoutRequest 时销毁本平台会话，并向该会话关联的其他 SP
// 传播 LogoutRequest（crewjam front-channel 流程），最后回 LogoutResponse。
func SAMLSLO(c *gin.Context) {
	idp, err := services.BuildSAMLIdP(baseHost(), samlSessionProvider{})
	if err != nil {
		utils.Fail(c, http.StatusInternalServerError, "SAML IdP 未就绪："+err.Error())
		return
	}
	idp.ServeSLO(c.Writer, c.Request)
}

// samlSessionProvider crewjam SessionProvider 实现：把 OauthGo 会话映射为 SAML Session。
// 同时实现 SessionParticipantTracker（记录会话参与者供 SLO 传播）与
// SessionInvalidator（收到 SP 的 LogoutRequest 时销毁平台会话）。
type samlSessionProvider struct{}

func (samlSessionProvider) GetSession(w http.ResponseWriter, r *http.Request, req *saml.IdpAuthnRequest) *saml.Session {
	ck, err := r.Cookie(services.SessionCookieName)
	if err == nil && ck.Value != "" {
		if session := services.ValidateSession(ck.Value); session != nil {
			var user models.User
			if err := database.DB.First(&user, session.UserID).Error; err == nil {
				return samlSessionFor(&user, session, req)
			}
		}
	}

	// 无会话：按 crewjam 契约自行完成响应（渲染登录页，SAMLRequest 原样回传后重走 SSO）
	renderSAMLLogin(w, r, req, "")
	return nil
}

// ---------- SLO：会话参与者追踪 + 会话销毁 ----------

// AddSessionParticipant 断言签发后记录参与者（会话 × SP），供单点登出传播。
// 同一会话对同一 SP 只保留一条记录（数据库唯一索引幂等）。
func (samlSessionProvider) AddSessionParticipant(r *http.Request, session *saml.Session, participant saml.SessionParticipant) error {
	if session == nil || session.ID == "" || participant.ServiceProviderID == "" {
		return nil
	}
	var owner models.UserSession
	if err := database.DB.Where("id = ?", session.ID).First(&owner).Error; err != nil {
		return nil // 会话已失效：不记录
	}
	row := models.SAMLSessionParticipant{
		SessionID:    session.ID,
		UserID:       owner.UserID,
		EntityID:     participant.ServiceProviderID,
		NameID:       participant.NameID.Value,
		NameIDFormat: participant.NameID.Format,
		SessionIndex: participant.SessionIndex,
	}
	if err := database.DB.Where("session_id = ? AND entity_id = ?", row.SessionID, row.EntityID).
		Assign(row).FirstOrCreate(&row).Error; err != nil {
		return err
	}
	return nil
}

// SessionParticipants 返回 match 命中的全部参与者（供 SLO 传播）。
// crewjam 以 match(req.MatchesSession / 按 ID 匹配) 过滤，这里逐条构造
// saml.Session（NameID / SessionIndex 取参与者记录）交给 crewjam 判断。
func (samlSessionProvider) SessionParticipants(r *http.Request, match func(*saml.Session) bool) ([]saml.SessionParticipant, error) {
	// 仅返回平台会话仍有效的参与者（登出/过期会话不再传播）
	active := database.DB.Model(&models.UserSession{}).
		Select("id").Where("expires_at > ?", time.Now())
	var rows []models.SAMLSessionParticipant
	if err := database.DB.Where("session_id IN (?)", active).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]saml.SessionParticipant, 0, len(rows))
	for _, row := range rows {
		session := &saml.Session{
			ID:     row.SessionID,
			NameID: row.NameID,
			Index:  row.SessionIndex,
		}
		if !match(session) {
			continue
		}
		out = append(out, saml.SessionParticipant{
			ServiceProviderID: row.EntityID,
			NameID: saml.NameID{
				Value:  row.NameID,
				Format: row.NameIDFormat,
			},
			SessionIndex: row.SessionIndex,
		})
	}
	return out, nil
}

// InvalidateSession 实现 crewjam SessionInvalidator：SP 发来的 LogoutRequest
// 验证通过后销毁命中的平台会话（数据库记录 + 参与者记录 + 当前浏览器 Cookie）。
func (samlSessionProvider) InvalidateSession(w http.ResponseWriter, r *http.Request, req *saml.IdpLogoutRequest) error {
	// 找到 LogoutRequest 命中的会话参与者（NameID / SessionIndex 匹配）
	var rows []models.SAMLSessionParticipant
	if err := database.DB.Find(&rows).Error; err != nil {
		return err
	}
	matched := map[string]bool{} // sessionID -> true
	for _, row := range rows {
		session := &saml.Session{ID: row.SessionID, NameID: row.NameID, Index: row.SessionIndex}
		if req.MatchesSession(session) {
			matched[row.SessionID] = true
		}
	}
	if len(matched) == 0 {
		return nil
	}
	ids := make([]string, 0, len(matched))
	for id := range matched {
		ids = append(ids, id)
	}
	database.DB.Where("id IN (?)", ids).Delete(&models.UserSession{})
	database.DB.Where("session_id IN (?)", ids).Delete(&models.SAMLSessionParticipant{})
	// 当前浏览器命中的会话被登出时清除 Cookie
	if ck, err := r.Cookie(services.SessionCookieName); err == nil && matched[ck.Value] {
		http.SetCookie(w, &http.Cookie{
			Name:     services.SessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   services.SessionCookieSecure(),
		})
	}
	services.RecordAudit(services.AuditEntry{
		Action: "auth.saml.slo", Result: services.AuditResultSuccess,
		Resource: "saml", Method: r.Method, Path: r.URL.Path,
		IP: clientIPFrom(r), UserAgent: r.UserAgent(), Status: http.StatusOK,
		Message: fmt.Sprintf("SAML SLO 销毁 %d 个平台会话", len(matched)),
	})
	return nil
}

// samlSessionFor 把本平台用户映射为 crewjam SAML Session
func samlSessionFor(user *models.User, session *models.UserSession, req *saml.IdpAuthnRequest) *saml.Session {
	now := time.Now()
	s := &saml.Session{
		ID:         session.ID,
		CreateTime: now,
		ExpireTime: session.ExpiresAt,
		Index:      session.ID,
		NameID:     user.Username,
		UserName:   user.Username,
		UserEmail:  user.Email,
	}
	// NameID 格式取 SP 注册配置；AuthnRequest Issuer 即 entityID。
	// req.Request 为值类型：IdP-initiated 时零值，Issuer 指针为 nil
	entityID := ""
	if req.Request.Issuer != nil {
		entityID = req.Request.Issuer.Value
	}
	if entityID != "" {
		var sp models.SAMLSP
		if err := database.DB.Where("entity_id = ?", entityID).First(&sp).Error; err == nil {
			s.NameIDFormat = sp.NameIDFormat
		}
	}
	display := user.Nickname
	if display == "" {
		display = user.Username
	}
	s.UserCommonName = display
	s.UserGivenName = display
	s.Groups = []string{user.Role}

	services.RecordAudit(services.AuditEntry{
		UserID:    user.ID,
		Username:  user.Username,
		Action:    "auth.saml.sso",
		Result:    services.AuditResultSuccess,
		Resource:  "saml",
		Method:    req.HTTPRequest.Method,
		Path:      req.HTTPRequest.URL.Path,
		IP:        clientIPFrom(req.HTTPRequest),
		UserAgent: req.HTTPRequest.UserAgent(),
		Status:    http.StatusOK,
		Message:   "SAML 断言签发: " + entityID,
	})
	return s
}

// clientIPFrom 从原生请求中取客户端地址（审计用；gin 层的 TrustedProxies 已全局配置）
func clientIPFrom(r *http.Request) string {
	return strings.TrimSpace(r.RemoteAddr)
}

// renderSAMLLogin SSO 登录页（OauthGo 风格，与 OAuth2 授权页一致：账密 + LDAP 回退）
func renderSAMLLogin(w http.ResponseWriter, r *http.Request, req *saml.IdpAuthnRequest, errMsg string) {
	// SAMLRequest 可能来自 query（Redirect binding）或 form（POST binding）
	samlRequest := r.URL.Query().Get("SAMLRequest")
	if samlRequest == "" {
		samlRequest = r.PostFormValue("SAMLRequest")
	}
	relayState := r.URL.Query().Get("RelayState")
	if relayState == "" {
		relayState = r.PostFormValue("RelayState")
	}
	sigAlg := r.URL.Query().Get("SigAlg")
	if sigAlg == "" {
		sigAlg = r.PostFormValue("SigAlg")
	}
	signature := r.URL.Query().Get("Signature")
	if signature == "" {
		signature = r.PostFormValue("Signature")
	}
	spName := "外部应用"
	// req.Request 为值类型：IdP-initiated（测试登录）时零值，Issuer 为 nil，不查 SP 名称
	if req != nil && req.Request.Issuer != nil && req.Request.Issuer.Value != "" {
		var sp models.SAMLSP
		if err := database.DB.Where("entity_id = ?", req.Request.Issuer.Value).First(&sp).Error; err == nil && sp.Name != "" {
			spName = sp.Name
		}
	}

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
	b.WriteString("<h1>授权登录</h1><p class=\"sub\">应用 <strong>" + html.EscapeString(spName) + "</strong> 请求获取您的登录身份</p>")
	if errMsg != "" {
		b.WriteString("<p class=\"err\">" + html.EscapeString(errMsg) + "</p>")
	}
	// SigAlg/Signature：SP 对 AuthnRequest 做 Redirect 签名时必须原样保留，
	// 否则登录后回 SSO 会被 IdP 判定为未签名请求
	extraHidden := ""
	if sigAlg != "" {
		extraHidden += fmt.Sprintf("<input type=\"hidden\" name=\"SigAlg\" value=\"%s\">", html.EscapeString(sigAlg))
	}
	if signature != "" {
		extraHidden += fmt.Sprintf("<input type=\"hidden\" name=\"Signature\" value=\"%s\">", html.EscapeString(signature))
	}
	b.WriteString(fmt.Sprintf("<form method=\"post\" action=\"/saml/login\">"+
		"<input type=\"hidden\" name=\"SAMLRequest\" value=\"%s\">"+
		"<input type=\"hidden\" name=\"RelayState\" value=\"%s\">%s"+
		"<label>用户名</label><input name=\"username\" autocomplete=\"username\" required>"+
		"<label>密码</label><input type=\"password\" name=\"password\" autocomplete=\"current-password\" required>"+
		"<button type=\"submit\">登录并授权</button></form>", html.EscapeString(samlRequest), html.EscapeString(relayState), extraHidden))
	b.WriteString("<p class=\"foot\">OauthGo · 企业统一认证</p></div></body></html>")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// SAMLLogin SSO 登录页账密提交：本地账密验证 → LDAP 回退 → 建立会话 → 302 回 SSO 端点重放
func SAMLLogin(c *gin.Context) {
	samlRequest := c.Request.FormValue("SAMLRequest")
	relayState := c.Request.FormValue("RelayState")
	sigAlg := c.Request.FormValue("SigAlg")
	signature := c.Request.FormValue("Signature")
	back := func(msg string) {
		// 回 SSO 端点带上 error：无会话时登录页重新渲染并展示原因；
		// SAMLRequest/RelayState/SigAlg/Signature 原样保留（签名过的 AuthnRequest 不能丢签名参数）
		q := url.Values{}
		if samlRequest != "" {
			q.Set("SAMLRequest", samlRequest)
		}
		if relayState != "" {
			q.Set("RelayState", relayState)
		}
		if sigAlg != "" {
			q.Set("SigAlg", sigAlg)
		}
		if signature != "" {
			q.Set("Signature", signature)
		}
		if msg != "" {
			q.Set("error", msg)
		}
		c.Redirect(http.StatusFound, "/saml/sso?"+q.Encode())
	}
	if samlRequest == "" {
		c.String(http.StatusBadRequest, "缺少 SAMLRequest，请回到应用重新发起登录")
		return
	}

	username := strings.TrimSpace(c.Request.FormValue("username"))
	password := c.Request.FormValue("password")
	if username == "" || password == "" {
		back("请输入用户名和密码")
		return
	}
	// 与主站登录同等级限流（按 IP 与账号双维度）
	accountKey := "login:account:" + username
	if !services.AllowAttempt("login:ip:"+c.ClientIP(), loginIPLimit, loginWindow) ||
		!services.AllowAttempt(accountKey, loginAccountLimit, loginWindow) {
		back("登录尝试过于频繁，请稍后再试")
		return
	}

	u, err := findUserByAccount(username)
	if err != nil || !utils.CheckPassword(u.Password, password) {
		// LDAP 回退：本地密码验证失败（或用户不存在）时尝试企业目录验证
		if ldapUser, ldapErr := tryLDAPLogin(c, username, password); ldapErr == nil && ldapUser != nil {
			u = ldapUser
		} else {
			services.RecordSecurityEvent(c, "security.login_failed", services.AuditResultDenied, "SAML SSO 账密登录失败: "+username)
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
	// 302 回 SSO：此时已有会话，ServeSSO 直接签发断言
	back("")
}

// ---------- 管理端：SP 注册 ----------

// ListSAMLSPs 列出注册的 SAML SP
func ListSAMLSPs(c *gin.Context) {
	var sps []models.SAMLSP
	if err := database.DB.Order("id DESC").Find(&sps).Error; err != nil {
		utils.FailBadRequest(c, "查询失败")
		return
	}
	// 附加端点信息与创建人，供 SP 管理页展示
	utils.Success(c, gin.H{
		"list":   sps,
		"owners": samlOwnersView(sps),
		"endpoints": gin.H{
			"metadata_url": baseHost() + "/saml/metadata",
			"sso_url":      baseHost() + "/saml/sso",
			"slo_url":      baseHost() + "/saml/slo",
			"entity_id":    baseHost() + "/saml/metadata",
		},
	})
}

// samlOwnersView 批量查询 SP 创建人（owner_id → #ID / 昵称）
func samlOwnersView(sps []models.SAMLSP) map[uint]gin.H {
	ids := make([]uint, 0, len(sps))
	seen := map[uint]bool{}
	for _, s := range sps {
		if s.OwnerID != 0 && !seen[s.OwnerID] {
			seen[s.OwnerID] = true
			ids = append(ids, s.OwnerID)
		}
	}
	out := map[uint]gin.H{}
	if len(ids) == 0 {
		return out
	}
	var users []models.User
	if err := database.DB.Where("id IN (?)", ids).Find(&users).Error; err != nil {
		return out
	}
	for _, u := range users {
		name := u.Nickname
		if name == "" {
			name = u.Username
		}
		out[u.ID] = gin.H{"id": u.ID, "name": name, "username": u.Username}
	}
	return out
}

// SaveSAMLSP 新建/更新 SP 注册（有 id 为更新）
func SaveSAMLSP(c *gin.Context) {
	var req struct {
		ID           uint   `json:"id"`
		Name         string `json:"name" binding:"required"`
		EntityID     string `json:"entity_id" binding:"required"`
		ACSURL       string `json:"acs_url" binding:"required"`
		SLOURL       string `json:"slo_url"`
		NameIDFormat string `json:"name_id_format"`
		Attributes   string `json:"attributes"`
		SpCert       string `json:"sp_cert"`
		Enabled      *bool  `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误："+err.Error())
		return
	}
	req.EntityID = strings.TrimSpace(req.EntityID)
	req.ACSURL = strings.TrimSpace(req.ACSURL)
	req.SLOURL = strings.TrimSpace(req.SLOURL)
	req.SpCert = strings.TrimSpace(req.SpCert)
	if !strings.HasPrefix(req.ACSURL, "http://") && !strings.HasPrefix(req.ACSURL, "https://") {
		utils.FailBadRequest(c, "ACS 地址必须以 http(s):// 开头")
		return
	}
	if req.SLOURL != "" && !strings.HasPrefix(req.SLOURL, "http://") && !strings.HasPrefix(req.SLOURL, "https://") {
		utils.FailBadRequest(c, "SLO 地址必须以 http(s):// 开头")
		return
	}
	// SpCert 提供时校验 PEM 可解析
	if req.SpCert != "" && !strings.Contains(req.SpCert, "BEGIN CERTIFICATE") {
		utils.FailBadRequest(c, "SP 签名证书必须为 PEM 格式（-----BEGIN CERTIFICATE-----）")
		return
	}
	// EntityID 唯一性（更新时排除自身）
	var count int64
	dup := database.DB.Model(&models.SAMLSP{}).Where("entity_id = ?", req.EntityID)
	if req.ID > 0 {
		dup = dup.Where("id <> ?", req.ID)
	}
	dup.Count(&count)
	if count > 0 {
		utils.FailBadRequest(c, "该 EntityID 已被注册")
		return
	}

	format := strings.TrimSpace(req.NameIDFormat)
	if format == "" {
		format = "urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified"
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	if req.ID > 0 {
		var sp models.SAMLSP
		if err := database.DB.First(&sp, req.ID).Error; err != nil {
			utils.FailNotFound(c, "SP 不存在")
			return
		}
		sp.Name, sp.EntityID, sp.ACSURL, sp.SLOURL, sp.NameIDFormat, sp.Attributes, sp.SpCert, sp.Enabled = req.Name, req.EntityID, req.ACSURL, req.SLOURL, format, req.Attributes, req.SpCert, enabled
		if err := database.DB.Save(&sp).Error; err != nil {
			utils.FailBadRequest(c, "保存失败："+err.Error())
			return
		}
		utils.Success(c, sp)
		return
	}

	sp := models.SAMLSP{Name: req.Name, OwnerID: currentUserID(c), EntityID: req.EntityID, ACSURL: req.ACSURL, SLOURL: req.SLOURL, NameIDFormat: format, Attributes: req.Attributes, SpCert: req.SpCert, Enabled: enabled}
	if err := database.DB.Create(&sp).Error; err != nil {
		utils.FailBadRequest(c, "创建失败："+err.Error())
		return
	}
	utils.Success(c, sp)
}

// DeleteSAMLSP 删除 SP 注册
func DeleteSAMLSP(c *gin.Context) {
	id := c.Param("id")
	if err := database.DB.Delete(&models.SAMLSP{}, id).Error; err != nil {
		utils.FailBadRequest(c, "删除失败")
		return
	}
	utils.Success(c, gin.H{"deleted": true})
}

// SAMLSPTestLogin IdP-initiated 测试登录：以当前管理员会话向该 SP 发起未请求的断言
// （SP 支持 unsolicited response 时即完成真实登录，用于联调验证）
func SAMLSPTestLogin(c *gin.Context) {
	var sp models.SAMLSP
	if err := database.DB.First(&sp, c.Param("id")).Error; err != nil {
		utils.FailNotFound(c, "SP 不存在")
		return
	}
	if !sp.Enabled {
		utils.FailBadRequest(c, "该 SP 已禁用")
		return
	}
	idp, err := services.BuildSAMLIdP(baseHost(), samlSessionProvider{})
	if err != nil {
		utils.Fail(c, http.StatusInternalServerError, "SAML IdP 未就绪："+err.Error())
		return
	}
	idp.ServeIDPInitiated(c.Writer, c.Request, sp.EntityID, "")
}

// ---------- 管理端：证书 ----------

// SAMLSPCertInfo 证书信息（主体 / 有效期 / 序列号 / PEM 文本，供外部 SP 配置信任）
func SAMLSPCertInfo(c *gin.Context) {
	_, cert, err := services.ParseSAMLKeyPair()
	if err != nil {
		utils.Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	certPEM, _, _, _ := services.EnsureSAMLCert()
	utils.Success(c, gin.H{
		"subject":       cert.Subject.CommonName,
		"serial_number": cert.SerialNumber.String(),
		"not_before":    cert.NotBefore,
		"not_after":     cert.NotAfter,
		"issuer":        cert.Issuer.CommonName,
		"certificate":   certPEM,
	})
}

// SAMLSPCertRegenerate 轮换证书（断言即签即验，无长期令牌，轮换安全）
func SAMLSPCertRegenerate(c *gin.Context) {
	if err := services.RegenerateSAMLCert(); err != nil {
		utils.FailBadRequest(c, "轮换失败："+err.Error())
		return
	}
	SAMLSPCertInfo(c)
}
