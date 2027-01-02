package services

import (
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"OauthGo/database"
	"OauthGo/models"
	"OauthGo/utils"

	goldap "github.com/go-ldap/ldap/v3"
)

// ldapDial 带超时的测试用 LDAP 连接
func ldapDial(t *testing.T, addr string) *goldap.Conn {
	t.Helper()
	conn, err := goldap.DialURL("ldap://"+addr, goldap.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}))
	if err != nil {
		t.Fatalf("连接 LDAP %s 失败: %v", addr, err)
	}
	return conn
}

func startTestLDAPServer(t *testing.T, baseDN string) (addr string, stop func()) {
	t.Helper()
	port := ldapTestPort()
	_ = SetSetting("ldap_server_enabled", "1")
	_ = SetSetting("ldap_server_port", strconv.Itoa(port))
	_ = SetSetting("ldap_server_base_dn", baseDN)
	StartLDAPServer()

	// 等待监听就绪
	addr = fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := goldap.DialURL("ldap://"+addr, goldap.DialWithDialer(&net.Dialer{Timeout: 500 * time.Millisecond}))
		if err == nil {
			_ = conn.UnauthenticatedBind("")
			_ = conn.Close()
			return addr, func() { StopLDAPServer() }
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("LDAP 服务未监听: %s", addr)
	return "", func() {}
}

// ldapTestPort 从高位随机偏移取测试端口（避开主服务与其他测试）
func ldapTestPort() int {
	base := 23890
	for i := 0; i < 40; i++ {
		p := base + i
		if !portInUse(p) {
			return p
		}
	}
	return base
}

func portInUse(port int) bool {
	conn, err := goldap.DialURL(fmt.Sprintf("ldap://127.0.0.1:%d", port), goldap.DialWithDialer(&net.Dialer{Timeout: 300 * time.Millisecond}))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ptrTime 测试辅助：time → *time.Time
func ptrTime(t time.Time) *time.Time { return &t }

func ldapTestUser(t *testing.T) models.User {
	t.Helper()
	username := "ldap" + utils.RandomString(8)
	hash, _ := utils.HashPassword(testLDAPPassword)
	user := models.User{
		Username: username, Nickname: "LDAP 用户",
		Password: hash, PasswordSet: true, Role: "user",
		Email: username + "@ldap.test",
	}
	if err := database.DB.Create(&user).Error; err != nil {
		t.Fatalf("创建 LDAP 测试用户失败: %v", err)
	}
	return user
}

const testLDAPPassword = "ldap-test-pw-123456"

func TestLDAPServerBindAndSearch(t *testing.T) {
	baseDN := "dc=ldaptest,dc=local"
	user := ldapTestUser(t)
	addr, stop := startTestLDAPServer(t, baseDN)
	defer stop()
	t.Cleanup(func() {
		database.DB.Where("username = ?", user.Username).Delete(&models.User{})
	})

	t.Run("bind with correct password", func(t *testing.T) {
		conn := ldapDial(t, addr)
		defer conn.Close()
		dn := fmt.Sprintf("uid=%s,ou=users,%s", user.Username, baseDN)
		if err := conn.Bind(dn, testLDAPPassword); err != nil {
			t.Fatalf("正确密码 bind 应成功: %v", err)
		}
	})

	t.Run("bind with wrong password rejected", func(t *testing.T) {
		conn := ldapDial(t, addr)
		defer conn.Close()
		dn := fmt.Sprintf("uid=%s,ou=users,%s", user.Username, baseDN)
		if err := conn.Bind(dn, "wrong-password"); err == nil {
			t.Fatal("错误密码 bind 应失败")
		}
	})

	t.Run("bind outside baseDN rejected", func(t *testing.T) {
		conn := ldapDial(t, addr)
		defer conn.Close()
		if err := conn.Bind(fmt.Sprintf("uid=%s,ou=other,%s", user.Username, baseDN), testLDAPPassword); err == nil {
			t.Fatal("baseDN 外的 DN bind 应失败")
		}
	})

	t.Run("anonymous search rejected", func(t *testing.T) {
		conn := ldapDial(t, addr)
		defer conn.Close()
		if err := conn.UnauthenticatedBind(""); err != nil {
			t.Fatalf("匿名 bind 应成功（RFC 4513）: %v", err)
		}
		search := goldap.NewSearchRequest(baseDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false,
			"(objectClass=*)", []string{"uid"}, nil)
		if _, err := conn.Search(search); err == nil {
			t.Fatal("匿名 search 应被拒绝")
		}
	})

	t.Run("authenticated search returns user", func(t *testing.T) {
		conn := ldapDial(t, addr)
		defer conn.Close()
		dn := fmt.Sprintf("uid=%s,ou=users,%s", user.Username, baseDN)
		if err := conn.Bind(dn, testLDAPPassword); err != nil {
			t.Fatalf("bind 失败: %v", err)
		}
		search := goldap.NewSearchRequest(
			"ou=users,"+baseDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false,
			fmt.Sprintf("(uid=%s)", user.Username), []string{"uid", "cn", "mail", "objectClass"}, nil)
		res, err := conn.Search(search)
		if err != nil {
			t.Fatalf("search 失败: %v", err)
		}
		if len(res.Entries) != 1 {
			t.Fatalf("应命中 1 条用户条目: %d", len(res.Entries))
		}
		e := res.Entries[0]
		if e.GetAttributeValue("uid") != user.Username {
			t.Fatalf("uid 不符: %v", e.Attributes)
		}
		if e.GetAttributeValue("cn") != "LDAP 用户" || e.GetAttributeValue("mail") != user.Email {
			t.Fatalf("cn/mail 不符: %v", e.Attributes)
		}
	})

	t.Run("root DSE and subtree search", func(t *testing.T) {
		conn := ldapDial(t, addr)
		defer conn.Close()
		dn := fmt.Sprintf("uid=%s,ou=users,%s", user.Username, baseDN)
		if err := conn.Bind(dn, testLDAPPassword); err != nil {
			t.Fatalf("bind 失败: %v", err)
		}
		// 全树搜索应含目录根 / ou=users / 用户条目
		search := goldap.NewSearchRequest(baseDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false,
			"(objectClass=*)", []string{"objectClass"}, nil)
		res, err := conn.Search(search)
		if err != nil {
			t.Fatalf("全树搜索失败: %v", err)
		}
		if len(res.Entries) < 3 {
			t.Fatalf("全树应至少 3 条（根/ou=users/用户）: %d", len(res.Entries))
		}
	})

	t.Run("banned user bind rejected immediately", func(t *testing.T) {
		ban := models.Ban{Kind: "user", Target: strconv.FormatUint(uint64(user.ID), 10), Reason: "ldap-test", CreatedBy: user.ID, ExpiresAt: ptrTime(time.Now().Add(time.Hour))}
		database.DB.Create(&ban)
		InvalidateBanCache() // 绕过 CreateBan 直接造记录后手动失效缓存
		defer func() {
			database.DB.Where("kind = ? AND target = ?", "user", ban.Target).Delete(&models.Ban{})
			InvalidateBanCache()
		}()
		conn := ldapDial(t, addr)
		defer conn.Close()
		dn := fmt.Sprintf("uid=%s,ou=users,%s", user.Username, baseDN)
		if err := conn.Bind(dn, testLDAPPassword); err == nil {
			t.Fatal("封禁用户 bind 应失败")
		}
	})
}
