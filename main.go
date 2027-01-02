package main

import (
	"log"
	"strings"

	"OauthGo/config"
	"OauthGo/database"
	"OauthGo/router"
	"OauthGo/services"
)

func main() {
	config.Load()
	if strings.TrimSpace(config.AppConfig.Host) == "" {
		log.Println("[WARN] 未配置 HOST：第三方登录回调地址与 OIDC issuer 将回退为 http://localhost:8080，" +
			"公网部署请设置 HOST（如 https://oauth.example.com），否则第三方登录回跳会失败")
	}
	database.Init()
	services.InitSettings()
	// 解析 JWT 签名密钥（环境变量优先，否则生成并持久化）
	if err := services.EnsureJWTKey(); err != nil {
		log.Fatalf("JWT 签名密钥初始化失败: %v", err)
	}
	// 预热 OIDC 签名密钥：首次使用会在请求路径里生成并持久化 RSA 私钥，
	// 放到启动阶段可以避免首个授权请求的额外延迟，也避免在事务中写系统设置。
	if _, err := services.EnsureOAuthSigningKey(); err != nil {
		log.Printf("[WARN] OIDC 签名密钥初始化失败: %v", err)
	}

	r := router.Setup()
	// LDAP 目录服务端（对外提供 bind + search）：按系统设置启动，设置变更时由
	// settings 更新流程重启（services.StartLDAPServer）
	services.StartLDAPServer()
	log.Println("OauthGo Powered By xiaoman1221")
	log.Println("OauthGo [https://github.com/xiaoman1221/OauthGo]")
	log.Printf("OauthGo 服务已启动: %s", config.AppConfig.Host)
	if err := r.Run(":" + config.AppConfig.Port); err != nil {
		log.Fatalf("服务启动失败: %v", err)
	}
}
