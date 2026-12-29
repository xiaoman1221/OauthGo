package middleware

// auditActions 路由（去 /api 前缀）与审计动作的映射。
// 未命中的路由回退到 http.<method>，路径仍会完整记录在 path 字段里。
var auditActions = map[string]string{
	// 认证
	"POST /auth/register":       "auth.register",
	"POST /auth/login":          "auth.login",
	"POST /auth/send-code":      "auth.code.send",
	"POST /auth/forgot":         "auth.password.reset",
	"POST /auth/code-exchange":  "auth.code.exchange",
	"POST /auth/logout":         "auth.logout",
	"POST /auth/revoke-all":     "user.credentials.revoke_all",
	"DELETE /auth/sessions/:id": "auth.session.revoke",
	"PUT /auth/me":              "user.profile.update",
	"PUT /auth/password":        "auth.password.change",

	// 账号绑定 / Passkey
	"GET /auth/bind/:provider":           "user.bind.start",
	"POST /auth/bind/:provider":          "user.bind",
	"DELETE /auth/bind/:provider":        "user.unbind",
	"POST /auth/passkey/register/begin":  "user.passkey.register",
	"POST /auth/passkey/register/finish": "user.passkey.register",
	"POST /auth/passkey/login/finish":    "auth.passkey.login",
	"DELETE /auth/passkey/:id":           "user.passkey.delete",

	// 应用
	"POST /apps":       "app.create",
	"PUT /apps/:id":    "app.update",
	"DELETE /apps/:id": "app.delete",

	// 登录记录
	"DELETE /logins/:id":        "login_record.delete",
	"POST /logins/batch-delete": "login_record.batch_delete",
	"GET /logins/export":        "login_record.export",

	// 系统设置 / 用户管理 / 渠道管理
	"PUT /settings":              "setting.update",
	"POST /settings/test/smtp":   "setting.test_smtp",
	"POST /settings/test/sms":    "setting.test_sms",
	"POST /users":                "user.create",
	"PUT /users/:id":             "user.update",
	"DELETE /users/:id":          "user.delete",
	"PUT /providers/:name":       "provider.update",
	"POST /providers/:name/test": "provider.test",

	// 安全中心
	"POST /security/bans":             "security.ban_create",
	"DELETE /security/bans/:id":       "security.ban_delete",
	"PUT /security/watched-users/:id": "security.watch_update",

	// OAuth2 / OIDC 授权服务器（/api/oauth2/* 与根路径两套注册）
	"POST /oauth2/token":          "oauth2.token",
	"GET /oauth2/token":           "oauth2.token",
	"POST /token":                 "oauth2.token",
	"GET /token":                  "oauth2.token",
	"POST /oauth2/revoke":         "oauth2.revoke",
	"POST /revoke":                "oauth2.revoke",
	"POST /oauth2/introspect":     "oauth2.introspect",
	"POST /introspect":            "oauth2.introspect",
	"POST /oauth2/consent":        "oauth2.consent",
	"POST /consent":               "oauth2.consent",
	"POST /oauth2/platform-login": "oauth2.platform_login",
	"POST /platform-login":        "oauth2.platform_login",

	// 主站第三方登录
	"GET /oauth/:provider/login":     "auth.oauth.login",
	"POST /oauth/:provider/login":    "auth.oauth.login",
	"GET /oauth/:provider/callback":  "auth.oauth.callback",
	"POST /oauth/:provider/callback": "auth.oauth.callback",

	// 彩虹 / REST 协议
	"POST /connect.php":       "protocol.rainbow",
	"POST /v1/oauth/login":    "protocol.rest.login",
	"POST /v1/oauth/userinfo": "protocol.rest.userinfo",
	"POST /v1/oauth/query":    "protocol.rest.query",

	// 设备码授权（RFC 8628）
	"POST /device/authorize":    "device.authorize",
	"POST /device/login":        "device.login",
	"POST /device/confirm":      "device.confirm",
	"POST /v1/device/authorize": "device.authorize",
	"POST /v1/device/poll":      "device.poll",
}

// alwaysAuditActions 成功的读请求也需要记录的动作（数据导出类）
var alwaysAuditActions = map[string]bool{
	"login_record.export": true,
}
