package main

import (
	"log"

	"OauthGo/config"
	"OauthGo/database"
	"OauthGo/router"
	"OauthGo/services"
)

func main() {
	config.Load()
	database.Init()
	services.InitSettings()
	// 解析 JWT 签名密钥（环境变量优先，否则生成并持久化）
	services.EnsureJWTKey()
	// 预热 OIDC 签名密钥：首次使用会在请求路径里生成并持久化 RSA 私钥，
	// 放到启动阶段可以避免首个授权请求的额外延迟，也避免在事务中写系统设置。
	if _, err := services.EnsureOAuthSigningKey(); err != nil {
		log.Printf("[WARN] OIDC 签名密钥初始化失败: %v", err)
	}

	r := router.Setup()
	log.Println("OauthGo Powered By xiaoman1221")
	log.Println("OauthGo [https://github.com/xiaoman1221/OauthGo]")
	log.Printf("OauthGo 服务已启动: %s", config.AppConfig.Host)
	if err := r.Run(":" + config.AppConfig.Port); err != nil {
		log.Fatalf("服务启动失败: %v", err)
	}
}
