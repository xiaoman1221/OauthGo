package services

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"OauthGo/database"
	"OauthGo/models"

	"gorm.io/gorm"
)

// 封禁类型
const (
	BanKindIP   = "ip"
	BanKindUser = "user"
)

// banCache 封禁列表内存缓存，避免每个请求都查库；
// 新建 / 解除封禁时立即失效，正常情况下最多 30 秒延迟生效。
type banCacheT struct {
	sync.RWMutex
	ips      map[string]struct{}
	users    map[string]struct{}
	loadedAt time.Time
	ttl      time.Duration
}

var banCache = &banCacheT{
	ips:   map[string]struct{}{},
	users: map[string]struct{}{},
	ttl:   30 * time.Second,
}

// IsBanned 判断某类目标是否处于有效封禁
func IsBanned(kind, target string) bool {
	if target == "" {
		return false
	}
	ensureBansFresh()

	banCache.RLock()
	defer banCache.RUnlock()
	switch kind {
	case BanKindIP:
		_, ok := banCache.ips[target]
		return ok
	case BanKindUser:
		_, ok := banCache.users[target]
		return ok
	}
	return false
}

// IsUserBanned 判断用户是否被封禁
func IsUserBanned(userID uint) bool {
	if userID == 0 {
		return false
	}
	return IsBanned(BanKindUser, strconv.FormatUint(uint64(userID), 10))
}

// InvalidateBanCache 封禁变更后立即失效缓存
func InvalidateBanCache() {
	banCache.Lock()
	banCache.loadedAt = time.Time{}
	banCache.Unlock()
}

func ensureBansFresh() {
	banCache.RLock()
	fresh := time.Since(banCache.loadedAt) < banCache.ttl
	banCache.RUnlock()
	if fresh {
		return
	}

	banCache.Lock()
	defer banCache.Unlock()
	if time.Since(banCache.loadedAt) < banCache.ttl {
		return
	}
	var bans []models.Ban
	now := time.Now()
	database.DB.Find(&bans)
	ips := make(map[string]struct{}, len(bans))
	users := make(map[string]struct{}, len(bans))
	for _, b := range bans {
		if !b.Active(now) {
			continue
		}
		switch b.Kind {
		case BanKindIP:
			ips[b.Target] = struct{}{}
		case BanKindUser:
			users[b.Target] = struct{}{}
		}
	}
	banCache.ips, banCache.users, banCache.loadedAt = ips, users, now
}

// CreateBan 新增或更新一条封禁。
// 用户封禁会同时吊销该用户的全部登录凭证（在线会话 + 已签发 JWT）。
func CreateBan(kind, target, reason string, createdBy uint, expiresAt *time.Time) (*models.Ban, error) {
	if kind != BanKindIP && kind != BanKindUser {
		return nil, errors.New("封禁类型不合法（ip / user）")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, errors.New("封禁目标不能为空")
	}
	if kind == BanKindIP && net.ParseIP(target) == nil {
		return nil, errors.New("IP 格式不合法")
	}
	if kind == BanKindUser {
		if _, err := strconv.ParseUint(target, 10, 64); err != nil {
			return nil, errors.New("用户 ID 不合法")
		}
	}

	ban := models.Ban{Kind: kind, Target: target, Reason: reason, CreatedBy: createdBy, ExpiresAt: expiresAt}
	var existing models.Ban
	if err := database.DB.Where("kind = ? AND target = ?", kind, target).First(&existing).Error; err == nil {
		ban.ID = existing.ID
		if err := database.DB.Model(&existing).Updates(map[string]interface{}{
			"reason": reason, "created_by": createdBy, "expires_at": expiresAt,
		}).Error; err != nil {
			return nil, err
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	} else if err := database.DB.Create(&ban).Error; err != nil {
		return nil, err
	}

	if kind == BanKindUser {
		if uid, err := strconv.ParseUint(target, 10, 64); err == nil {
			DeleteUserSessions(uint(uid))
			database.DB.Model(&models.User{}).Where("id = ?", uid).
				Update("token_version", gorm.Expr("token_version + 1"))
		}
	}

	InvalidateBanCache()
	return &ban, nil
}

// DeleteBan 解除封禁
func DeleteBan(id uint) error {
	if err := database.DB.Delete(&models.Ban{}, id).Error; err != nil {
		return err
	}
	InvalidateBanCache()
	return nil
}

// ListBans 列出全部封禁（含已过期，由前端标注）
func ListBans() ([]models.Ban, error) {
	var list []models.Ban
	if err := database.DB.Order("id desc").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}
