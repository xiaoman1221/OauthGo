import org.jetbrains.kotlin.gradle.dsl.JvmTarget
import org.jetbrains.kotlin.gradle.plugin.mpp.apple.XCFramework

// OauthGo 跨三端共享核心（Kotlin Multiplatform，零第三方依赖）
//
// 目标平台：
//   - JVM：仅用于本地/CI 运行 commonTest（RFC 向量回归），不发布
//   - Android：发布到 Maven（https://m2.1v.fit/releases）
//   - iOS：Kotlin/Native framework，CI (macOS) 产出 OauthGoCore.xcframework
//   - HarmonyOS：由 CPF-KMP-CMP 工具链（KMP OHOS Support 插件）补齐鸿蒙目标后编译，
//     见 sdk/harmony/README.md；本机/常规 CI 不启用
plugins {
    kotlin("multiplatform") version "2.2.20"
    // AGP 9 起为 KMP 专用插件（com.android.library 与 KMP 不再兼容）
    id("com.android.kotlin.multiplatform.library") version "9.1.1"
    id("maven-publish")
}

group = "com.manjiuqi.oauthgo"
version = "1.10.0"

kotlin {
    // 本地/CI 回归测试目标（不发布）
    jvm {
        compilerOptions {
            jvmTarget.set(JvmTarget.JVM_17)
        }
    }

    // AGP KMP 插件：android {} 块同时声明目标与配置
    android {
        namespace = "com.manjiuqi.oauthgo.core"
        compileSdk = 36
        minSdk = 21
        compilerOptions {
            jvmTarget.set(JvmTarget.JVM_17)
        }
    }

    // XCFramework DSL：注册合成任务 assembleXCFramework（iOS 工作流产出 OauthGoCore.xcframework 用）
    val xcframework = XCFramework("OauthGoCore")
    listOf(iosArm64(), iosSimulatorArm64(), iosX64()).forEach { target ->
        target.binaries.framework {
            baseName = "OauthGoCore"
            xcframework.add(this)
        }
    }

    // ---- 鸿蒙：在装有 CPF-KMP-CMP 工具链（Android Studio 插件 KMP OHOS Support）
    //      且配置 local.deveco.path 的环境取消注释 ----
    // ohosArm64()

    sourceSets {
        commonTest.dependencies {
            implementation(kotlin("test"))
        }
    }
}

// 发布配置：Reposilite（m2.1v.fit）。凭据通过环境变量注入，禁止写入仓库：
//   ORG_GRADLE_PROJECT_oauthgoMavenUser / ORG_GRADLE_PROJECT_oauthgoMavenPass
publishing {
    repositories {
        maven {
            name = "OauthGoReleases"
            url = uri("https://m2.1v.fit/releases")
            credentials {
                username = findProperty("oauthgoMavenUser") as String?
                password = findProperty("oauthgoMavenPass") as String?
            }
        }
    }
}
