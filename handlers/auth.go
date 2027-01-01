package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// 限流阈值：IP 维度兜住总量，账号维度兜住针对单账号的爆破。
// 单实例部署下即为全局计数（见 services.AllowAttempt 的说明）。
//
// 注意：部署在反向代理后且未配置 TRUSTED_PROXIES 时，所有请求的 ClientIP 都是代理地址，
// IP 维度会变成“全站共享额度”，因此 IP 阈值取得比较宽松——真正拦住爆破的是账号维度。
const (
	loginIPLimit       = 60
	loginAccountLimit  = 10
	loginWindow        = time.Minute
	registerIPLimit    = 50
	registerWindow     = time.Hour
	sendCodeIPLimit    = 60
	sendCodeWindow     = 10 * time.Minute
	forgotIPLimit      = 30
	forgotAccountLimit = 5
	forgotWindow       = 10 * time.Minute
)

// tooManyAttempts 限流命中时的统一响应
func tooManyAttempts(c *gin.Context, message string) {
	utils.Fail(c, http.StatusTooManyRequests, message)
}

// RegisterRequest 注册请求
type RegisterRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Code     string `json:"code"`
}

// Register 用户注册
func Register(c *gin.Context) {
	if !services.GetBoolSetting("register_enabled", true) {
		utils.FailBadRequest(c, "暂未开放注册")
		return
	}
	if !services.AllowAttempt("register:ip:"+c.ClientIP(), registerIPLimit, registerWindow) {
		tooManyAttempts(c, "注册过于频繁，请稍后再试")
		return
	}

	var req RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误："+err.Error())
		return
	}

	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)
	req.Phone = strings.TrimSpace(req.Phone)
	c.Set("audit_username", req.Username)

	if req.Username == "" {
		utils.FailBadRequest(c, "用户名不能为空")
		return
	}
	if req.Email == "" && req.Phone == "" {
		utils.FailBadRequest(c, "邮箱或手机号至少填写一个")
		return
	}
	// 格式校验：邮箱/手机号会进入邮件头与短信通道，非法格式（含 CRLF）可能造成邮件头注入
	if req.Email != "" && !utils.IsValidEmail(req.Email) {
		utils.FailBadRequest(c, "邮箱格式不正确")
		return
	}
	if req.Phone != "" && !utils.IsValidPhone(req.Phone) {
		utils.FailBadRequest(c, "手机号格式不正确")
		return
	}

	minLen := services.GetIntSetting("password_min_length", 6)
	if len(req.Password) < minLen {
		utils.FailBadRequest(c, "密码长度不能少于 "+strconv.Itoa(minLen)+" 位")
		return
	}

	// 注册验证
	if services.GetBoolSetting("register_email_verify", false) {
		if req.Email == "" {
			utils.FailBadRequest(c, "注册邮箱验证已开启，请填写邮箱")
			return
		}
		if err := services.VerifyVerifyCode("register", req.Email, req.Code); err != nil {
			utils.FailBadRequest(c, err.Error())
			return
		}
	}

	var count int64
	database.DB.Model(&models.User{}).Where("username = ?", req.Username).Count(&count)
	if count > 0 {
		utils.FailBadRequest(c, "用户名已存在")
		return
	}
	if req.Email != "" {
		database.DB.Model(&models.User{}).Where("email = ?", req.Email).Count(&count)
		if count > 0 {
			utils.FailBadRequest(c, "邮箱已被注册")
			return
		}
	}
	if req.Phone != "" {
		database.DB.Model(&models.User{}).Where("phone = ?", req.Phone).Count(&count)
		if count > 0 {
			utils.FailBadRequest(c, "手机号已被注册")
			return
		}
	}

	hash, err := utils.HashPassword(req.Password)
	if err != nil {
		utils.FailInternal(c, "密码加密失败")
		return
	}

	role := strings.ToLower(strings.TrimSpace(services.GetSetting("default_role", "user")))
	// 防越权：注册默认角色只能是普通用户。即使历史数据把 default_role 留成了 admin，
	// 也绝不允许「注册即管理员」。
	if role != "user" && role != "admin" {
		role = "user"
	}
	if role == "admin" {
		role = "user"
	}
	user := models.User{
		Username:    req.Username,
		Nickname:    req.Username,
		Password:    hash,
		PasswordSet: true,
		Email:       req.Email,
		Phone:       req.Phone,
		Role:        role,
	}
	if err := database.DB.Create(&user).Error; err != nil {
		// 用户名/邮箱唯一索引冲突（并发注册等）返回友好提示，而不是 500
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			utils.FailBadRequest(c, "用户名已存在")
			return
		}
		utils.FailInternal(c, "创建用户失败")
		return
	}

	// 发送欢迎邮件（失败不影响注册）
	if req.Email != "" && services.SMTPEnabled() {
		_ = services.SendTemplateMail(req.Email, "welcome", "欢迎加入 "+services.GetSetting("site_name", "OauthGo"),
			map[string]interface{}{
				"username":  req.Username,
				"site_name": services.GetSetting("site_name", "OauthGo"),
				"site_url":  services.GetSetting("site_url", ""),
			})
	}

	utils.SuccessMsg(c, "注册成功")
}

// LoginRequest 登录请求
type LoginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// Login 用户登录（支持用户名/邮箱/手机号）
func Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	account := strings.TrimSpace(req.Username)
	c.Set("audit_username", account)
	accountKey := "login:account:" + account
	// 防在线爆破：IP 维度限制总量，账号维度限制单个账号
	if !services.AllowAttempt("login:ip:"+c.ClientIP(), loginIPLimit, loginWindow) ||
		!services.AllowAttempt(accountKey, loginAccountLimit, loginWindow) {
		tooManyAttempts(c, "登录尝试过于频繁，请稍后再试")
		return
	}

	var user models.User
	err := database.DB.Where("username = ?", account).First(&user).Error
	if err != nil {
		err = database.DB.Where("email = ?", account).First(&user).Error
	}
	if err != nil {
		err = database.DB.Where("phone = ?", account).First(&user).Error
	}
	if err != nil || !utils.CheckPassword(user.Password, req.Password) {
		// LDAP 回退：本地密码验证失败（或用户不存在）时尝试企业目录验证
		if ldapUser, ldapErr := tryLDAPLogin(c, account, req.Password); ldapErr == nil && ldapUser != nil {
			user = *ldapUser
		} else {
			utils.FailBadRequest(c, "用户名或密码错误")
			return
		}
	}
	services.ResetAttempts(accountKey)
	// 封禁账号即使密码正确也不签发令牌
	if services.IsUserBanned(user.ID) {
		utils.Fail(c, http.StatusForbidden, "账号已被封禁")
		return
	}

	token, err := utils.GenerateToken(user.ID, user.Role, user.TokenVersion)
	if err != nil {
		utils.FailInternal(c, "生成令牌失败")
		return
	}
	// 同步建立 OIDC 登录会话（授权页免重复登录）
	establishSession(c, user.ID)
	utils.Success(c, gin.H{"token": token, "user": user})
}

// AuthConfig 公开的认证配置（供登录/注册页与头像渲染使用，只读、无敏感项）
func AuthConfig(c *gin.Context) {
	utils.Success(c, gin.H{
		"register_enabled":      services.GetBoolSetting("register_enabled", true),
		"register_email_verify": services.GetBoolSetting("register_email_verify", false),
		"password_min_length":   services.GetIntSetting("password_min_length", 6),
		"code_length":           services.GetIntSetting("code_length", 6),
		"site_name":             services.GetSetting("site_name", "OauthGo"),
		// 登录页背景设置
		"login_bg_mode":      services.GetSetting("login_bg_mode", "color"),
		"login_bg_color":     services.GetSetting("login_bg_color", "#1f4037"),
		"login_bg_image_url": services.GetSetting("login_bg_image_url", ""),
		// 头像设置（普通用户前端渲染头像所需，公开只读）
		"avatar_source":           services.GetSetting("avatar_source", "auto"),
		"gravatar_mirror_enabled": services.GetSetting("gravatar_mirror_enabled", "1"),
		"gravatar_mirror":         services.GetSetting("gravatar_mirror", "https://cravatar.cn/avatar"),
	})
}

// SendCodeRequest 发送验证码请求
type SendCodeRequest struct {
	Scope   string `json:"scope" binding:"required"` // register / reset
	Account string `json:"account" binding:"required"`
}

// SendCode 发送验证码（邮箱走 SMTP，手机号走短信）
func SendCode(c *gin.Context) {
	var req SendCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	account := strings.TrimSpace(req.Account)
	c.Set("audit_username", account)
	if req.Scope == "" || (req.Scope != "register" && req.Scope != "reset" && req.Scope != "bind") {
		utils.FailBadRequest(c, "验证码类型错误")
		return
	}
	if !services.AllowAttempt("sendcode:ip:"+c.ClientIP(), sendCodeIPLimit, sendCodeWindow) {
		tooManyAttempts(c, "验证码发送过于频繁，请稍后再试")
		return
	}

	// 格式校验：账号会作为收件人进入邮件头/短信通道，非法格式（含 CRLF）可能造成邮件头注入
	if strings.Contains(account, "@") {
		if !utils.IsValidEmail(account) {
			utils.FailBadRequest(c, "邮箱格式不正确")
			return
		}
	} else if !utils.IsValidPhone(account) {
		utils.FailBadRequest(c, "手机号格式不正确")
		return
	}

	// 找回密码场景：账号必须存在
	if req.Scope == "reset" {
		var count int64
		dbQuery := database.DB.Model(&models.User{})
		if strings.Contains(account, "@") {
			dbQuery = dbQuery.Where("email = ?", account)
		} else {
			dbQuery = dbQuery.Where("phone = ?", account)
		}
		dbQuery.Count(&count)
		if count == 0 {
			utils.FailBadRequest(c, "账号不存在")
			return
		}
	}

	// 注册场景：邮箱/手机号不能已存在
	if req.Scope == "register" {
		var count int64
		dbQuery := database.DB.Model(&models.User{})
		if strings.Contains(account, "@") {
			dbQuery = dbQuery.Where("email = ?", account)
		} else {
			dbQuery = dbQuery.Where("phone = ?", account)
		}
		dbQuery.Count(&count)
		if count > 0 {
			utils.FailBadRequest(c, "该账号已被注册")
			return
		}
	}

	// 绑定场景：新邮箱/手机号不能已被任何账号占用
	if req.Scope == "bind" {
		var count int64
		dbQuery := database.DB.Model(&models.User{})
		if strings.Contains(account, "@") {
			dbQuery = dbQuery.Where("email = ?", account)
		} else {
			dbQuery = dbQuery.Where("phone = ?", account)
		}
		dbQuery.Count(&count)
		if count > 0 {
			utils.FailBadRequest(c, "该邮箱或手机号已被使用")
			return
		}
	}

	if err := services.GenerateVerifyCode(req.Scope, account); err != nil {
		utils.FailBadRequest(c, err.Error())
		return
	}
	utils.SuccessMsg(c, "验证码已发送")
}

// ForgotPasswordRequest 找回密码请求
type ForgotPasswordRequest struct {
	Account  string `json:"account" binding:"required"`
	Code     string `json:"code" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// ForgotPassword 找回密码
func ForgotPassword(c *gin.Context) {
	var req ForgotPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	account := strings.TrimSpace(req.Account)
	c.Set("audit_username", account)
	if !services.AllowAttempt("forgot:ip:"+c.ClientIP(), forgotIPLimit, forgotWindow) ||
		!services.AllowAttempt("forgot:account:"+account, forgotAccountLimit, forgotWindow) {
		tooManyAttempts(c, "找回密码操作过于频繁，请稍后再试")
		return
	}

	var user models.User
	var err error
	if strings.Contains(account, "@") {
		err = database.DB.Where("email = ?", account).First(&user).Error
	} else {
		err = database.DB.Where("phone = ?", account).First(&user).Error
	}
	if err != nil {
		utils.FailBadRequest(c, "账号不存在")
		return
	}

	if err := services.VerifyVerifyCode("reset", account, req.Code); err != nil {
		utils.FailBadRequest(c, err.Error())
		return
	}

	if err := services.ChangePassword(user.ID, req.Password); err != nil {
		utils.FailBadRequest(c, err.Error())
		return
	}
	utils.SuccessMsg(c, "密码重置成功")
}

// Me 获取当前登录用户信息
func Me(c *gin.Context) {
	userID, _ := c.Get("user_id")

	var user models.User
	if err := database.DB.First(&user, userID).Error; err != nil {
		utils.FailNotFound(c, "用户不存在")
		return
	}
	utils.Success(c, user)
}

// LoginCodeExchangeRequest 一次性登录码兑换请求
type LoginCodeExchangeRequest struct {
	Code string `json:"code" binding:"required"`
}

// LoginCodeExchange 用一次性 code 兑换平台 JWT。
// 主站第三方登录 / Passkey 登录回跳 /oauth-callback?code=xxx 时由前端调用，
// 使 JWT 不出现在跳转 URL 中（?token= 旧流程仍被回调页兼容支持）。
// POST /api/auth/code-exchange  body: {"code": "..."}
func LoginCodeExchange(c *gin.Context) {
	var req LoginCodeExchangeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "缺少 code 参数")
		return
	}
	user, err := services.ExchangePlatformLoginCode(strings.TrimSpace(req.Code))
	if err != nil {
		utils.FailBadRequest(c, err.Error())
		return
	}
	if services.IsUserBanned(user.ID) {
		utils.Fail(c, http.StatusForbidden, "账号已被封禁")
		return
	}
	token, err := utils.GenerateToken(user.ID, user.Role, user.TokenVersion)
	if err != nil {
		utils.FailInternal(c, "生成令牌失败")
		return
	}
	utils.Success(c, gin.H{"token": token, "user": user})
}
