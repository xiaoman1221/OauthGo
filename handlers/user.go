package handlers

import (
	"strconv"
	"strings"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ListUsers 用户列表（管理员）
func ListUsers(c *gin.Context) {
	page, pageSize := utils.ParsePagination(c)

	var total int64
	var users []models.User
	database.DB.Model(&models.User{}).Count(&total)
	database.DB.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&users)

	utils.Success(c, gin.H{"list": users, "total": total})
}

// CreateUserRequest 管理员创建用户请求
type CreateUserRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Role     string `json:"role"`
}

// CreateUser 创建用户（管理员）
func CreateUser(c *gin.Context) {
	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误："+err.Error())
		return
	}
	if req.Role == "" {
		req.Role = "user"
	}
	if req.Role != "admin" && req.Role != "user" {
		utils.FailBadRequest(c, "角色不合法（admin / user）")
		return
	}
	if req.Email != "" && !utils.IsValidEmail(strings.TrimSpace(req.Email)) {
		utils.FailBadRequest(c, "邮箱格式不正确")
		return
	}
	if req.Phone != "" && !utils.IsValidPhone(strings.TrimSpace(req.Phone)) {
		utils.FailBadRequest(c, "手机号格式不正确")
		return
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

	user := models.User{
		Username:    req.Username,
		Nickname:    req.Username,
		Password:    hash,
		PasswordSet: true,
		Email:       req.Email,
		Phone:       req.Phone,
		Role:        req.Role,
	}
	if err := database.DB.Create(&user).Error; err != nil {
		utils.FailInternal(c, "创建用户失败")
		return
	}
	utils.Success(c, user)
}

// UpdateUser 更新用户信息（管理员）
func UpdateUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Role     string `json:"role"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	var user models.User
	if err := database.DB.First(&user, id).Error; err != nil {
		utils.FailNotFound(c, "用户不存在")
		return
	}

	updates := map[string]interface{}{}
	if req.Username != "" {
		var cnt int64
		database.DB.Model(&models.User{}).Where("username = ? AND id != ?", req.Username, user.ID).Count(&cnt)
		if cnt > 0 {
			utils.FailBadRequest(c, "用户名已被使用")
			return
		}
		updates["username"] = req.Username
	}
	if req.Email != "" {
		var cnt int64
		database.DB.Model(&models.User{}).Where("email = ? AND id != ?", req.Email, user.ID).Count(&cnt)
		if cnt > 0 {
			utils.FailBadRequest(c, "邮箱已被其他账号使用")
			return
		}
		updates["email"] = req.Email
	}
	if req.Role != "" && req.Role != user.Role {
		if req.Role != "admin" && req.Role != "user" {
			utils.FailBadRequest(c, "角色不合法（admin / user）")
			return
		}
		// 不能把最后一个管理员降级，否则系统将无人可管理
		if user.Role == "admin" && req.Role != "admin" {
			var admins int64
			database.DB.Model(&models.User{}).Where("role = ?", "admin").Count(&admins)
			if admins <= 1 {
				utils.FailBadRequest(c, "不能降级最后一个管理员")
				return
			}
		}
		updates["role"] = req.Role
		// 角色变更后旧令牌立即失效（降级不能靠 24 小时过期才生效）
		updates["token_version"] = gorm.Expr("token_version + 1")
	}
	if req.Password != "" {
		hash, err := utils.HashPassword(req.Password)
		if err != nil {
			utils.FailInternal(c, "密码加密失败")
			return
		}
		updates["password"] = hash
		updates["password_set"] = true
		updates["token_version"] = gorm.Expr("token_version + 1")
		// 重置密码后吊销该用户全部登录会话
		services.DeleteUserSessions(uint(id))
	}
	if len(updates) == 0 {
		utils.FailBadRequest(c, "没有需要更新的字段")
		return
	}

	if err := database.DB.Model(&user).Updates(updates).Error; err != nil {
		utils.FailInternal(c, "更新用户失败")
		return
	}
	// Updates(map) 不回填结构体，重查后返回真实结果
	if err := database.DB.First(&user, user.ID).Error; err != nil {
		utils.FailInternal(c, "更新用户失败")
		return
	}
	utils.Success(c, user)
}

// DeleteUser 删除用户（管理员）
func DeleteUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}

	if current, ok := c.Get("user_id"); ok {
		if uid, ok := current.(uint); ok && uid == uint(id) {
			utils.FailBadRequest(c, "不能删除当前登录的账号")
			return
		}
	}

	var user models.User
	if err := database.DB.First(&user, id).Error; err != nil {
		utils.FailNotFound(c, "用户不存在")
		return
	}
	// 至少保留一个管理员。早期用固定的 id == 1 判断「默认管理员」，
	// 换库 / 数据迁移后这个假设并不成立。
	if user.Role == "admin" {
		var admins int64
		database.DB.Model(&models.User{}).Where("role = ?", "admin").Count(&admins)
		if admins <= 1 {
			utils.FailBadRequest(c, "不能删除最后一个管理员")
			return
		}
	}

	if err := database.DB.Delete(&user).Error; err != nil {
		utils.FailInternal(c, "删除用户失败")
		return
	}

	// 级联清理该用户的第三方绑定、Passkey、登录会话与 OAuth 授权码/令牌
	database.DB.Where("user_id = ?", id).Delete(&models.ProviderAccount{})
	database.DB.Where("user_id = ?", id).Delete(&models.PasskeyCredential{})
	database.DB.Where("user_id = ?", id).Delete(&models.UserSession{})
	database.DB.Where("user_id = ?", id).Delete(&models.OAuthCode{})
	database.DB.Where("user_id = ?", id).Delete(&models.OAuthAccessToken{})
	database.DB.Where("user_id = ?", id).Delete(&models.OAuthRefreshToken{})

	// 名下应用：连同授权码/令牌与登录记录一并清理，避免孤儿数据与残留访问能力
	var apps []models.App
	database.DB.Where("owner_id = ?", id).Find(&apps)
	for _, app := range apps {
		database.DB.Where("app_id = ?", app.ID).Delete(&models.LoginRecord{})
		database.DB.Where("client_id = ?", app.AppID).Delete(&models.OAuthCode{})
		database.DB.Where("client_id = ?", app.AppID).Delete(&models.OAuthAccessToken{})
		database.DB.Where("client_id = ?", app.AppID).Delete(&models.OAuthRefreshToken{})
	}
	database.DB.Where("owner_id = ?", id).Delete(&models.App{})
	utils.SuccessMsg(c, "删除成功")
}
