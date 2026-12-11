package services

import (
	"sort"
	"sync"
	"time"
)

// ExpiringStore 进程内带 TTL 与容量上限的键值存储。
//
// 此前项目里有 5 份逐行复制的「map + RWMutex + init() 起 goroutine 清理」实现
// （providers/state.go、appSessionStore、bindSessionStore、oauthCtxStore、
// passkeySessionStore），行为一致却互不相干。统一到这里之后：
//
//   - TTL 挂在每条记录上，同一个 store 可以承载不同生命周期的会话；
//   - 不在包初始化时启动 goroutine：过期记录在读写时惰性清理，每写入
//     storeSweepEvery 条再全量扫一遍，容量触顶时淘汰最旧的一批；
//   - 容量上限是必需的：/authorize 无需认证即可创建授权上下文，
//     没有上限时可以被刷爆内存。
type ExpiringStore[T any] struct {
	mu      sync.Mutex
	items   map[string]storeEntry[T]
	ttl     time.Duration
	maxSize int
	sets    int
}

type storeEntry[T any] struct {
	val       T
	expiresAt time.Time
}

const (
	// storeSweepEvery 每写入多少条触发一次过期清理
	storeSweepEvery = 128
	// storeMinMaxSize 容量下限，防止调用方传入不合理的值
	storeMinMaxSize = 16
)

// NewExpiringStore 创建存储。defaultTTL 用于 Set 未显式指定 TTL 的场景，
// maxSize 为容量上限（超出时淘汰最旧记录）。
func NewExpiringStore[T any](defaultTTL time.Duration, maxSize int) *ExpiringStore[T] {
	if maxSize < storeMinMaxSize {
		maxSize = storeMinMaxSize
	}
	return &ExpiringStore[T]{
		items:   make(map[string]storeEntry[T]),
		ttl:     defaultTTL,
		maxSize: maxSize,
	}
}

// Set 写入一条记录；ttl <= 0 时使用 store 的默认 TTL。
func (s *ExpiringStore[T]) Set(key string, val T, ttl time.Duration) {
	if key == "" {
		return
	}
	if ttl <= 0 {
		ttl = s.ttl
	}
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	s.items[key] = storeEntry[T]{val: val, expiresAt: now.Add(ttl)}
	s.sets++
	switch {
	case len(s.items) >= s.maxSize:
		s.evictLocked(now)
	case s.sets%storeSweepEvery == 0:
		s.sweepLocked(now)
	}
}

// Get 读取记录（不删除）。
func (s *ExpiringStore[T]) Get(key string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, ok := s.items[key]
	if !ok {
		var zero T
		return zero, false
	}
	if time.Now().After(item.expiresAt) {
		delete(s.items, key)
		var zero T
		return zero, false
	}
	return item.val, true
}

// Take 读取并删除记录（一次性令牌语义）。
func (s *ExpiringStore[T]) Take(key string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, ok := s.items[key]
	if !ok {
		var zero T
		return zero, false
	}
	delete(s.items, key)
	if time.Now().After(item.expiresAt) {
		var zero T
		return zero, false
	}
	return item.val, true
}

// Delete 删除记录。
func (s *ExpiringStore[T]) Delete(key string) {
	s.mu.Lock()
	delete(s.items, key)
	s.mu.Unlock()
}

// Len 返回当前记录数（含尚未清理的过期项，用于观测与测试）。
func (s *ExpiringStore[T]) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

// Sweep 立即清理过期记录（主要供测试使用）。
func (s *ExpiringStore[T]) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(time.Now())
}

func (s *ExpiringStore[T]) sweepLocked(now time.Time) {
	for k, item := range s.items {
		if now.After(item.expiresAt) {
			delete(s.items, k)
		}
	}
}

// evictLocked 先清理过期项；仍然触顶时按到期时间淘汰最旧的 1/8。
func (s *ExpiringStore[T]) evictLocked(now time.Time) {
	s.sweepLocked(now)
	if len(s.items) < s.maxSize {
		return
	}

	type keyed struct {
		key       string
		expiresAt time.Time
	}
	all := make([]keyed, 0, len(s.items))
	for k, item := range s.items {
		all = append(all, keyed{key: k, expiresAt: item.expiresAt})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].expiresAt.Before(all[j].expiresAt) })

	drop := len(all) / 8
	if drop < 1 {
		drop = 1
	}
	for _, item := range all[:drop] {
		delete(s.items, item.key)
	}
}
