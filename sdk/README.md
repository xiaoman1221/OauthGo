# OauthGo 多端接入 SDK

本目录包含 OauthGo 三平台原生 SDK 与统一接入规范：

| 目录 | 平台 | 形态 | 语言 |
|---|---|---|---|
| [`ios/`](./ios/) | iOS 13+ | Swift Package | Swift |
| [`android/`](./android/) | Android 7.0+（API 24+） | Gradle 库（AAR） | Kotlin |
| [`harmony/`](./harmony/) | HarmonyOS NEXT（API 11+） | HAR 包 | ArkTS |

三套 SDK API 完全同构，均实现同一套「通用协议」：

- **OAuth2 + PKCE（推荐）**：公共客户端，无需在 App 内嵌 AppKey，标准协议任何语言的 OAuth2 库也可直接对接；
- **REST 签名（兼容路径）**：延续 appid + appkey + MD5 签名风格，与彩虹聚合登录生态一致；
- **设备码（RFC 8628）**：PC 端推荐路径，也适用于所有平台的桌面形态。

Web 平台不使用 SDK，接入方式保持不变（彩虹协议 / REST / 标准 OAuth2/OIDC 重定向）。

---

## 一、通用协议规范（语言无关）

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
- 建议使用系统浏览器（iOS `ASWebAuthenticationSession` / Android Custom Tabs / HarmonyOS `UIAbility` 拉起浏览器），不要用内嵌 WebView 渲染第三方登录页（渠道方会封禁）。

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

   202/400 错误码语义：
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

### 4. App 端配置要点

| 平台 | scheme 回跳配置 |
|---|---|
| iOS | Xcode → Target → Info → URL Types → URL Schemes 填登记的 scheme |
| Android | Manifest intent-filter：`<data android:scheme="myapp" android:host="oauth" android:path="/callback"/>` |
| HarmonyOS | module.json5 abilities 的 `uris`：scheme/host/path 同上 |
| PC | 设备码无需配置；若用 scheme 唤起，按各平台协议注册自定义协议 |

---

## 二、SDK 速查

### iOS（Swift）

```swift
let client = OauthGoClient(config: .init(host: "https://sso.example.com",
                                         appID: "xxx", appKey: "yyy", scheme: "myapp"))

// OAuth2 + PKCE
try await client.presentOAuth2Login(from: window, scopes: ["openid", "profile"]) { result in
    switch result {
    case .success(let session): print(session.userinfo?.nickname ?? "")
    case .failure(let error):   print(error)
    }
}

// 设备码
let dc = try await client.deviceAuthorize()
try await client.openVerification(dc.verificationURIComplete)
let session = try await client.devicePollUntilDone()
```

详见 [`ios/README.md`](./ios/README.md)。

### Android（Kotlin）

```kotlin
val client = OauthGoClient(context, OauthGoConfig(
    host = "https://sso.example.com", appID = "xxx", appKey = "yyy", scheme = "myapp"))

// OAuth2 + PKCE：在 Activity 中调用，onActivityResult / onNewIntent 收 scheme 回跳
client.startOAuth2Login(this, scopes = listOf("openid", "profile"))

// 设备码
val session = client.deviceLogin()   // 打开浏览器 → 阻塞轮询 → 返回会话
```

详见 [`android/README.md`](./android/README.md)。

### HarmonyOS（ArkTS）

```ts
const client = new OauthGoClient(this.context, {
  host: 'https://sso.example.com', appID: 'xxx', appKey: 'yyy', scheme: 'myapp' })

// OAuth2 + PKCE
const session = await client.oauth2Login(['openid', 'profile'])

// 设备码
const s2 = await client.deviceLogin()
```

详见 [`harmony/README.md`](./harmony/README.md)。

---

## 三、编译验证（CI）

仓库提供 GitHub Actions：

- `.github/workflows/sdk-ios.yml` —— macOS runner，`swift build` + `xcodebuild test`
- `.github/workflows/sdk-android.yml` —— ubuntu runner，`gradle :oauthgo:assembleRelease :app:assembleDebug`
- `.github/workflows/sdk-harmony.yml` —— DevEco 命令行 `hvigorw assembleHap`（需自托管 runner 或 DevEco CI 镜像）

本仓库开发环境无 Xcode / Android SDK / DevEco，SDK 源码按平台 API 规范编写，合并前请先跑对应 CI 确认编译通过。
