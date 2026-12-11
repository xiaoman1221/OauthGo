package handlers

import (
	"strconv"
	"strings"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/services"
	"OauthGo/utils"

	"github.com/gin-gonic/gin"
)

// ListBans 封禁列表（管理员，含已过期记录，前端标注）
func ListBans(c *gin.Context) {
	list, err := services.ListBans()
	if err != nil {
		utils.FailInternal(c, "查询失败")
		return
	}
	utils.Success(c, gin.H{"list": list})
}

// CreateBan 新增 / 更新封禁（管理员）。
// kind=ip 按客户端 IP 封禁；kind=user 按用户 ID 封禁（同时吊销该用户全部凭证）。
func CreateBan(c *gin.Context) {
	var req struct {
		Kind          string `json:"kind" binding:"required"`
		Target        string `json:"target" binding:"required"`
		Reason        string `json:"reason"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.FailBadRequest(c, "参数错误：kind / target 必填")
		return
	}

	var expiresAt *time.Time
	if req.ExpiresInDays > 0 {
		t := time.Now().AddDate(0, 0, req.ExpiresInDays)
		expiresAt = &t
	}

	ban, err := services.CreateBan(req.Kind, req.Target, strings.TrimSpace(req.Reason), currentUserID(c), expiresAt)
	if err != nil {
		utils.FailBadRequest(c, err.Error())
		return
	}
	utils.Success(c, ban)
}

// DeleteBan 解除封禁（管理员）
func DeleteBan(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}
	var ban models.Ban
	if err := database.DB.First(&ban, id).Error; err != nil {
		utils.FailNotFound(c, "封禁记录不存在")
		return
	}
	if err := services.DeleteBan(uint(id)); err != nil {
		utils.FailInternal(c, "解除失败")
		return
	}
	utils.SuccessMsg(c, "已解除封禁")
}

// ListWatchedUsers 重点监控账号列表（管理员）。
// 越权访问（403）会自动标记，管理员也可手动标记。
func ListWatchedUsers(c *gin.Context) {
	var users []models.User
	database.DB.Select("id", "username", "nickname", "role", "watched", "watch_reason", "last_denied_at", "updated_at").
		Where("watched = ?", true).
		Order("last_denied_at desc").
		Limit(200).
		Find(&users)
	utils.Success(c, gin.H{"list": users})
}

// UpdateUserWatch 手动设置 / 取消重点监控（管理员）
func UpdateUserWatch(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		utils.FailBadRequest(c, "参数错误")
		return
	}
	var req struct {
		Watched bool   `json:"watched"`
		Reason  string `json:"reason"`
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

	updates := map[string]interface{}{"watched": req.Watched}
	if req.Watched {
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "管理员手动标记"
		}
		updates["watch_reason"] = reason
	} else {
		updates["watch_reason"] = ""
	}
	if err := database.DB.Model(&user).Updates(updates).Error; err != nil {
		utils.FailInternal(c, "保存失败")
		return
	}
	utils.SuccessMsg(c, "已更新")
}
