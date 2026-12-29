package services

import (
	"errors"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"
)

// 设备码授权参数
const (
	// DeviceCodeTTL 设备码有效期（用户从发起授权到完成确认的时间窗）
	DeviceCodeTTL = 15 * time.Minute
	// DevicePollInterval 设备轮询间隔（RFC 8628 §3.2：响应必须包含 interval）
	DevicePollInterval = 5 * time.Second
	// deviceSlowDownThreshold 轮询过快判定阈值（低于该间隔视为未按 interval 轮询）
	deviceSlowDownThreshold = 2 * time.Second
	// deviceUserCodeDigits user_code 长度（不含分隔符）
	deviceUserCodeDigits = 8
)

// userCodeAlphabet 去除易混淆字符（0/O/1/I/L）的数字字母表，便于人工抄写
const userCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// CreateDeviceAuth 为应用发起一次设备码授权，返回设备码记录
func CreateDeviceAuth(app *models.App, scope string) (*models.DeviceCode, error) {
	dc := models.DeviceCode{
		DeviceCode:   utils.RandomString(48),
		UserCode:     "",
		AppID:        app.AppID,
		Scope:        scope,
		Status:       models.DeviceStatusPending,
		LastPolledAt: time.Now(),
		ExpiresAt:    time.Now().Add(DeviceCodeTTL),
	}
	// user_code 短，存在碰撞可能，重试若干次保证唯一
	for i := 0; i < 5; i++ {
		dc.UserCode = generateUserCode()
		var cnt int64
		database.DB.Model(&models.DeviceCode{}).Where("user_code = ?", dc.UserCode).Count(&cnt)
		if cnt == 0 {
			break
		}
	}
	if err := database.DB.Create(&dc).Error; err != nil {
		return nil, err
	}
	return &dc, nil
}

// generateUserCode 生成 XXXX-XXXX 形态的短码
func generateUserCode() string {
	raw := utils.RandomBytes(deviceUserCodeDigits)
	total := len(userCodeAlphabet)
	s := make([]byte, deviceUserCodeDigits)
	for i, b := range raw {
		s[i] = userCodeAlphabet[int(b)%total]
	}
	str := string(s)
	return str[:4] + "-" + str[4:]
}

// NormalizeUserCode 规整用户输入的短码：去掉空白与分隔符并转大写，输出 XXXX-XXXX
func NormalizeUserCode(input string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(input) {
		if r == '-' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) != deviceUserCodeDigits {
		return s
	}
	return s[:4] + "-" + s[4:]
}

// FindPendingDeviceByUserCode 按短码查找有效的待授权设备码会话
func FindPendingDeviceByUserCode(userCode string) (*models.DeviceCode, error) {
	if userCode == "" {
		return nil, errors.New("请输入设备码")
	}
	var dc models.DeviceCode
	if err := database.DB.Where("user_code = ?", NormalizeUserCode(userCode)).First(&dc).Error; err != nil {
		return nil, errors.New("设备码无效")
	}
	if time.Now().After(dc.ExpiresAt) {
		return nil, errors.New("设备码已过期，请在应用中重新发起登录")
	}
	if dc.Status != models.DeviceStatusPending {
		return nil, errors.New("该设备码已处理")
	}
	return &dc, nil
}

// ApproveDeviceCode 批准设备码会话（幂等：仅 pending 状态可批准）
func ApproveDeviceCode(userCode string, userID uint) (*models.DeviceCode, error) {
	dc, err := FindPendingDeviceByUserCode(userCode)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res := database.DB.Model(&models.DeviceCode{}).
		Where("id = ? AND status = ?", dc.ID, models.DeviceStatusPending).
		Updates(map[string]interface{}{"status": models.DeviceStatusApproved, "user_id": userID, "approved_at": now})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, errors.New("该设备码已处理")
	}
	dc.Status = models.DeviceStatusApproved
	dc.UserID = userID
	dc.ApprovedAt = &now
	return dc, nil
}

// DenyDeviceCode 拒绝设备码会话
func DenyDeviceCode(userCode string) error {
	dc, err := FindPendingDeviceByUserCode(userCode)
	if err != nil {
		return err
	}
	res := database.DB.Model(&models.DeviceCode{}).
		Where("id = ? AND status = ?", dc.ID, models.DeviceStatusPending).
		Update("status", models.DeviceStatusDenied)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("该设备码已处理")
	}
	return nil
}

// DevicePollResult 设备轮询结果
type DevicePollResult struct {
	Status string // pending / approved / denied / expired / slow_down
	Code   *models.DeviceCode
}

// PollDeviceCode 设备轮询：按 RFC 8628 语义返回状态。
//   - 未到期且未批准 → pending（错误响应 authorization_pending）
//   - 轮询过快 → slow_down（客户端应增大间隔后重试）
//   - approved → 原子消费（一次性），返回记录供签发令牌
func PollDeviceCode(app *models.App, deviceCode string) (*DevicePollResult, error) {
	if deviceCode == "" {
		return nil, errors.New("缺少 device_code")
	}
	var dc models.DeviceCode
	if err := database.DB.Where("device_code = ? AND app_id = ?", deviceCode, app.AppID).First(&dc).Error; err != nil {
		return nil, errors.New("device_code 无效")
	}
	now := time.Now()
	// 轮询节流：距上次轮询过近直接 slow_down（不重置计时，避免恶意快轮询永久卡死窗口）
	if now.Sub(dc.LastPolledAt) < deviceSlowDownThreshold {
		return &DevicePollResult{Status: "slow_down", Code: &dc}, nil
	}
	database.DB.Model(&dc).Update("last_polled_at", now)

	if now.After(dc.ExpiresAt) {
		return &DevicePollResult{Status: "expired", Code: &dc}, nil
	}
	switch dc.Status {
	case models.DeviceStatusPending:
		return &DevicePollResult{Status: "pending", Code: &dc}, nil
	case models.DeviceStatusDenied:
		return &DevicePollResult{Status: "denied", Code: &dc}, nil
	case models.DeviceStatusApproved:
		// 原子消费：防止并发轮询把同一授权取走两次
		res := database.DB.Model(&models.DeviceCode{}).
			Where("id = ? AND status = ?", dc.ID, models.DeviceStatusApproved).
			Update("status", models.DeviceStatusConsumed)
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected == 0 {
			return &DevicePollResult{Status: "pending", Code: &dc}, nil
		}
		return &DevicePollResult{Status: "approved", Code: &dc}, nil
	default:
		// consumed / 未知状态：保持 pending 语义，客户端持续轮询直至过期，
		// 避免把「已取走授权」误报成硬错误打断重试逻辑
		return &DevicePollResult{Status: "pending", Code: &dc}, nil
	}
}
