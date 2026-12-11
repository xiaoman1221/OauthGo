package services

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"

	"gorm.io/gorm"
)

const (
	// verifyCodeCooldown 同一 scope+account 两次发码的最小间隔
	verifyCodeCooldown = 60 * time.Second
	// verifyMaxAttempts 单个验证码最多允许的校验次数（用尽后需重新获取）
	verifyMaxAttempts = 5
	// verifyAttemptWindow 校验次数的统计窗口
	verifyAttemptWindow = 10 * time.Minute
)

// verifyAttemptKey 验证码校验次数的限流 key
func verifyAttemptKey(scope, account string) string {
	return "verify:" + scope + ":" + account
}

// GenerateVerifyCode 生成验证码并通过对应渠道发送
func GenerateVerifyCode(scope, account string) error {
	// 限频：同一 scope+account 在冷却期内不得重复发送，防止短信/邮件滥用
	var last models.VerificationCode
	if err := database.DB.Where("scope = ? AND account = ? AND used = ?", scope, account, false).
		Order("id desc").First(&last).Error; err == nil && time.Since(last.CreatedAt) < verifyCodeCooldown {
		return fmt.Errorf("请求过于频繁，请稍后再试")
	}

	// 先确认发送通道可用再落库：否则会出现「验证码已生成、旧码被作废，但根本发不出去」
	isEmail := strings.Contains(account, "@")
	if isEmail {
		if !SMTPEnabled() {
			return fmt.Errorf("SMTP 未启用，无法发送邮件验证码")
		}
	} else if SMSProviderName() == "none" {
		return fmt.Errorf("未配置短信服务商，无法发送短信验证码")
	}

	// 作废该账号此前未使用的验证码，避免旧码堆积
	database.DB.Where("scope = ? AND account = ? AND used = ?", scope, account, false).
		Update("used", true)

	length := GetIntSetting("code_length", 6)
	if length <= 0 || length > 16 {
		length = 6
	}
	expireMinutes := GetIntSetting("code_expire_minutes", 10)
	expire := time.Duration(expireMinutes) * time.Minute

	code, err := randomDigits(length)
	if err != nil {
		return err
	}
	record := models.VerificationCode{
		Scope:     scope,
		Account:   account,
		Code:      code,
		ExpiresAt: time.Now().Add(expire),
	}
	if err := database.DB.Create(&record).Error; err != nil {
		return err
	}
	// 新码生效：重置校验次数，避免旧码的试错次数把新码一起锁死
	ResetAttempts(verifyAttemptKey(scope, account))

	data := map[string]interface{}{
		"code":           code,
		"site_name":      GetSetting("site_name", "OauthGo"),
		"site_url":       GetSetting("site_url", ""),
		"expire_minutes": fmt.Sprintf("%d", expireMinutes),
		"account":        account,
	}

	if isEmail {
		subject := GetSetting("site_name", "OauthGo") + " 验证码"
		return SendTemplateMail(account, scope, subject, data)
	}
	return SendVerifyCodeSMS(account, code)
}

// VerifyVerifyCode 校验验证码（成功后置为已使用）
func VerifyVerifyCode(scope, account, code string) error {
	if code == "" {
		return fmt.Errorf("验证码不能为空")
	}

	// 校验次数限制：没有它，6 位验证码在有效期内可被无限次尝试（等同可重置任意账号密码）
	attemptKey := verifyAttemptKey(scope, account)
	if !AllowAttempt(attemptKey, verifyMaxAttempts, verifyAttemptWindow) {
		// 次数用尽：作废该账号尚未使用的验证码，逼迫重新获取
		// （重新获取受 60 秒冷却与发送限流约束）
		database.DB.Model(&models.VerificationCode{}).
			Where("scope = ? AND account = ? AND used = ?", scope, account, false).
			Update("used", true)
		return fmt.Errorf("验证码尝试次数过多，请重新获取")
	}

	var record models.VerificationCode
	err := database.DB.Where("scope = ? AND account = ? AND code = ? AND used = ?", scope, account, code, false).
		Order("id desc").First(&record).Error
	if err != nil {
		return fmt.Errorf("验证码错误或已使用")
	}
	if time.Now().After(record.ExpiresAt) {
		return fmt.Errorf("验证码已过期")
	}

	// 原子占用，防止并发使用同一验证码
	occupy := database.DB.Model(&models.VerificationCode{}).Where("id = ? AND used = ?", record.ID, false).Update("used", true)
	if occupy.Error != nil {
		return fmt.Errorf("验证码校验失败")
	}
	if occupy.RowsAffected == 0 {
		return fmt.Errorf("验证码已使用")
	}
	ResetAttempts(attemptKey)
	return nil
}

// randomDigits 生成指定长度的数字验证码。
// 早期版本在 crypto/rand 失败时回退到「纳秒尾数」，等于把验证码变成可预测值；
// 这里改为直接报错，宁可发送失败也不用弱随机数。
func randomDigits(length int) (string, error) {
	var sb strings.Builder
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", fmt.Errorf("生成验证码失败: %w", err)
		}
		sb.WriteString(n.String())
	}
	return sb.String(), nil
}

// ChangePassword 修改用户密码（重置密码 / 忘记密码共用）
func ChangePassword(userID uint, newPassword string) error {
	minLen := GetIntSetting("password_min_length", 6)
	if len(newPassword) < minLen {
		return fmt.Errorf("密码长度不能少于 %d 位", minLen)
	}

	var user models.User
	if err := database.DB.First(&user, userID).Error; err != nil {
		return fmt.Errorf("用户不存在")
	}

	hash, err := utils.HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := database.DB.Model(&user).Updates(map[string]interface{}{
		"password":     hash,
		"password_set": true,
		// 令牌版本自增：改密前签发的 JWT 立即失效（被盗令牌无法继续使用）
		"token_version": gorm.Expr("token_version + 1"),
	}).Error; err != nil {
		return err
	}
	// 密码变更后吊销该用户全部登录会话，强制重新登录
	DeleteUserSessions(userID)
	return nil
}
