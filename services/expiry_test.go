package services

import (
	"fmt"
	"testing"
	"time"

	"OauthGo/utils"
)

func TestExpiringStoreTakeAndTTL(t *testing.T) {
	store := NewExpiringStore[int](time.Minute, 32)

	store.Set("a", 1, 0)
	if v, ok := store.Get("a"); !ok || v != 1 {
		t.Fatalf("Get 应命中: %v %v", v, ok)
	}
	if v, ok := store.Take("a"); !ok || v != 1 {
		t.Fatalf("Take 应命中: %v %v", v, ok)
	}
	if _, ok := store.Take("a"); ok {
		t.Fatal("Take 必须是一次性的")
	}

	store.Set("短命", 2, 10*time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if _, ok := store.Get("短命"); ok {
		t.Fatal("过期后不应再命中")
	}
	if n := store.Len(); n != 0 {
		t.Fatalf("读取过期项时应顺带删除，剩余 %d", n)
	}
}

func TestExpiringStoreCapacity(t *testing.T) {
	// 容量下限为 storeMinMaxSize，这里取刚好等于下限的值
	const maxSize = storeMinMaxSize
	store := NewExpiringStore[int](time.Minute, maxSize)
	for i := 0; i < 100; i++ {
		store.Set(fmt.Sprintf("k%d", i), i, time.Minute)
	}
	if n := store.Len(); n > maxSize {
		t.Fatalf("容量上限失效，当前 %d 条（上限 %d）", n, maxSize)
	}
}

func TestAllowAttemptWindow(t *testing.T) {
	key := "test:" + utils.RandomString(8)
	for i := 0; i < 3; i++ {
		if !AllowAttempt(key, 3, time.Minute) {
			t.Fatalf("第 %d 次不应被限流", i+1)
		}
	}
	if AllowAttempt(key, 3, time.Minute) {
		t.Fatal("超过阈值应拒绝")
	}

	ResetAttempts(key)
	if !AllowAttempt(key, 3, time.Minute) {
		t.Fatal("重置后应恢复")
	}
}

func TestPlatformAliases(t *testing.T) {
	cases := []struct {
		typeName string
		mode     string
		want     []string
	}{
		{"wx", ModeCompat, []string{"wx", "wechat"}},
		{"wechat", ModeCompat, []string{"wechat", "wx"}},
		{"qq", ModeCompat, []string{"qq"}},
		{"gitee", ModeRainbow, []string{"gitee"}},
	}
	for _, c := range cases {
		got := platformAliases(c.typeName, c.mode)
		if len(got) != len(c.want) {
			t.Fatalf("platformAliases(%q) = %v, 期望 %v", c.typeName, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("platformAliases(%q) = %v, 期望 %v", c.typeName, got, c.want)
			}
		}
	}
}
