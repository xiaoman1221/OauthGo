package handlers

import (
	"strconv"
	"strings"

	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// ListSettings 获取全部系统设置（按分组返回，含默认值与敏感标记）
func ListSettings(c *gin.Context) {
	current := services.AllSettings()
	defs := models.DefaultSettingDefs()
	byGroup := map[string][]gin.H{}

	for _, def := range defs {
		value := current[def.Key]
		if def.Sensitive && value != "" {
			// 敏感字段回传占位符，避免泄露真实值
			value = "********"
		}
		item := gin.H{
			"key":         def.Key,
			"value":       value,
			"description": def.Description,
			"group":       def.Group,
			"sensitive":   def.Sensitive,
		}
		byGroup[def.Group] = append(byGroup[def.Group], item)
	}
	utils.Success(c, gin.H{"groups": byGroup})
}

// UpdateSettings 批量更新系统设置（key-value）
func UpdateSettings(c *gin.Context) {
	var req struct {
		Items []models.Setting `json:"items" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	// 先整体校验 key 合法，避免「写了一半才发现有非法项」
	valid := models.DefaultSettingDefsMap()
	for _, item := range req.Items {
		if item.Key == "" {
			continue
		}
		if _, ok := valid[item.Key]; !ok {
			utils.FailBadRequest(c, "未知的设置项: "+item.Key)
			return
		}
		if msg := validateSettingValue(item.Key, item.Value); msg != "" {
			utils.FailBadRequest(c, msg)
			return
		}
	}

	for _, item := range req.Items {
		if item.Key == "" {
			continue
		}
		value := item.Value
		// 前端未修改的敏感字段以 ******** 回传，跳过更新
		if value == "********" {
			continue
		}
		if err := services.SetSetting(item.Key, value); err != nil {
			utils.FailInternal(c, "保存设置失败")
			return
		}
		// LDAP 目录服务配置变更：热重启服务端（启停/端口/BaseDN 即时生效）
		if strings.HasPrefix(item.Key, "ldap_server_") {
			services.StartLDAPServer()
		}
	}
	utils.SuccessMsg(c, "保存成功")
}

// validateSettingValue 校验与安全策略相关的设置项取值，避免改出危险配置
func validateSettingValue(key, value string) string {
	switch key {
	case "default_role":
		if v := strings.ToLower(strings.TrimSpace(value)); v != "user" && v != "admin" {
			return "默认注册角色只能是 user 或 admin"
		} else if v == "admin" {
			// 否则开放注册 = 注册即管理员
			return "出于安全考虑，默认注册角色不能设为 admin"
		}
	case "password_min_length":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 6 || n > 72 {
			return "密码最小长度需在 6-72 之间（bcrypt 上限 72 字节）"
		}
	case "code_length":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 4 || n > 12 {
			return "验证码长度需在 4-12 之间"
		}
	case "code_expire_minutes":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > 60 {
			return "验证码有效期需在 1-60 分钟之间"
		}
	case "user_max_apps":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > 1000 {
			return "普通用户应用上限需在 1-1000 之间"
		}
	case "audit_log_retention_days":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > 3650 {
			return "审计日志保留天数需在 1-3650 之间"
		}
	}
	return ""
}

// TestSMTP 发送测试邮件
func TestSMTP(c *gin.Context) {
	var req struct {
		To string `json:"to" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "收件邮箱不能为空")
		return
	}
	if err := services.SendTestMail(req.To); err != nil {
		utils.FailBadRequest(c, "发送失败："+err.Error())
		return
	}
	utils.SuccessMsg(c, "测试邮件已发送")
}

// TestSMS 发送测试短信
func TestSMS(c *gin.Context) {
	var req struct {
		Phone string `json:"phone" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "收件手机号不能为空")
		return
	}
	if err := services.SendTestSMS(req.Phone); err != nil {
		utils.FailBadRequest(c, "发送失败："+err.Error())
		return
	}
	utils.SuccessMsg(c, "测试短信已发送")
}
