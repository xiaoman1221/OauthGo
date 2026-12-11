package services

import (
	"sort"
	"sync"
	"time"
)

// attemptLimiter 进程内滑动窗口限流。
//
// 此前只有「发送验证码」有 60 秒冷却，登录、找回密码、校验验证码都没有次数上限：
// 6 位验证码在 10 分钟有效期内可以被无限次尝试，等价于可以重置任意账号密码。
// 这里用不依赖外部存储的滑动窗口兜住这几条入口。
//
// 单实例部署（SQLite）下语义完整；多实例部署时各实例独立计数，
// 效果退化为「每实例 N 次」，仍是有效的暴力破解缓解。
type attemptLimiter struct {
	mu      sync.Mutex
	entries map[string]*attemptEntry
	maxKeys int
	ops     int
}

type attemptEntry struct {
	hits   []time.Time
	window time.Duration
}

const (
	// attemptSweepEvery 每多少次调用触发一次过期 key 清理
	attemptSweepEvery = 256
	// attemptMaxKeys key 数量上限，防御用随机账号/UA 刷爆 map
	attemptMaxKeys = 1 << 16
)

var limiter = &attemptLimiter{entries: make(map[string]*attemptEntry), maxKeys: attemptMaxKeys}

// AllowAttempt 记录一次尝试并返回是否仍在限额内。
// key 为空或参数非法时一律放行（拼错 key 不应该把功能锁死）。
func AllowAttempt(key string, limit int, window time.Duration) bool {
	return limiter.allow(key, limit, window)
}

// ResetAttempts 清空某个 key 的尝试记录（登录成功 / 重新签发验证码时调用）。
func ResetAttempts(key string) {
	limiter.reset(key)
}

func (l *attemptLimiter) allow(key string, limit int, window time.Duration) bool {
	if key == "" || limit <= 0 || window <= 0 {
		return true
	}
	now := time.Now()
	cutoff := now.Add(-window)

	l.mu.Lock()
	defer l.mu.Unlock()

	l.ops++
	if l.ops%attemptSweepEvery == 0 {
		l.sweepLocked(now)
	}

	entry := l.entries[key]
	if entry == nil {
		if len(l.entries) >= l.maxKeys {
			l.evictLocked(now)
		}
		entry = &attemptEntry{window: window}
		l.entries[key] = entry
	}

	// 丢弃窗口之外的记录（原地压缩，避免反复分配）
	kept := entry.hits[:0]
	for _, hit := range entry.hits {
		if hit.After(cutoff) {
			kept = append(kept, hit)
		}
	}
	entry.hits = kept

	if len(entry.hits) >= limit {
		return false
	}
	entry.hits = append(entry.hits, now)
	return true
}

func (l *attemptLimiter) reset(key string) {
	if key == "" {
		return
	}
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

// sweepLocked 删除窗口内已无记录的 key
func (l *attemptLimiter) sweepLocked(now time.Time) {
	for key, entry := range l.entries {
		if len(entry.hits) == 0 || now.Sub(entry.hits[len(entry.hits)-1]) > entry.window {
			delete(l.entries, key)
		}
	}
}

// evictLocked 触顶时淘汰最久未活跃的 1/8 key
func (l *attemptLimiter) evictLocked(now time.Time) {
	type keyed struct {
		key  string
		last time.Time
	}
	all := make([]keyed, 0, len(l.entries))
	for key, entry := range l.entries {
		last := now
		if len(entry.hits) > 0 {
			last = entry.hits[len(entry.hits)-1]
		}
		all = append(all, keyed{key: key, last: last})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].last.Before(all[j].last) })

	drop := len(all) / 8
	if drop < 1 {
		drop = 1
	}
	for _, item := range all[:drop] {
		delete(l.entries, item.key)
	}
}
