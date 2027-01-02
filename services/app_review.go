package services

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"OauthGo/database"
	"OauthGo/models"
)

// 应用审核：普通用户创建应用、或修改已通过应用的安全相关配置时进入待审核，
// 管理员审核通过后应用才会启用（Status=0 期间所有接入接口天然拒绝服务）。
//
// ReviewStatus 空值语义等同 approved：存量应用与管理员创建的应用不经过审核。

const (
	// AppReviewPending 待审核
	AppReviewPending = "pending"
	// AppReviewApproved 审核通过
	AppReviewApproved = "approved"
	// AppReviewRejected 已驳回
	AppReviewRejected = "rejected"
)

// UserAppCreateEnabled 是否允许普通用户自主创建应用（后台开关，默认禁止）
func UserAppCreateEnabled() bool {
	return GetBoolSetting("user_app_create_enabled", false)
}

// UserAppReviewRequired 普通用户创建的应用是否需要管理员审核（默认需要）
func UserAppReviewRequired() bool {
	return GetBoolSetting("user_app_review_required", true)
}

// reviewSensitiveFields 触发重新审核的安全相关配置（与 AppRequest 对应的存储列）。
// 名称等纯展示字段修改不触发重审。
var reviewSensitiveFields = []string{
	"platforms", "mode", "types", "domains", "schemes",
	"redirect_uris", "cas_services", "enable_refresh", "app_key",
}

// AppNeedsReview 判断本次更新是否包含安全相关配置变更（需重新审核）。
// pending 状态的应用再次编辑保持 pending（无需由本函数判断）。
func AppNeedsReview(old, updated map[string]interface{}) bool {
	for _, f := range reviewSensitiveFields {
		ov, okOld := old[f]
		nv, okNew := updated[f]
		if !okOld || !okNew {
			continue
		}
		if !jsonEqual(ov, nv) {
			return true
		}
	}
	return false
}

// jsonEqual 比较两个任意值（JSON 序列化后比较，兼容 []string 与 string 存储形态）
func jsonEqual(a, b interface{}) bool {
	ab, aerr := json.Marshal(a)
	bb, berr := json.Marshal(b)
	if aerr != nil || berr != nil {
		return false
	}
	return string(ab) == string(bb)
}

// AppReviewNoteText 生成审核结果的展示文案（邮件正文与列表共用）
func AppReviewNoteText(appName, action string, note string) string {
	if action == "approve" {
		return fmt.Sprintf("您的应用「%s」已通过审核并启用。", appName)
	}
	msg := fmt.Sprintf("您的应用「%s」未通过审核。", appName)
	if note != "" {
		msg += "原因：" + note
	}
	return msg
}

// NotifyAppReviewResult 审核结果邮件通知申请用户。
// SMTP 未配置 / 发送失败仅记日志，不影响审核结果本身（列表状态始终可见）。
func NotifyAppReviewResult(app *models.App, approved bool, note string) {
	if app == nil || app.OwnerID == 0 {
		return
	}
	var owner models.User
	if err := database.DB.First(&owner, app.OwnerID).Error; err != nil || owner.Email == "" {
		return
	}
	action := "reject"
	if approved {
		action = "approve"
	}
	subject := "应用审核结果通知"
	body := AppReviewNoteText(app.Name, action, note) +
		fmt.Sprintf("\r\n\r\n应用名称：%s\r\nAppID：%s\r\n审核时间：%s\r\n如对审核结果有疑问，请联系站点管理员。",
			app.Name, app.AppID, time.Now().Format("2006-01-02 15:04:05"))
	go func() {
		if err := SendMail(owner.Email, subject, body); err != nil {
			log.Printf("[WARN] 应用审核邮件发送失败 owner=%d app=%d: %v", owner.ID, app.ID, err)
		}
	}()
}
