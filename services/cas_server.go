package services

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"
)

// CAS 服务端（对外提供 CAS 协议 SSO）：
//
//	GET  /cas/login              未登录渲染登录页；已登录签发 ST 后 302 service?ticket=ST-xxx
//	POST /cas/login              登录页账密提交（本地账密 + LDAP 回退）
//	GET  /cas/logout             单点登出：销毁平台会话并向该会话已发放过 ST 的
//	                             service 逐个 back-channel POST 单点登出通知
//	GET/POST /cas/validate       CAS 1.0 校验（纯文本 yes/no）
//	GET/POST /cas/serviceValidate        CAS 2.0 校验（XML，<cas:user>）
//	GET/POST /cas/p3/serviceValidate     CAS 3.0 校验（XML，含 attributes）
//
// service 白名单来自应用管理：App.CASServices（JSON 数组，逐字节精确匹配）。

// CASTicketTTL Service Ticket 有效期（CAS 规范默认 10 秒，放宽到 30 秒兼容慢客户端）
const CASTicketTTL = 30 * time.Second

// CASServiceTicket 生成并持久化一张 Service Ticket
func CASServiceTicket(userID uint, service, sessionID string) (string, error) {
	id := "ST-" + utils.RandomString(32)
	t := models.CASTicket{
		ID:        id,
		Service:   service,
		UserID:    userID,
		SessionID: sessionID,
		ExpiresAt: time.Now().Add(CASTicketTTL),
	}
	if err := database.DB.Create(&t).Error; err != nil {
		return "", err
	}
	return id, nil
}

// CASValidateService 校验 service 白名单（CAS 规范：service 逐字节精确匹配）
func CASValidateService(service string) bool {
	if strings.TrimSpace(service) == "" {
		return false
	}
	var apps []models.App
	if err := database.DB.Where("status = 1").Find(&apps).Error; err != nil {
		return false
	}
	for _, app := range apps {
		if app.CASServices == "" {
			continue
		}
		var list []string
		if err := json.Unmarshal([]byte(app.CASServices), &list); err != nil {
			continue
		}
		for _, s := range list {
			if s == service {
				return true
			}
		}
	}
	return false
}

// CASConsumeTicket 一次性消费 ST：校验有效期与 service 绑定，成功返回票据并标记已用。
// CAS 规范：validate 必须原子地"校验即作废"，重复校验同一 ST 返回失败。
// 占用采用原子 UPDATE（used=false → true）：并发校验同一 ST 只有一方成功，
// 避免「先查后写」竞态下两张并发请求同时通过一次性校验。
func CASConsumeTicket(id, service string) (*models.CASTicket, *models.User, error) {
	if id == "" || service == "" {
		return nil, nil, fmt.Errorf("缺少票据或 service")
	}
	var t models.CASTicket
	if err := database.DB.Where("id = ?", id).First(&t).Error; err != nil {
		return nil, nil, fmt.Errorf("INVALID_TICKET: ticket %s 不存在", id)
	}
	if t.Used {
		return nil, nil, fmt.Errorf("INVALID_TICKET: ticket %s 已被使用（ST 一次性）", id)
	}
	if time.Now().After(t.ExpiresAt) {
		database.DB.Delete(&t)
		return nil, nil, fmt.Errorf("INVALID_TICKET: ticket %s 已过期", id)
	}
	if t.Service != service {
		// CAS 规范：service 不匹配时不消费票据
		return nil, nil, fmt.Errorf("INVALID_SERVICE: ticket 与 service 不匹配")
	}
	occupy := database.DB.Model(&models.CASTicket{}).
		Where("id = ? AND used = ?", t.ID, false).Update("used", true)
	if occupy.Error != nil {
		return nil, nil, fmt.Errorf("INVALID_TICKET: 票据校验失败")
	}
	if occupy.RowsAffected == 0 {
		return nil, nil, fmt.Errorf("INVALID_TICKET: ticket %s 已被使用（ST 一次性）", id)
	}

	var user models.User
	if err := database.DB.First(&user, t.UserID).Error; err != nil {
		return nil, nil, fmt.Errorf("用户不存在")
	}
	return &t, &user, nil
}

// ---------- 单点登出（Single Sign-Out） ----------

// CASBuildLogoutRequest 构造 CAS Single Sign-Out 的 logoutRequest 表单值
// （Apereo CAS 规范：samlp:LogoutRequest + samlp:SessionIndex）
func CASBuildLogoutRequest(dest, ticketID string) string {
	body := fmt.Sprintf(
		`<samlp:LogoutRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="%s" Version="2.0" IssueInstant="%s" Destination="%s"><samlp:SessionIndex>%s</samlp:SessionIndex></samlp:LogoutRequest>`,
		"LO-"+utils.RandomString(24),
		time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		htmlEscape(dest),
		htmlEscape(ticketID),
	)
	return body
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

// CASSignOutSession 单点登出一个平台会话：向该会话签发过 ST 的全部 service
// back-channel POST 登出通知（异步执行，不阻塞登出主流程）
func CASSignOutSession(sessionID string) {
	if sessionID == "" {
		return
	}
	var tickets []models.CASTicket
	if err := database.DB.Where("session_id = ?", sessionID).Find(&tickets).Error; err != nil {
		return
	}
	casNotifyServices(tickets)
}

// CASSignOutUser 用户级登出（改密 / 封禁 / 一键吊销）：向该用户全部未消费 ST
// 对应的 service 发送登出通知
func CASSignOutUser(userID uint) {
	var tickets []models.CASTicket
	if err := database.DB.Where("user_id = ?", userID).Find(&tickets).Error; err != nil {
		return
	}
	casNotifyServices(tickets)
}

// casNotifyServices 去重 service 后逐个 POST 登出通知（每个 service 只发一次）
func casNotifyServices(tickets []models.CASTicket) {
	if len(tickets) == 0 {
		return
	}
	seen := map[string]string{} // service -> SessionIndex（任取一张未用 ST）
	for _, t := range tickets {
		if _, ok := seen[t.Service]; !ok {
			seen[t.Service] = t.ID
		}
	}
	for service, ticketID := range seen {
		go casPostLogout(service, ticketID)
	}
}

// casPostLogout 向单个 CAS client 的 service 地址 POST logoutRequest 表单。
// back-channel 通知：5 秒超时，失败仅记日志（CAS 规范允许 client 离线）。
func casPostLogout(service, ticketID string) {
	body := CASBuildLogoutRequest(service, ticketID)
	form := url.Values{"logoutRequest": {body}}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.PostForm(service, form)
	if err != nil {
		log.Printf("[WARN] CAS 单点登出通知失败 service=%s: %v", service, err)
		return
	}
	defer resp.Body.Close()
	RecordAudit(AuditEntry{
		Action:  "auth.cas.slo",
		Result:  AuditResultSuccess,
		Resource: "cas",
		Method:  http.MethodPost,
		Path:    service,
		Status:  resp.StatusCode,
		Message: "CAS Single Sign-Out 通知: " + service,
	})
}

// CASCleanupTickets 清理过期与已消费票据（登录时顺带执行，避免无限增长）
func CASCleanupTickets() {
	database.DB.Where("expires_at < ? OR used = ?", time.Now(), true).Delete(&models.CASTicket{})
}
