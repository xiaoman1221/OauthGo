package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/providers"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// ldapProviderName LDAP 渠道在登录渠道注册表中的唯一标识
const ldapProviderName = "ldap"

// tryLDAPLogin 本地密码验证失败（或用户不存在）后的 LDAP 回退：
// 若「LDAP 渠道已启用」且配置了直连验证，用企业目录验证凭据；
// 成功后按绑定查找 / 首登自动建号，返回本地用户。
//
// 返回值语义：
//   - (nil, nil)         LDAP 渠道未启用（调用方应保持原有失败提示，行为不变）
//   - (user, nil)        LDAP 验证成功，user 为本地账号
//   - (nil, err)         LDAP 已启用但验证失败（错误写入审计，不外显细节）
//
// 同名账号防护：LDAP 身份不会自动绑定到已存在的同名本地账号（防止目录被
// 攻破后批量接管），只允许「绑定记录匹配」或「全新用户自动建号」。
func tryLDAPLogin(c *gin.Context, username, password string) (*models.User, error) {
	prov, ok := loadProvider(ldapProviderName)
	if !ok {
		return nil, nil
	}
	verifier, ok := prov.(providers.PasswordVerifier)
	if !ok {
		return nil, nil
	}

	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, errors.New("账号或密码为空")
	}

	info, err := verifier.VerifyPassword(username, password)
	if err != nil {
		recordLDAPAudit(c, "auth.ldap.verify", services.AuditResultFailed, username, err.Error())
		return nil, err
	}

	user, err := ldapEnsureUser(c, info)
	if err != nil {
		recordLDAPAudit(c, "auth.ldap.login", services.AuditResultFailed, username, err.Error())
		return nil, err
	}
	recordLDAPAudit(c, "auth.ldap.login", services.AuditResultSuccess, username, "uid: "+info.OpenID)
	return user, nil
}

// ldapEnsureUser 按 LDAP 唯一标识查找绑定账号；无绑定且本地无同名用户时自动建号。
// 用户名直接使用 LDAP 唯一标识（uid / sAMAccountName），与企业目录保持一致。
func ldapEnsureUser(c *gin.Context, info *providers.UserInfo) (*models.User, error) {
	if info.OpenID == "" {
		return nil, errors.New("LDAP 用户缺少唯一标识")
	}

	// 1. 已有绑定：直接使用并同步资料
	var account models.ProviderAccount
	if err := database.DB.Where("provider = ? AND open_id = ?", ldapProviderName, info.OpenID).First(&account).Error; err == nil {
		var user models.User
		if err := database.DB.First(&user, account.UserID).Error; err != nil {
			return nil, err
		}
		database.DB.Model(&account).Updates(map[string]interface{}{
			"nickname": info.Nickname,
			"avatar":   info.Avatar,
			"email":    info.Email,
		})
		return &user, nil
	}

	// 2. 同名本地用户已存在：拒绝自动接管，提示先登录后在个人中心绑定
	var existing models.User
	if err := database.DB.Where("username = ?", info.OpenID).First(&existing).Error; err == nil {
		return nil, fmt.Errorf("本地已存在同名账号「%s」，请先使用本地密码登录，再到个人中心绑定 LDAP 账号", info.OpenID)
	}

	// 3. 全新用户：自动建号（随机密码，不可账密登录），绑定 LDAP 身份
	hash, err := utils.HashPassword(utils.RandomString(32))
	if err != nil {
		return nil, err
	}
	user := models.User{
		Username:    info.OpenID,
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
	if err := database.DB.Create(&models.ProviderAccount{
		UserID:   user.ID,
		Provider: ldapProviderName,
		OpenID:   info.OpenID,
		Nickname: info.Nickname,
		Avatar:   info.Avatar,
		Email:    info.Email,
	}).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// recordLDAPAudit LDAP 验证与建号过程落审计（成功与失败都记录，便于排障）
func recordLDAPAudit(c *gin.Context, action string, result string, username, message string) {
	services.RecordAudit(services.AuditEntry{
		UserID:    0,
		Username:  username,
		Action:    action,
		Result:    result,
		Resource:  "auth",
		Method:    c.Request.Method,
		Path:      c.Request.URL.Path,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Status:    http.StatusOK,
		Message:   message,
	})
}

// BindLDAP 已登录用户手动绑定 LDAP 账号（同名本地账号接入企业目录的入口）：
// 用 LDAP 凭据验证成功后把身份绑定到当前登录用户。
func BindLDAP(c *gin.Context) {
	// user_id 由 JWT 中间件写入，值为 uint（models.User.ID）；gin 的 GetInt 只认 int，
	// 用 GetInt 会断言失败恒为 0，须按项目惯例用 Get + uint 断言
	userIDAny, _ := c.Get("user_id")
	userID, _ := userIDAny.(uint)
	if userID == 0 {
		utils.FailUnauthorized(c)
		return
	}

	var req struct {
		Username string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	prov, ok := loadProvider(ldapProviderName)
	if !ok {
		utils.FailBadRequest(c, "LDAP 渠道未启用，请先在「登录渠道」中配置")
		return
	}
	verifier, ok := prov.(providers.PasswordVerifier)
	if !ok {
		utils.FailBadRequest(c, "LDAP 渠道未启用，请先在「登录渠道」中配置")
		return
	}

	username := strings.TrimSpace(req.Username)
	info, err := verifier.VerifyPassword(username, req.Password)
	if err != nil {
		recordLDAPAudit(c, "auth.ldap.bind", services.AuditResultFailed, username, err.Error())
		utils.FailBadRequest(c, "LDAP 验证失败：账号或密码错误")
		return
	}

	// 该 LDAP 身份已绑定到其他账号时拒绝（BindProviderAccount 内部同样校验，提前给出明确提示）
	var taken models.ProviderAccount
	if err := database.DB.Where("provider = ? AND open_id = ?", ldapProviderName, info.OpenID).First(&taken).Error; err == nil {
		utils.FailBadRequest(c, "该 LDAP 账号已绑定到其他用户")
		return
	}

	if err := services.BindProviderAccount(uint(userID), ldapProviderName, info); err != nil {
		utils.FailBadRequest(c, err.Error())
		return
	}
	recordLDAPAudit(c, "auth.ldap.bind", services.AuditResultSuccess, username, "uid: "+info.OpenID)
	utils.Success(c, gin.H{"bound": true, "uid": info.OpenID})
}
