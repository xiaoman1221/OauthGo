package handlers_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"
)

// 应用审核全链路测试：后台禁止普通用户创建应用 → 允许创建但需审核 →
// 管理员驳回（含原因）→ 用户修改重新提交 → 审核通过生效 →
// 已通过应用的关键安全配置修改重新进入审核。

func seedTestAdmin(t *testing.T) (models.User, string) {
	t.Helper()
	admin := models.User{
		Username: "adm" + utils.RandomString(6), Nickname: "审核管理员",
		Password: "x", PasswordSet: true, Role: "admin",
	}
	if err := database.DB.Create(&admin).Error; err != nil {
		t.Fatalf("创建管理员失败: %v", err)
	}
	token, err := utils.GenerateToken(admin.ID, admin.Role, admin.TokenVersion)
	if err != nil {
		t.Fatalf("生成 token 失败: %v", err)
	}
	return admin, token
}

func setAppCreateSettings(t *testing.T, createEnabled, reviewRequired string) {
	t.Helper()
	if err := services.SetSetting("user_app_create_enabled", createEnabled); err != nil {
		t.Fatalf("设置 user_app_create_enabled 失败: %v", err)
	}
	if err := services.SetSetting("user_app_review_required", reviewRequired); err != nil {
		t.Fatalf("设置 user_app_review_required 失败: %v", err)
	}
	t.Cleanup(func() {
		// 恢复默认值（禁止创建 / 需审核），避免影响其他测试
		_ = services.SetSetting("user_app_create_enabled", "0")
		_ = services.SetSetting("user_app_review_required", "1")
	})
}

func appRequestJSON(name string) string {
	return fmt.Sprintf(`{"name":"%s","platforms":["web"],"mode":"compat","types":["gitee","wechat"],"domains":"target.example.com"}`, name)
}

func TestUserAppCreateDisabled(t *testing.T) {
	setAppCreateSettings(t, "0", "1")
	user, userToken := testUser(t)
	_, adminToken := seedTestAdmin(t)

	t.Run("普通用户创建被拒绝", func(t *testing.T) {
		code, m := doAuthedJSON(t, http.MethodPost, "/api/apps", appRequestJSON("被禁止的应用"), userToken)
		if code != 403 || !contains(m["message"], "自主创建应用") {
			t.Fatalf("应 403 并提示禁止创建: %d %v", code, m)
		}
		var cnt int64
		database.DB.Model(&models.App{}).Where("owner_id = ?", user.ID).Count(&cnt)
		if cnt != 0 {
			t.Fatalf("不应创建任何应用: %d", cnt)
		}
	})

	t.Run("列表返回 can_create=false", func(t *testing.T) {
		code, m := doAuthedJSON(t, http.MethodGet, "/api/apps", "", userToken)
		if code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("获取列表失败: %d %v", code, m)
		}
		data := m["data"].(map[string]interface{})
		if data["can_create"] != false {
			t.Fatalf("can_create 应为 false: %v", data)
		}
	})

	t.Run("管理员创建不受限", func(t *testing.T) {
		code, m := doAuthedJSON(t, http.MethodPost, "/api/apps", appRequestJSON("管理员直建"), adminToken)
		if code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("管理员创建失败: %d %v", code, m)
		}
		data := m["data"].(map[string]interface{})
		if data["status"] != float64(1) || data["review_status"] != "approved" {
			t.Fatalf("管理员创建应直接启用（免审）: %v", data)
		}
		database.DB.Where("id = ?", uint(data["id"].(float64))).Delete(&models.App{})
	})
}

func TestUserAppReviewFlow(t *testing.T) {
	setAppCreateSettings(t, "1", "1")
	enableTestProviders()
	database.DB.Model(&models.Provider{}).Where("name IN ?", []string{"gitee", "wechat"}).Update("main_site", true)
	_, userToken := testUser(t)
	_, adminToken := seedTestAdmin(t)

	// ---------- 创建 → 待审核且不可用 ----------
	code, m := doAuthedJSON(t, http.MethodPost, "/api/apps", appRequestJSON("审核流应用"), userToken)
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("创建应用失败: %d %v", code, m)
	}
	data := m["data"].(map[string]interface{})
	appID := uint(data["id"].(float64))
	appid := data["appid"].(string)
	appKey := data["app_key"].(string)
	if data["review_status"] != "pending" || data["status"] != float64(0) {
		t.Fatalf("普通用户创建应进入待审核且禁用: %v", data)
	}
	t.Cleanup(func() {
		database.DB.Where("id = ?", appID).Delete(&models.App{})
	})

	// 待审核应用接入接口不可用（status=0 → GetAppByID 拒绝）
	_, body := doGet(t, fmt.Sprintf("/api/connect.php?act=login&appid=%s&appkey=%s&type=gitee&redirect_uri=%s/abc", appid, appKey, testTarget))
	if !contains(body, "不存在") && !contains(body, "禁用") {
		t.Fatalf("待审核应用的接入请求应被拒绝: %s", body)
	}

	// ---------- 列表展示审核状态 ----------
	code, m = doAuthedJSON(t, http.MethodGet, "/api/apps", "", userToken)
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("获取列表失败: %d %v", code, m)
	}
	list := m["data"].(map[string]interface{})["list"].([]interface{})
	var mine map[string]interface{}
	for _, it := range list {
		item := it.(map[string]interface{})
		if item["id"] == data["id"] {
			mine = item
		}
	}
	if mine == nil || mine["review_status"] != "pending" {
		t.Fatalf("列表应展示 pending 状态: %v", mine)
	}

	// ---------- 管理员驳回：缺原因 400，带原因成功 ----------
	code, m = doAuthedJSON(t, http.MethodPost, fmt.Sprintf("/api/apps/%d/review", appID), `{"action":"reject"}`, adminToken)
	if code != 400 || !contains(m["message"], "原因") {
		t.Fatalf("驳回缺原因应 400: %d %v", code, m)
	}
	code, m = doAuthedJSON(t, http.MethodPost, fmt.Sprintf("/api/apps/%d/review", appID),
		`{"action":"reject","note":"回调域名与备案主体不符"}`, adminToken)
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("驳回失败: %d %v", code, m)
	}
	rdata := m["data"].(map[string]interface{})
	if rdata["review_status"] != "rejected" || rdata["review_note"] != "回调域名与备案主体不符" || rdata["status"] != float64(0) {
		t.Fatalf("驳回结果不正确: %v", rdata)
	}

	// ---------- 普通用户无权审核 ----------
	code, m = doAuthedJSON(t, http.MethodPost, fmt.Sprintf("/api/apps/%d/review", appID), `{"action":"approve"}`, userToken)
	if code != 403 {
		t.Fatalf("普通用户审核应 403: %d %v", code, m)
	}

	// ---------- 用户修改后重新提交（回到 pending） ----------
	code, m = doAuthedJSON(t, http.MethodPut, fmt.Sprintf("/api/apps/%d", appID), appRequestJSON("审核流应用2"), userToken)
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("修改应用失败: %d %v", code, m)
	}
	if m["data"].(map[string]interface{})["review_status"] != "pending" {
		t.Fatalf("驳回后修改应回到待审核: %v", m)
	}

	// ---------- 管理员审核通过 → 启用并可用 ----------
	code, m = doAuthedJSON(t, http.MethodPost, fmt.Sprintf("/api/apps/%d/review", appID), `{"action":"approve"}`, adminToken)
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("审核通过失败: %d %v", code, m)
	}
	adata := m["data"].(map[string]interface{})
	if adata["review_status"] != "approved" || adata["status"] != float64(1) {
		t.Fatalf("通过后应 approved 且启用: %v", adata)
	}
	_, body = doGet(t, fmt.Sprintf("/api/connect.php?act=login&appid=%s&appkey=%s&type=gitee&redirect_uri=%s/abc", appid, appKey, testTarget))
	if !contains(body, `"code":0`) {
		t.Fatalf("审核通过后接入应可用: %s", body)
	}
}

func TestAppKeyChangeReReview(t *testing.T) {
	setAppCreateSettings(t, "1", "1")
	enableTestProviders()
	database.DB.Model(&models.Provider{}).Where("name IN ?", []string{"gitee", "wechat"}).Update("main_site", true)
	_, userToken := testUser(t)
	_, adminToken := seedTestAdmin(t)

	// 用户创建 → 管理员通过（进入 approved 态）
	code, m := doAuthedJSON(t, http.MethodPost, "/api/apps", appRequestJSON("重审应用"), userToken)
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("创建应用失败: %d %v", code, m)
	}
	appID := uint(m["data"].(map[string]interface{})["id"].(float64))
	t.Cleanup(func() {
		database.DB.Where("id = ?", appID).Delete(&models.App{})
	})
	code, m = doAuthedJSON(t, http.MethodPost, fmt.Sprintf("/api/apps/%d/review", appID), `{"action":"approve"}`, adminToken)
	if code != 200 || int(m["code"].(float64)) != 0 {
		t.Fatalf("审核通过失败: %d %v", code, m)
	}

	t.Run("仅改名称不触发重审", func(t *testing.T) {
		code, m := doAuthedJSON(t, http.MethodPut, fmt.Sprintf("/api/apps/%d", appID),
			`{"name":"仅改名称","platforms":["web"],"mode":"compat","types":["gitee","wechat"],"domains":"target.example.com"}`, userToken)
		if code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("改名称失败: %d %v", code, m)
		}
		d := m["data"].(map[string]interface{})
		if d["review_status"] != "approved" || d["status"] != float64(1) {
			t.Fatalf("改名称不应触发重审: %v", d)
		}
	})

	t.Run("改回调域名触发重审", func(t *testing.T) {
		code, m := doAuthedJSON(t, http.MethodPut, fmt.Sprintf("/api/apps/%d", appID),
			`{"name":"重审应用","platforms":["web"],"mode":"compat","types":["gitee","wechat"],"domains":"changed.example.com"}`, userToken)
		if code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("改域名失败: %d %v", code, m)
		}
		d := m["data"].(map[string]interface{})
		if d["review_status"] != "pending" || d["status"] != float64(0) {
			t.Fatalf("改回调域名应重新进入待审核: %v", d)
		}
		// 重新审核期间接入不可用
		_, body := doGet(t, fmt.Sprintf("/api/connect.php?act=login&appid=%s&appkey=%s&type=gitee&redirect_uri=%s/abc",
			d["appid"], d["app_key"], testTarget))
		if contains(body, `"code":0`) {
			t.Fatalf("重审期间接入应不可用: %s", body)
		}
	})

	t.Run("管理员修改不触发重审", func(t *testing.T) {
		code, m := doAuthedJSON(t, http.MethodPost, fmt.Sprintf("/api/apps/%d/review", appID), `{"action":"approve"}`, adminToken)
		if code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("审核通过失败: %d %v", code, m)
		}
		code, m = doAuthedJSON(t, http.MethodPut, fmt.Sprintf("/api/apps/%d", appID),
			`{"name":"重审应用","platforms":["web"],"mode":"compat","types":["gitee","wechat"],"domains":"admin-set.example.com"}`, adminToken)
		if code != 200 || int(m["code"].(float64)) != 0 {
			t.Fatalf("管理员修改失败: %d %v", code, m)
		}
		d := m["data"].(map[string]interface{})
		if d["review_status"] != "approved" || d["status"] != float64(1) {
			t.Fatalf("管理员修改不应触发重审: %v", d)
		}
	})
}

// contains 断言辅助：值可能是 string 也可能缺失
func contains(v interface{}, sub string) bool {
	s, ok := v.(string)
	return ok && strings.Contains(s, sub)
}
