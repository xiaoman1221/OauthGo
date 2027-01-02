package handlers

import (
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"OauthGo/utils"
)

// SDK 发行信息（应用管理处「SDK 下载」卡片的数据源）。
// 可用环境变量覆盖默认值：
//
//	OAUTHGO_SDK_VERSION —— 默认 1.10.1
//	OAUTHGO_SDK_BASE_URL —— Maven 仓库基础地址，默认 https://m2.1v.fit/releases
const (
	sdkGroup   = "com.manjiuqi.oauthgo"
	sdkVersion = "1.10.1"
	sdkBaseURL = "https://m2.1v.fit/releases"
)

// SDKInfo GET /api/v1/sdk/info —— 公开端点：三平台 SDK 版本与下载方式。
func SDKInfo(c *gin.Context) {
	version := sdkVersion
	if v := os.Getenv("OAUTHGO_SDK_VERSION"); v != "" {
		version = v
	}
	base := sdkBaseURL
	if v := os.Getenv("OAUTHGO_SDK_BASE_URL"); v != "" {
		base = v
	}

	// KMP 产物布局：core（JVM）、core-android（AAR）、core-ios*/core-jvm（klib/jar）。
	// 壳层（平台便利 API）源码随仓库分发：sdk/ios、sdk/android、sdk/harmony。
	// Maven 仓库路径为斜杠分隔的 group（com/manjiuqi/oauthgo），点号形式会导致 Reposilite 404。
	maven := func(artifact string, ext string) string {
		return base + "/" + strings.ReplaceAll(sdkGroup, ".", "/") + "/" + artifact + "/" + version + "/" + artifact + "-" + version + ext
	}
	utils.Success(c, gin.H{
		"version": version,
		"group":   sdkGroup,
		"repo":    base,
		"platforms": gin.H{
			"android": gin.H{
				"label":         "Android（AAR，Kotlin Multiplatform 共享核心 + 平台壳层）",
				"package_name":  "com.manjiuqi.oauthgo.sdk",
				"maven":         sdkGroup + ":core-android:" + version,
				"gradle_line":   "implementation(\"" + sdkGroup + ":core-android:" + version + "\")",
				"download_url":  maven("core-android", ".aar"),
				"source":        "sdk/android（含 Custom Tabs 便利层与 Demo）",
				"min_sdk":       21,
			},
			"ios": gin.H{
				"label":        "iOS（Swift Package，KMP 共享核心 xcframework + 平台壳层）",
				"package_name": "OauthGoSDK",
				"spm_url":      "https://github.com/manjiuqi/OauthGo.git",
				"spm_path":     "sdk/ios",
				"source":       "sdk/ios（ASWebAuthenticationSession 便利层与 Demo）",
				"min_ios":      "13.0",
			},
			"harmonyos": gin.H{
				"label":        "HarmonyOS（HAR，KMP 共享核心互操作包 + ArkTS 壳层）",
				"package_name": "@manjiuqi/oauthgo-sdk",
				"ohpm_line":    "ohpm install @manjiuqi/oauthgo-sdk@" + version,
				"source":       "sdk/harmony（CPF-KMP-CMP 工具链构建说明与 Demo）",
				"min_api":      11,
			},
		},
		"docs": gin.H{
			"quickstart": "/docs#sdk",
			"protocol":   "/docs#protocol",
		},
	})
}
