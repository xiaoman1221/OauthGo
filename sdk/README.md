# OauthGo 多端接入 SDK

本目录包含 OauthGo 三平台接入 SDK，采用 **Kotlin Multiplatform（KMP）共享核心** 架构：

| 目录 | 平台 | 形态 | 角色 |
|---|---|---|---|
| [`core/`](./core/) | 全平台共享 | KMP 库（JVM jar / Android AAR / iOS klib+xcframework / 鸿蒙互操作包） | **协议编排**：签名、PKCE、JSON 解析、设备码状态机、REST/设备码/OAuth2 客户端（零第三方依赖，`com.manjiuqi.oauthgo:core`） |
| [`ios/`](./ios/) | iOS 13+ | Swift Package | 平台壳层：URLSession 传输、ASWebAuthenticationSession、安全随机数、async/await |
| [`android/`](./android/) | Android 7.0+（API 24+，核心 minSdk 21） | Gradle 库（AAR） | 平台壳层：HttpURLConnection、Custom Tabs、CSPRNG、协程封装 |
| [`harmony/`](./harmony/) | HarmonyOS NEXT（API 11+） | HAR 包 | 平台壳层：@ohos.http、Ability 拉起浏览器、cryptoFramework |

**一套协议代码，三端行为完全一致**：签名算法、PKCE 派生、JSON 解析、错误语义均在共享核心实现，并有 34 个单元测试与 Go 服务端黄金向量逐字节对齐回归（MD5/SHA-256/Base64url/签名）。壳层只做平台能力封装（数百行）。

## 一、获取 SDK

共享核心已发布至 Maven 仓库（Reposilite）**https://m2.1v.fit/releases**，版本 **1.10.1**：

| Artifact | 用途 |
|---|---|
| `com.manjiuqi.oauthgo:core:1.10.1` | JVM（桌面 / 服务端 / 测试） |
| `com.manjiuqi.oauthgo:core-android:1.10.1` | Android AAR |
| `com.manjiuqi.oauthgo:core-iosarm64:1.8.0` 等 | iOS klib（构建 xcframework 用） |

直链示例（应用管理处「多端接入 SDK」卡片同样提供）：`https://m2.1v.fit/releases/com/manjiuqi/oauthgo/core-android/1.10.1/core-android-1.10.1.aar`

平台壳层（浏览器集成等）源码随仓库分发，直接复制对应目录进工程即可（见各平台「基本用法」）。`GET /api/v1/sdk/info` 返回当前版本与全部下载方式，应用管理页的 SDK 卡片即来自该端点。

## 二、通用协议规范（语言无关）

任何语言 / 框架都可以按以下规范直接接入，无需依赖 SDK。

### 1. OAuth2 + PKCE 授权码流程（移动端推荐）

前提：应用 `platform` 为 `ios / android / harmonyos / pc`，已在应用中登记自定义 scheme（如 `myapp`），并将 `myapp://oauth/callback` 加入 OAuth2 回调地址白名单。

```
1. 客户端生成 code_verifier（43~128 位随机串）与 code_challenge = BASE64URL(SHA256(verifier))

2. 打开系统浏览器访问授权端点：
   GET {HOST}/authorize
       ?response_type=code
       &client_id={AppID}
       &redirect_uri=myapp://oauth/callback
       &scope=openid profile
       &state={随机防CSRF值}
       &code_challenge={code_challenge}
       &code_challenge_method=S256

3. 用户完成第三方渠道登录后，服务端 302 回跳：
   myapp://oauth/callback?code={CODE}&state=...
   系统通过自定义 scheme 唤起 App，从回跳 URL 中取出 code / state

4. 用 code 兑换令牌（公共客户端无需 client_secret）：
   POST {HOST}/token
   grant_type=authorization_code
   client_id={AppID}
   code={CODE}
   redirect_uri=myapp://oauth/callback
   code_verifier={code_verifier}

   响应：{ access_token, token_type, expires_in, refresh_token?, id_token?, scope }

5. 获取用户信息：
   GET {HOST}/userinfo
   Authorization: Bearer {access_token}
```

安全要点：
- scheme 回跳**强制要求 PKCE**；授权码即使被浏览器劫持，没有 verifier 也无法兑换；
- `state` 必须校验一致性，防止 CSRF；
- 建议使用系统浏览器（iOS `ASWebAuthenticationSession` / Android Custom Tabs / HarmonyOS 拉起浏览器），不要用内嵌 WebView 渲染第三方登录页（渠道方会封禁）。

### 2. REST 签名流程（兼容彩虹生态）

```
1. 获取跳转登录地址：
   POST {HOST}/api/v1/oauth/login
   { "appid": "{AppID}", "appkey": "{AppKey}", "type": "gitee", "redirect_uri": "myapp://oauth/callback" }
   响应 data.url 即渠道授权页地址，打开它。

2. 用户登录后 302 回 scheme：
   myapp://oauth/callback?type=gitee&code={CODE}&sign={SIGN}

3. 用 code 签名换取用户信息：
   POST {HOST}/api/v1/oauth/userinfo
   { "appid": "{AppID}", "code": "{CODE}", "type": "gitee", "sign": "{SIGN}" }
   sign = md5("appid=...&code=...&type=...&key={AppKey}")   // 参数按 key 升序拼接
```

> REST 模式的 AppKey 需内嵌进 App，存在被逆向提取的风险；仅在无法使用 OAuth2+PKCE 时作为兼容路径使用。

### 3. 设备码流程（RFC 8628，PC 推荐）

标准端点（任何 OAuth2 库可用）：

```
1. 发起设备授权（需要 AppKey，防止跨设备钓鱼）：
   POST {HOST}/device/authorize
   client_id={AppID}&client_secret={AppKey}&scope=openid profile

   响应：{ device_code, user_code, verification_uri, verification_uri_complete, expires_in, interval }

2. 展示 user_code，并打开 verification_uri（或直接打开 verification_uri_complete），
   用户在浏览器中登录并点击「确认登录」。

3. 按 interval 轮询（本服务 5 秒）：
   POST {HOST}/token
   grant_type=urn:ietf:params:oauth:grant-type:device_code
   device_code={device_code}&client_id={AppID}&client_secret={AppKey}

   400 错误码语义：
   authorization_pending → 继续轮询
   slow_down             → 间隔 +5s 重试
   expired_token         → 重新发起
   access_denied         → 用户拒绝，终止
   200                   → { access_token, refresh_token?, id_token? }
```

REST 风格端点（与标准端点共用同一套内部状态机）：

```
POST {HOST}/api/v1/device/authorize  { "appid": "...", "appkey": "..." }
POST {HOST}/api/v1/device/poll       { "appid": "...", "appkey": "...", "device_code": "..." }
→ data.status = pending / slow_down / ok / denied / expired
→ ok 时 data.code 为一次性登录码，用 /api/v1/oauth/userinfo 签名换取用户信息
```

### 4. App 端 scheme 配置要点

| 平台 | scheme 回跳配置 |
|---|---|
| iOS | Xcode → Target → Info → URL Types → URL Schemes 填登记的 scheme |
| Android | Manifest intent-filter：`<data android:scheme="myapp" android:host="oauth" android:path="/callback"/>` |
| HarmonyOS | module.json5 abilities 的 `uris`：scheme/host/path 同上 |
| PC | 设备码无需配置；若用 scheme 唤起，按各平台协议注册自定义协议 |

## 三、SDK 基本用法

三平台公开 API 同构：`OAuth2+PKCE`（推荐）/ `REST 签名`（兼容）/ `设备码`（PC）三种模式。

### Android（Kotlin，Gradle）

```kotlin
// 1) 引入依赖（共享核心走 Maven，壳层源码复制 sdk/android/oauthgo 目录）
dependencies {
    implementation("com.manjiuqi.oauthgo:core-android:1.10.1")
}

// 2) 构建（sdk/android/oauthgo 源码），Manifest 配置 scheme intent-filter
val client = OauthGoClient(context, OauthGoConfig(
    host = "https://sso.example.com",
    appID = "YOUR_APPID",
    appKey = "",                 // OAuth2+PKCE 公共客户端留空；REST / 设备码模式填入
    scheme = "myapp"
))

// 3) OAuth2 + PKCE：拉起 Custom Tabs，onNewIntent 把回跳 URI 交给 SDK
val session = client.startOAuth2Login(this, listOf("openid", "profile"))
println(session.userinfo?.nickname)

// 4) 设备码（PC / 无 scheme 场景）
val s2 = client.deviceLogin()    // 打开审批页 → 阻塞轮询 → 返回会话
```

详见 [`android/README.md`](./android/README.md)。

### iOS（Swift，SPM）

```swift
// Package.swift: binaryTarget OauthGoCore.xcframework（./prepare.sh 或 CI 产出）
let client = OauthGoClient(config: OauthGoConfig(
    host: "https://sso.example.com",
    appID: "YOUR_APPID",
    appKey: "",                  // OAuth2+PKCE 留空
    scheme: "myapp"))

// OAuth2 + PKCE：系统浏览器全自动（回跳由 ASWebAuthenticationSession 捕获）
let session = try await client.presentOAuth2Login(scopes: ["openid", "profile"])
print(session.userinfo?.nickname ?? "")

// 设备码
let s2 = try await client.deviceLogin()   // 打开 verification_uri_complete → 自动轮询
```

详见 [`ios/README.md`](./ios/README.md)。

### HarmonyOS（ArkTS，HAR）

```ts
// oh-package.json5: "@manjiuqi/oauthgo-sdk"（共享核心鸿蒙产物由 CPF 工具链构建，见下）
import { OauthGoClient, OauthGoConfig } from '@manjiuqi/oauthgo-sdk'

const config: OauthGoConfig = {
  host: 'https://sso.example.com', appID: 'YOUR_APPID', appKey: '', scheme: 'myapp'
}
const client = new OauthGoClient(this.context, config)

// OAuth2 + PKCE：拉起浏览器，EntryAbility.onNewWant 把 want.uri 交给 handleOAuth2Callback
const session = await client.handleOAuth2Callback(want.uri, pendingRequest!)

// 设备码
const s2 = await client.deviceLogin(['openid', 'profile'], (code) => console.info('设备码: ' + code))
```

**HarmonyOS 构建说明**：共享核心鸿蒙产物由华为 CPF-KMP-CMP 工具链编译（上游 KMP 2.2.21 / 适配版 2.2.21-1.3.0；DevEco 安装「KMP OHOS Support」插件，在 `sdk/core` 的 `build.gradle.kts` 中取消 ohosArm64 注释并启用 CPF Maven 仓 `https://maven.eazytec-cloud.com/nexus/repository/maven-releases/`）。产物以 OHPM 包 `@manjiuqi/oauthgo-core` 引入 `sdk/harmony/oh-package.json5`；若产物模块名不同，只需调整 `sdk/harmony/CoreBinding.ets`（唯一互操作适配点）。

详见 [`harmony/README.md`](./harmony/README.md)。

### 共享核心直接使用（任意语言 / JVM）

KMP core 亦可直接用于 JVM 服务端 / 桌面端，或作为任何语言实现协议规范的参考实现：

```kotlin
val core = OauthGoClient("https://sso.example.com", "APPID", "APPKEY", transport)
val user = core.restUserInfo(code = "...", type = "gitee")   // 签名 / 解包 / 校验全在 core
```

## 四、构建与发布

- **单元测试**：`cd sdk/core && gradle jvmTest`（MD5/SHA-256/签名/Base64url 与 Go 服务端黄金向量逐字节回归）
- **Android**：`gradle -p sdk/android :oauthgo:assembleRelease`（includeBuild 联动 core 源码）
- **iOS**：macOS 上 `cd sdk/core && gradle assembleXCFramework`，然后 `sdk/ios/prepare.sh`
- **发布 Maven**：`ORG_GRADLE_PROJECT_oauthgoMavenUser / ORG_GRADLE_PROJECT_oauthgoMavenPass` 环境变量注入凭据（仓库 Secrets：`OAUTHGO_MAVEN_USER / OAUTHGO_MAVEN_PASS`），`cd sdk/core && gradle publish`
- **CI**：`.github/workflows/` 提供 sdk-core（jvmTest + XCFramework）、sdk-android、sdk-ios、sdk-harmony（DevEco 自托管模板）与 sdk-publish（手动发布）工作流
