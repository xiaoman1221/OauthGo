package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"
)

// seedDeviceApp 创建 REST 模式的 PC 平台应用
func seedDeviceApp(t *testing.T) models.App {
	t.Helper()
	app := models.App{
		Name:     "PC 客户端",
		Platform: services.PlatformPC,
		AppID:    "pc" + utils.RandomString(13),
		AppKey:   utils.RandomString(32),
		Mode:     services.ModeREST,
		Types:    `["gitee"]`,
		Domains:  "target.example.com",
		Schemes:  "demoapp",
		Status:   1,
	}
	if err := database.DB.Create(&app).Error; err != nil {
		t.Fatalf("创建应用失败: %v", err)
	}
	return app
}

// newDeviceCode 签发设备码并把首次轮询时间回拨，绕过 slow_down 节流窗口
func newDeviceCode(t *testing.T, app *models.App, scope string) *models.DeviceCode {
	t.Helper()
	dc, err := services.CreateDeviceAuth(app, scope)
	if err != nil {
		t.Fatalf("签发设备码失败: %v", err)
	}
	database.DB.Model(dc).Update("last_polled_at", time.Now().Add(-services.DevicePollInterval))
	return dc
}

// backdatePoll 把轮询时间回拨，绕过 slow_down 节流窗口
func backdatePoll(dc *models.DeviceCode) {
	database.DB.Model(dc).Update("last_polled_at", time.Now().Add(-services.DevicePollInterval))
}

// TestDeviceCodeLifecycle 设备码全生命周期：签发 → 批准 → 轮询消费 → 一次性
func TestDeviceCodeLifecycle(t *testing.T) {
	app := seedDeviceApp(t)

	dc := newDeviceCode(t, &app, "openid profile")
	if dc.UserCode == "" || !strings.Contains(dc.UserCode, "-") {
		t.Fatalf("user_code 格式不正确: %q", dc.UserCode)
	}

	// 未批准 → pending
	res, err := services.PollDeviceCode(&app, dc.DeviceCode)
	if err != nil || res.Status != "pending" {
		t.Fatalf("未批准时轮询应 pending: %v %s", err, res.Status)
	}

	// 批准
	if _, err := services.ApproveDeviceCode(dc.UserCode, 42); err != nil {
		t.Fatalf("批准失败: %v", err)
	}
	if _, err := services.ApproveDeviceCode(dc.UserCode, 42); err == nil {
		t.Fatalf("重复批准应报错")
	}

	// 批准后轮询 → approved（原子消费）
	backdatePoll(dc)
	res, err = services.PollDeviceCode(&app, dc.DeviceCode)
	if err != nil || res.Status != "approved" {
		t.Fatalf("批准后轮询应 approved: %v %s", err, res.Status)
	}
	if res.Code.UserID != 42 {
		t.Fatalf("批准用户 ID 不正确: %d", res.Code.UserID)
	}

	// 消费后再轮询 → pending（一次性，结果不可重复取走）
	backdatePoll(dc)
	res, err = services.PollDeviceCode(&app, dc.DeviceCode)
	if err != nil || res.Status != "pending" {
		t.Fatalf("消费后轮询应 pending: %v %s", err, res.Status)
	}

	// 拒绝流程
	dc2 := newDeviceCode(t, &app, "")
	if err := services.DenyDeviceCode(dc2.UserCode); err != nil {
		t.Fatalf("拒绝失败: %v", err)
	}
	res, err = services.PollDeviceCode(&app, dc2.DeviceCode)
	if err != nil || res.Status != "denied" {
		t.Fatalf("拒绝后轮询应 denied: %v %s", err, res.Status)
	}
	// 过期
	dc3 := newDeviceCode(t, &app, "")
	database.DB.Model(dc3).Update("expires_at", time.Now().Add(-time.Minute))
	res, err = services.PollDeviceCode(&app, dc3.DeviceCode)
	if err != nil || res.Status != "expired" {
		t.Fatalf("过期后轮询应 expired: %v %s", err, res.Status)
	}

	// 无效设备码 / 错误应用
	if _, err := services.PollDeviceCode(&app, "not-exist"); err == nil {
		t.Fatalf("无效设备码应报错")
	}
	other := seedDeviceApp(t)
	if _, err := services.PollDeviceCode(&other, dc.DeviceCode); err == nil {
		t.Fatalf("跨应用 device_code 应拒绝")
	}
}

// TestDevicePollSlowDown 轮询过快应返回 slow_down
func TestDevicePollSlowDown(t *testing.T) {
	app := seedDeviceApp(t)
	dc, _ := services.CreateDeviceAuth(&app, "")
	res, err := services.PollDeviceCode(&app, dc.DeviceCode)
	if err != nil || res.Status != "slow_down" {
		t.Fatalf("立即轮询应 slow_down: %v %s", err, res.Status)
	}
}

// TestDeviceCodeRESTFlow REST 设备码端到端：authorize → 页面登录批准 → poll → userinfo
func TestDeviceCodeRESTFlow(t *testing.T) {
	app := seedDeviceApp(t)
	user, _ := testUser(t)

	// 1. 设备发起授权
	code, m := doPostJSON(t, "/api/v1/device/authorize",
		fmt.Sprintf(`{"appid":%q,"appkey":%q}`, app.AppID, app.AppKey))
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("设备授权失败: %d %v", code, m)
	}
	data := m["data"].(map[string]interface{})
	dc := data["device_code"].(string)
	uc := data["user_code"].(string)
	if data["verification_uri"].(string) == "" || data["interval"].(float64) <= 0 {
		t.Fatalf("授权响应缺少必要字段: %v", data)
	}

	// 2. 错误密钥应被拒绝
	code, m = doPostJSON(t, "/api/v1/device/authorize",
		fmt.Sprintf(`{"appid":%q,"appkey":"wrong"}`, app.AppID))
	if code != 200 || int(m["code"].(float64)) == 0 {
		t.Fatalf("错误 appkey 不应通过: %d %v", code, m)
	}

	// 3. 浏览器审批：登录 → 确认
	cookie := loginSessionCookie(t, user.Username, testUserPassword)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/device/confirm",
		strings.NewReader(url.Values{"user_code": {uc}, "action": {"approve"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: services.SessionCookieName, Value: cookie})
	testEngine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已确认") {
		t.Fatalf("确认页应返回成功提示: %d %s", w.Code, w.Body.String())
	}

	// 4. 轮询取走授权（第一次立即轮询为 slow_down 也算有效响应；等待超过阈值再轮询）
	database.DB.Model(&models.DeviceCode{}).Where("device_code = ?", dc).
		Update("last_polled_at", time.Now().Add(-services.DevicePollInterval))
	code, m = doPostJSON(t, "/api/v1/device/poll",
		fmt.Sprintf(`{"appid":%q,"appkey":%q,"device_code":%q}`, app.AppID, app.AppKey, dc))
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("轮询失败: %d %v", code, m)
	}
	poll := m["data"].(map[string]interface{})
	if poll["status"] != "ok" {
		t.Fatalf("批准后轮询应 ok: %v", poll)
	}
	loginCode := poll["code"].(string)

	// 5. 授权结果一次性：再次轮询应 pending
	database.DB.Model(&models.DeviceCode{}).Where("device_code = ?", dc).
		Update("last_polled_at", time.Now().Add(-services.DevicePollInterval))
	_, m = doPostJSON(t, "/api/v1/device/poll",
		fmt.Sprintf(`{"appid":%q,"appkey":%q,"device_code":%q}`, app.AppID, app.AppKey, dc))
	if m["data"].(map[string]interface{})["status"] != "pending" {
		t.Fatalf("授权结果应一次性: %v", m)
	}

	// 6. 用 code 换 userinfo（与 REST 协议一致，签名校验）
	sign := services.ComputeSign(map[string]string{"appid": app.AppID, "code": loginCode, "type": "device"}, app.AppKey)
	code, m = doPostJSON(t, "/api/v1/oauth/userinfo",
		fmt.Sprintf(`{"appid":%q,"code":%q,"type":"device","sign":%q}`, app.AppID, loginCode, sign))
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("userinfo 兑换失败: %d %v", code, m)
	}
	info := m["data"].(map[string]interface{})
	if info["nickname"] != user.Username {
		t.Fatalf("userinfo 应返回登录用户昵称: %v", info)
	}
}

// TestDeviceCodeStandardGrant 标准 RFC 8628 grant：/device/authorize → /token(device_code)
func TestDeviceCodeStandardGrant(t *testing.T) {
	app := seedDeviceApp(t)
	app.Mode = services.ModeCompat
	database.DB.Model(&models.App{}).Where("id = ?", app.ID).Update("mode", services.ModeCompat)
	user, _ := testUser(t)

	// 1. /device/authorize（client 凭据）
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/device/authorize",
		strings.NewReader(url.Values{
			"client_id":     {app.AppID},
			"client_secret": {app.AppKey},
			"scope":         {"openid profile"},
		}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	testEngine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("device authorize 应 200: %d %s", w.Code, w.Body.String())
	}
	var authResp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &authResp)
	dc := authResp["device_code"].(string)
	uc := authResp["user_code"].(string)
	if authResp["verification_uri_complete"].(string) == "" {
		t.Fatalf("缺少 verification_uri_complete")
	}

	// 2. 未批准时 token 端点 → authorization_pending
	database.DB.Model(&models.DeviceCode{}).Where("device_code = ?", dc).
		Update("last_polled_at", time.Now().Add(-services.DevicePollInterval))
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(url.Values{
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code": {dc},
		"client_id":   {app.AppID},
		"client_secret": {app.AppKey},
	}.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	testEngine.ServeHTTP(w2, req2)
	if !strings.Contains(w2.Body.String(), "authorization_pending") {
		t.Fatalf("未批准应返回 authorization_pending: %d %s", w2.Code, w2.Body.String())
	}

	// 3. 批准后 token 端点签发令牌
	cookie := loginSessionCookie(t, user.Username, testUserPassword)
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/device/confirm",
		strings.NewReader(url.Values{"user_code": {uc}, "action": {"approve"}}.Encode()))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req3.AddCookie(&http.Cookie{Name: services.SessionCookieName, Value: cookie})
	testEngine.ServeHTTP(w3, req3)

	database.DB.Model(&models.DeviceCode{}).Where("device_code = ?", dc).
		Update("last_polled_at", time.Now().Add(-services.DevicePollInterval))
	w4 := httptest.NewRecorder()
	req4 := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(url.Values{
		"grant_type":    {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code":   {dc},
		"client_id":     {app.AppID},
		"client_secret": {app.AppKey},
	}.Encode()))
	req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	testEngine.ServeHTTP(w4, req4)
	if w4.Code != http.StatusOK || !strings.Contains(w4.Body.String(), "access_token") {
		t.Fatalf("批准后 token 应签发令牌: %d %s", w4.Code, w4.Body.String())
	}

	// 4. 令牌可用（userinfo）
	var tokResp map[string]interface{}
	_ = json.Unmarshal(w4.Body.Bytes(), &tokResp)
	w5 := httptest.NewRecorder()
	req5 := httptest.NewRequest(http.MethodGet, "/userinfo", nil)
	req5.Header.Set("Authorization", "Bearer "+tokResp["access_token"].(string))
	testEngine.ServeHTTP(w5, req5)
	if w5.Code != http.StatusOK || !strings.Contains(w5.Body.String(), user.Username) {
		t.Fatalf("userinfo 应返回用户信息: %d %s", w5.Code, w5.Body.String())
	}
}

// TestDeviceAuthorizeRejects 公共客户端（无 client_secret）不允许发起设备码授权
func TestDeviceAuthorizeRejects(t *testing.T) {
	app := seedDeviceApp(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/device/authorize",
		strings.NewReader(url.Values{"client_id": {app.AppID}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	testEngine.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "invalid_client") {
		t.Fatalf("缺少密钥应 invalid_client: %d %s", w.Code, w.Body.String())
	}
}

// TestDevicePageOAuthSection 设备审批页未登录态应展示第三方登录入口，
// 且账号密码输入框不得被全局大写样式影响（仅设备码输入框大写展示）。
func TestDevicePageOAuthSection(t *testing.T) {
	database.DB.Model(&models.Provider{}).Where("name = ?", "gitee").Updates(map[string]interface{}{
		"enabled": true, "main_site": true,
	})
	app := seedDeviceApp(t)
	dc := newDeviceCode(t, &app, "")

	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/device?user_code="+dc.UserCode, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("审批页应 200: %d", w.Code)
	}
	html := w.Body.String()

	// 第三方登录入口（HTML 属性中 & 转义为 &amp;）
	if !strings.Contains(html, "/api/oauth/gitee/login?device=1&amp;user_code=") {
		t.Fatalf("缺少第三方登录入口链接: %s", html)
	}
	// 账号密码输入框存在
	if !strings.Contains(html, `name="username"`) || !strings.Contains(html, `type="password"`) {
		t.Fatalf("未登录态应包含账号密码输入框")
	}
	// 全局 input 样式不得携带 uppercase（只允许 #user_code 专属规则）
	if i := strings.Index(html, "input{"); i >= 0 && strings.Contains(html[i:], "text-transform:uppercase") {
		// 检查全局 input 规则块内是否有 uppercase（规则块到 } 截断）
		block := html[i:]
		if j := strings.Index(block, "}"); j >= 0 && strings.Contains(block[:j], "text-transform:uppercase") {
			t.Fatalf("input 全局样式不应包含 text-transform:uppercase: %s", block[:j])
		}
	}
	if !strings.Contains(html, "#user_code{text-transform:uppercase}") {
		t.Fatalf("#user_code 应保留大写展示样式")
	}
}

// TestDeviceOAuthLoginInvalidUserCode 无效设备码发起第三方登录应回审批页并提示。
func TestDeviceOAuthLoginInvalidUserCode(t *testing.T) {
	database.DB.Model(&models.Provider{}).Where("name = ?", "gitee").Updates(map[string]interface{}{
		"enabled": true, "main_site": true,
	})
	w := httptest.NewRecorder()
	testEngine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/oauth/gitee/login?device=1&user_code=ZZZZ-ZZZZ", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("应 302 回审批页: %d %s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "/device") || !strings.Contains(loc, "error=") {
		t.Fatalf("应回 /device 并携带 error 参数: %s", loc)
	}

	// 审批页渲染错误信息
	w2 := httptest.NewRecorder()
	u, _ := url.Parse(loc)
	testEngine.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, u.Path+"?"+u.RawQuery, nil))
	if !strings.Contains(w2.Body.String(), "设备码无效") {
		t.Fatalf("审批页应展示设备码错误提示: %s", w2.Body.String())
	}
}

