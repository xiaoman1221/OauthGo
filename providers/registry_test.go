package providers

import "testing"

// TestChannelRegistry 注册表完整性：All / FindMeta / New 三处必须始终一致
func TestChannelRegistry(t *testing.T) {
	metas := All()
	if len(metas) == 0 {
		t.Fatal("渠道注册表为空")
	}

	seen := make(map[string]bool, len(metas))
	for _, m := range metas {
		if seen[m.Name] {
			t.Fatalf("渠道重复注册: %s", m.Name)
		}
		seen[m.Name] = true
		if m.DisplayName == "" || m.IDLabel == "" {
			t.Fatalf("渠道 %s 缺少展示名或主凭据名称", m.Name)
		}

		meta, ok := FindMeta(m.Name)
		if !ok || meta.Name != m.Name {
			t.Fatalf("FindMeta(%s) 与 All() 不一致", m.Name)
		}

		p, err := New(m.Name, Config{})
		if err != nil || p == nil {
			t.Fatalf("New(%s) 失败: %v", m.Name, err)
		}
		if p.Name() != m.Name {
			t.Fatalf("New(%s).Name() = %s", m.Name, p.Name())
		}
	}

	if _, err := New("不存在的渠道", Config{}); err == nil {
		t.Fatal("未知渠道应返回错误")
	}
	if _, ok := FindMeta("不存在的渠道"); ok {
		t.Fatal("未知渠道不应被找到")
	}
}
