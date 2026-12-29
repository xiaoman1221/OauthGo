package handlers

import (
	"os"
	"strconv"
	"strings"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// platformAccountLabel 根据登录方式返回账号标识名称
func platformAccountLabel(platform string) string {
	switch platform {
	case "qq":
		// QQ 账号唯一标识为 unionid（getUnionId 获取，同一开发者主体下不随 AppID 变化）；
		// 老记录（unionid 权限开通前）回退展示 openid，由 loginAccountLabelValue 处理
		return "QQ UnionID"
	case "wechat", "wechat_miniprogram":
		return "OpenID"
	case "weibo":
		return "微博UID"
	case "gitee":
		return "Gitee UID"
	case "douyin":
		return "抖音OpenID"
	case "baidu":
		return "百度UID"
	case "alipay":
		return "支付宝用户ID"
	case "dingtalk":
		return "钉钉UserID"
	case "wecom":
		return "企业微信UserID"
	case "lark":
		return "飞书OpenID"
	case "infoflow":
		return "如流UID"
	default:
		return "OpenID"
	}
}

// loginAccountLabelValue 返回登录记录账号的展示标签与值
// 有用户名（如 CSV 导入）时优先显示用户名；QQ 优先展示 unionid（存量记录无 unionid 时回退 openid），
// 其余登录方式按标识展示 open_id
func loginAccountLabelValue(r models.LoginRecord) (string, string) {
	if r.Username != "" {
		return "用户名", r.Username
	}
	if r.Platform == "qq" && r.UnionID != "" {
		return platformAccountLabel(r.Platform), r.UnionID
	}
	return platformAccountLabel(r.Platform), r.OpenID
}

// loginRecordItem 登录记录列表项（附带按登录方式展示的用户名字段）
type loginRecordItem struct {
	models.LoginRecord
	UIDLabel string `json:"uid_label"`
	UIDValue string `json:"uid_value"`
}

// loginScope 限定当前用户可见的登录记录：管理员可见全部，普通用户仅可见名下应用产生的记录。
// 此前列表 / 单删 / 批删 / 导出各复制了一份同样的权限判断，导出还漏了状态过滤。
func loginScope(c *gin.Context) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if isAdmin(c) {
			return db
		}
		return db.Where("app_id IN (?)",
			database.DB.Model(&models.App{}).Select("id").Where("owner_id = ?", currentUserID(c)))
	}
}

// ownsApp 判断应用是否属于当前用户
func ownsApp(c *gin.Context, appID uint) bool {
	if appID == 0 {
		return false
	}
	var count int64
	database.DB.Model(&models.App{}).Where("id = ? AND owner_id = ?", appID, currentUserID(c)).Count(&count)
	return count > 0
}

// loginFilters 列表与导出共用的筛选条件
func loginFilters(c *gin.Context, query *gorm.DB) *gorm.DB {
	if appID := strings.TrimSpace(c.Query("app_id")); appID != "" {
		query = query.Where("app_id = ?", appID)
	}
	if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("username LIKE ? OR nickname LIKE ? OR ip LIKE ?", like, like, like)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	return query
}

// ListLoginRecords 登录记录分页查询
func ListLoginRecords(c *gin.Context) {
	page, pageSize := utils.ParsePagination(c)

	query := loginFilters(c, database.DB.Model(&models.LoginRecord{}).Scopes(loginScope(c)))

	var total int64
	query.Count(&total)

	var records []models.LoginRecord
	query.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&records)

	items := make([]loginRecordItem, 0, len(records))
	for _, r := range records {
		label, value := loginAccountLabelValue(r)
		items = append(items, loginRecordItem{LoginRecord: r, UIDLabel: label, UIDValue: value})
	}

	utils.Success(c, gin.H{"list": items, "total": total})
}

// DeleteLoginRecord 删除单条登录记录
func DeleteLoginRecord(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	var rec models.LoginRecord
	if err := database.DB.First(&rec, id).Error; err != nil {
		utils.FailNotFound(c, "记录不存在")
		return
	}

	// 权限校验：非管理员仅能删除属于自己应用的记录
	if !isAdmin(c) && !ownsApp(c, rec.AppID) {
		utils.FailForbidden(c)
		return
	}

	if err := database.DB.Delete(&models.LoginRecord{}, id).Error; err != nil {
		utils.FailInternal(c, "删除失败")
		return
	}
	utils.SuccessMsg(c, "删除成功")
}

// BatchDeleteLoginRecords 批量删除登录记录
func BatchDeleteLoginRecords(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}
	if len(req.IDs) == 0 {
		utils.FailBadRequest(c, "请选择要删除的记录")
		return
	}
	// 去重：重复 ID 会让「记录数 == 请求数」的越权校验误判
	seen := map[uint]bool{}
	ids := make([]uint, 0, len(req.IDs))
	for _, id := range req.IDs {
		if id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		utils.FailBadRequest(c, "请选择要删除的记录")
		return
	}
	req.IDs = ids

	// 非管理员：所选记录必须全部落在自己的数据范围内，否则整批拒绝
	if !isAdmin(c) {
		var count int64
		database.DB.Model(&models.LoginRecord{}).Scopes(loginScope(c)).Where("id IN ?", req.IDs).Count(&count)
		if count != int64(len(req.IDs)) {
			utils.FailForbidden(c)
			return
		}
	}

	if err := database.DB.Delete(&models.LoginRecord{}, req.IDs).Error; err != nil {
		utils.FailInternal(c, "删除失败")
		return
	}
	utils.SuccessMsg(c, "批量删除成功")
}

// newLoginCSVTempFile 创建唯一的临时 CSV 文件（并发导出互不干扰）
func newLoginCSVTempFile() (string, error) {
	tmp, err := os.CreateTemp("", "login_records-*.csv")
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// serveLoginCSV 将登录记录导出为 CSV 并作为附件返回
func serveLoginCSV(c *gin.Context, records []models.LoginRecord) {
	tmpPath, err := newLoginCSVTempFile()
	if err != nil {
		utils.FailInternal(c, "导出失败")
		return
	}
	defer func() { _ = os.Remove(tmpPath) }()

	if err := utils.ExportLoginRecordsToCSV(tmpPath, records); err != nil {
		utils.FailInternal(c, "导出失败")
		return
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=login_records.csv")
	c.File(tmpPath)
}

// ExportLoginRecords CSV 导出登录记录
func ExportLoginRecords(c *gin.Context) {
	query := loginFilters(c, database.DB.Model(&models.LoginRecord{}).Scopes(loginScope(c)))

	var records []models.LoginRecord
	query.Order("id desc").Find(&records)
	serveLoginCSV(c, records)
}
