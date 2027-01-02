package services

import (
	"os"
	"path/filepath"
	"testing"

	"OauthGo/config"
	"OauthGo/database"
)

// TestMain services 包测试初始化：临时库 + 配置 + 设置
func TestMain(m *testing.M) {
	db := filepath.Join(os.TempDir(), "oauthgo-services-test.db")
	_ = os.Remove(db)
	_ = os.Setenv("DB_PATH", db)
	_ = os.Setenv("PORT", "18082")
	_ = os.Setenv("HOST", "http://localhost:18082")
	_ = os.Setenv("JWT_KEY", "test")
	config.Load()
	database.Init()
	code := m.Run()
	_ = os.Remove(db)
	os.Exit(code)
}
