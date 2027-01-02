package services

import (
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"

	ldapserver "github.com/vjeantet/ldapserver"
	ldapmsg "github.com/vjeantet/goldap/message"
)

// LDAP 目录服务端（对外提供 LDAP v3）：
//
//	bind   uid=<username>,ou=users,<baseDN> 账密验证（本平台用户密码，封禁即时拒绝）
//	search 必须先 bind 才能查询（匿名 search 返回 InsufficientAccessRights），
//	       支持根 DSE、目录根、ou=users、具体用户条目；
//	       filter 支持 (objectClass=*)、(uid=x)、(cn=x)、(mail=x) 及 & 组合
//
// LDAP 协议为无状态认证（bind 即验即走，无全局会话），因此没有 SLO 概念；
// 账号禁用 / 改密在下次 bind 即时生效。
//
// 说明：仅支持简单 bind 与明文 LDAP（生产建议置于内网或前置 TLS 代理）。

const (
	ldapSearchMaxEntries = 200
	ldapResultCodeSuccess              = 0
)

// ldapServerState LDAP 服务端运行状态（全局单例）
type ldapServerState struct {
	mu       sync.Mutex
	server   *ldapserver.Server
	port     string
	listen   bool
	startedAt time.Time
}

var ldapState = &ldapServerState{}

// LDAPServerStatus 当前 LDAP 服务端状态（管理端展示）
func LDAPServerStatus() ginH {
	ldapState.mu.Lock()
	defer ldapState.mu.Unlock()
	return ginH{
		"enabled":    GetSetting("ldap_server_enabled", "0") == "1",
		"port":       ldapState.port,
		"listening":  ldapState.listen,
		"base_dn":    LDAPServerBaseDN(),
		"started_at": ldapState.startedAt,
		"bind_dn_tpl": "uid=<username>,ou=users," + LDAPServerBaseDN(),
	}
}

// ginH 本包内部简写（与 gin.H 同构，避免 services 依赖 gin）
type ginH = map[string]interface{}

// LDAPServerBaseDN 读取 BaseDN 设置（规范化为小写去空格）
func LDAPServerBaseDN() string {
	dn := strings.TrimSpace(GetSetting("ldap_server_base_dn", "dc=oauthgo,dc=local"))
	return dn
}

// StartLDAPServer 按设置启动 LDAP 服务端（已运行时先停旧实例）
func StartLDAPServer() {
	ldapState.mu.Lock()
	defer ldapState.mu.Unlock()

	ldapState.listen = false
	if ldapState.server != nil {
		ldapState.server.Stop()
		ldapState.server = nil
	}
	if GetSetting("ldap_server_enabled", "0") != "1" {
		return
	}
	port := strings.TrimSpace(GetSetting("ldap_server_port", "1389"))
	if _, err := strconv.Atoi(port); err != nil {
		log.Printf("[WARN] LDAP 服务端口配置无效: %s", port)
		return
	}

	server := ldapserver.NewServer()
	routes := ldapserver.NewRouteMux()
	routes.Bind(handleLDAPBind)
	routes.Search(handleLDAPSearch)
	routes.NotFound(handleLDAPNotFound)
	server.Handle(routes)

	go func() {
		if err := server.ListenAndServe("0.0.0.0:" + port); err != nil {
			log.Printf("[WARN] LDAP 服务监听失败(端口 %s): %v", port, err)
			ldapState.mu.Lock()
			if ldapState.server == server {
				ldapState.listen = false
				ldapState.server = nil
			}
			ldapState.mu.Unlock()
		}
	}()
	ldapState.server = server
	ldapState.port = port
	ldapState.listen = true
	ldapState.startedAt = time.Now()
	log.Printf("LDAP 目录服务已启动: 0.0.0.0:%s (baseDN=%s)", port, LDAPServerBaseDN())
}

// StopLDAPServer 停止 LDAP 服务端
func StopLDAPServer() {
	ldapState.mu.Lock()
	defer ldapState.mu.Unlock()
	if ldapState.server != nil {
		ldapState.server.Stop()
		ldapState.server = nil
	}
	ldapState.listen = false
}

// ---------- bind ----------

// handleLDAPBind 处理 bind：匿名 bind（空 DN 空密码）按 LDAP 规范放行但无查询权限；
// 简单 bind 以 uid/cn=<username>,ou=users,<baseDN> 形式映射本平台用户并验证密码。
func handleLDAPBind(w ldapserver.ResponseWriter, m *ldapserver.Message) {
	r := m.GetBindRequest()
	if r.AuthenticationChoice() != "simple" {
		res := ldapserver.NewBindResponse(ldapserver.LDAPResultAuthMethodNotSupported)
		res.SetDiagnosticMessage("仅支持简单 bind（simple）")
		w.Write(res)
		return
	}
	dn := string(r.Name())
	password := string(r.AuthenticationSimple())

	// 匿名 bind（RFC 4513）：DN 与密码均为空时必须成功，但不授予 search 权限
	if dn == "" && password == "" {
		m.Client.SetData("")
		w.Write(ldapserver.NewBindResponse(ldapserver.LDAPResultSuccess))
		return
	}

	username, ok := ldapUsernameFromDN(dn)
	if !ok {
		res := ldapserver.NewBindResponse(ldapserver.LDAPResultInvalidCredentials)
		res.SetDiagnosticMessage("bind DN 应为 uid=<用户名>,ou=users," + LDAPServerBaseDN())
		w.Write(res)
		return
	}

	var user models.User
	if err := database.DB.Where("username = ?", username).First(&user).Error; err != nil {
		auditLDAPBind(0, username, false, "用户不存在")
		res := ldapserver.NewBindResponse(ldapserver.LDAPResultInvalidCredentials)
		res.SetDiagnosticMessage("invalid credentials")
		w.Write(res)
		return
	}
	if !utils.CheckPassword(user.Password, password) || IsUserBanned(user.ID) {
		RecordAudit(AuditEntry{
			UserID: user.ID, Username: user.Username,
			Action: "auth.ldap_server.bind", Result: AuditResultDenied,
			Resource: "ldap", Message: "LDAP bind 密码错误或账号封禁",
		})
		res := ldapserver.NewBindResponse(ldapserver.LDAPResultInvalidCredentials)
		res.SetDiagnosticMessage("invalid credentials")
		w.Write(res)
		return
	}

	// bind 成功：连接上记录已授权身份（供 search 使用）
	m.Client.SetData(user.Username)
	auditLDAPBind(user.ID, user.Username, true, "")
	w.Write(ldapserver.NewBindResponse(ldapserver.LDAPResultSuccess))
}

// ldapUsernameFromDN 从 bind DN 提取用户名：
// 要求形如 uid=<username>,ou=users,<baseDN> 或 cn=<username>,ou=users,<baseDN>，
// 大小写不敏感（LDAP DN 语义），其余形式拒绝。
func ldapUsernameFromDN(dn string) (string, bool) {
	baseDN := strings.ToLower(LDAPServerBaseDN())
	ld := strings.ToLower(strings.TrimSpace(dn))
	if !strings.HasSuffix(ld, ",ou=users,"+baseDN) && ld != "ou=users,"+baseDN {
		return "", false
	}
	first := strings.SplitN(strings.TrimSpace(dn), ",", 2)[0]
	kv := strings.SplitN(first, "=", 2)
	if len(kv) != 2 {
		return "", false
	}
	attr := strings.ToLower(strings.TrimSpace(kv[0]))
	if attr != "uid" && attr != "cn" {
		return "", false
	}
	username := strings.TrimSpace(kv[1])
	if username == "" || strings.ContainsAny(username, ",+=\n") {
		return "", false
	}
	return username, true
}

func auditLDAPBind(userID uint, username string, ok bool, msg string) {
	result := AuditResultSuccess
	if !ok {
		result = AuditResultDenied
	}
	RecordAudit(AuditEntry{
		UserID: userID, Username: username,
		Action: "auth.ldap_server.bind", Result: result,
		Resource: "ldap", Message: "LDAP bind: " + msg,
	})
}

// ---------- search ----------

// handleLDAPSearch 处理 search：必须先 bind（匿名返回 InsufficientAccessRights）；
// 支持根 DSE / 目录根 / ou=users / 具体用户条目。
func handleLDAPSearch(w ldapserver.ResponseWriter, m *ldapserver.Message) {
	r := m.GetSearchRequest()
	boundUser, _ := m.Client.GetData().(string)
	if boundUser == "" {
		res := ldapserver.NewSearchResultDoneResponse(ldapserver.LDAPResultInsufficientAccessRights)
		res.SetDiagnosticMessage("必须先 bind 后才能 search")
		w.Write(res)
		return
	}

	base := strings.ToLower(strings.TrimSpace(string(r.BaseObject())))
	baseDN := strings.ToLower(LDAPServerBaseDN())
	entries := []ldapEntry{}
	scope := int(r.Scope())

	switch {
	case base == "":
		// 根 DSE：返回 supportedLDAPVersion 与 namingContexts
		if scope == 0 { // baseObject
			e := ldapserver.NewSearchResultEntry("")
			e.AddAttribute("objectClass", "top")
			e.AddAttribute("supportedLDAPVersion", "3")
			e.AddAttribute("namingContexts", ldapmsg.AttributeValue(LDAPServerBaseDN()))
			w.Write(e)
		}
	case base == baseDN:
		if scope == 0 {
			entries = append(entries, ldapRootEntry())
		} else {
			entries = append(entries, ldapRootEntry(), ldapUsersEntry())
			entries = append(entries, ldapUserEntries("", "")...)
		}
	case base == "ou=users,"+baseDN:
		if scope == 0 {
			entries = append(entries, ldapUsersEntry())
		} else {
			entries = append(entries, ldapUserEntries("", "")...)
		}
	default:
		if username, ok := ldapUsernameFromDN(strings.TrimSpace(string(r.BaseObject()))); ok {
			entries = append(entries, ldapUserEntries(username, "")...)
		}
	}

	// filter 过滤（(uid=x)/(cn=x)/(mail=x)/(objectClass=*) 及 & 组合）
	filter := r.FilterString()
	entries = filterLDAPEntries(entries, filter, filterDepth(filter))

	// 条数上限防枚举
	if len(entries) > ldapSearchMaxEntries {
		entries = entries[:ldapSearchMaxEntries]
	}
	for _, e := range entries {
		le := ldapserver.NewSearchResultEntry(e.DN)
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			le.AddAttribute(ldapmsg.AttributeDescription(k), ldapmsg.AttributeValue(e.Attrs[k]))
		}
		w.Write(le)
	}

	auditLDAPSearch(boundUser, string(r.BaseObject()), filter, len(entries))
	w.Write(ldapserver.NewSearchResultDoneResponse(ldapserver.LDAPResultSuccess))
}

// ldapEntry 内存目录条目（DN + 属性集）
type ldapEntry struct {
	DN    string
	Attrs map[string]string
}

func ldapRootEntry() ldapEntry {
	return ldapEntry{
		DN: LDAPServerBaseDN(),
		Attrs: map[string]string{
			"objectClass": "dcObject",
			"dc":          strings.Split(LDAPServerBaseDN(), ",")[0][3:],
		},
	}
}

func ldapUsersEntry() ldapEntry {
	return ldapEntry{
		DN:    "ou=users," + LDAPServerBaseDN(),
		Attrs: map[string]string{"objectClass": "organizationalUnit", "ou": "users"},
	}
}

// ldapUserEntries 查询用户目录条目；username 为空时返回全部（上限内）
func ldapUserEntries(username, mail string) []ldapEntry {
	q := database.DB.Model(&models.User{}).Where("1=1")
	if username != "" {
		q = q.Where("username = ?", username)
	}
	if mail != "" {
		q = q.Where("email = ?", mail)
	}
	var users []models.User
	if err := q.Limit(ldapSearchMaxEntries).Find(&users).Error; err != nil {
		return nil
	}
	out := make([]ldapEntry, 0, len(users))
	for _, u := range users {
		nick := u.Nickname
		if nick == "" {
			nick = u.Username
		}
		e := ldapEntry{
			DN: fmt.Sprintf("uid=%s,ou=users,%s", u.Username, LDAPServerBaseDN()),
			Attrs: map[string]string{
				"objectClass": "inetOrgPerson",
				"uid":         u.Username,
				"cn":          nick,
				"sn":          nick,
			},
		}
		if u.Email != "" {
			e.Attrs["mail"] = u.Email
		}
		out = append(out, e)
	}
	return out
}

// filterDepth 计算 (&...) 组合深度（一层即够本项目 filter 能力）
func filterDepth(_ string) int { return 1 }

// filterLDAPEntries 按 filter 过滤条目：
// 支持 (objectClass=*)、(uid=x)、(cn=x)、(mail=x) 的相等匹配与
// (&(attr=x)(attr2=y)) 组合；其余 filter（|、!、复杂子串）一律只保留全量（不误杀）。
func filterLDAPEntries(entries []ldapEntry, filter string, _ int) []ldapEntry {
	filter = strings.TrimSpace(filter)
	if filter == "" || filter == "(objectClass=*)" || filter == "(objectclass=*)" {
		return entries
	}
	// & 组合：(&(...)(...))
	if strings.HasPrefix(filter, "(&") && strings.HasSuffix(filter, ")") {
		parts := splitANDFilter(filter)
		if len(parts) > 0 {
			for _, p := range parts {
				entries = filterLDAPEntries(entries, p, 0)
			}
			return entries
		}
	}
	// 单条件 (attr=value)
	inner := strings.TrimPrefix(strings.TrimSuffix(filter, ")"), "(")
	kv := strings.SplitN(inner, "=", 2)
	if len(kv) != 2 {
		return entries
	}
	attr := strings.ToLower(strings.TrimSpace(kv[0]))
	value := strings.TrimSpace(kv[1])
	if value == "*" {
		return entries
	}
	out := make([]ldapEntry, 0, len(entries))
	for _, e := range entries {
		v, ok := e.Attrs[attr]
		if ok && strings.EqualFold(v, value) {
			out = append(out, e)
		}
	}
	return out
}

// splitANDFilter 拆分 (&(...)(...)) 顶层子条件
func splitANDFilter(f string) []string {
	inner := strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(f, ")"), "(&"))
	var parts []string
	var buf strings.Builder
	depth := 0
	for _, ch := range inner {
		switch ch {
		case '(':
			depth++
			buf.WriteRune(ch)
		case ')':
			depth--
			buf.WriteRune(ch)
			if depth == 0 {
				parts = append(parts, buf.String())
				buf.Reset()
			}
		default:
			buf.WriteRune(ch)
		}
	}
	return parts
}

func auditLDAPSearch(username, base, filter string, count int) {
	RecordAudit(AuditEntry{
		Username: username,
		Action:   "auth.ldap_server.search", Result: AuditResultSuccess,
		Resource: "ldap",
		Message:  fmt.Sprintf("LDAP search base=%s filter=%s 结果=%d", base, filter, count),
	})
}

// handleLDAPNotFound 未注册操作（add/modify/delete 等）一律拒绝
func handleLDAPNotFound(w ldapserver.ResponseWriter, m *ldapserver.Message) {
	res := ldapserver.NewResponse(ldapserver.LDAPResultUnwillingToPerform)
	res.SetDiagnosticMessage("OauthGo LDAP 服务仅支持 bind 与 search")
	w.Write(res)
}
