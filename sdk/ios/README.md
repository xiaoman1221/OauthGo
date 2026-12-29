# OauthGo iOS SDK

Swift Package 形式接入 OauthGo 登录服务，支持 OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三种方式。

## 集成

**Swift Package Manager（Xcode → File → Add Package Dependency）**

```
https://github.com/YOUR_ORG/OauthGo  （路径 sdk/ios，branch main）
```

或直接把 `Sources/OauthGoSDK` 目录拖入工程。

## 1. 配置回调 scheme

Xcode → Target → Info → URL Types → 新增：

- URL Schemes：与应用后台登记的 scheme 一致（如 `myapp`）

## 2. 三种登录方式

```swift
let client = OauthGoClient(config: .init(
    host: "https://sso.example.com",
    appID: "YOUR_APPID",
    appKey: "",          // 见下方说明
    scheme: "myapp"      // 与 URL Types 一致
))
```

### OAuth2 + PKCE（推荐，公共客户端免密）

```swift
let session = try await client.presentOAuth2Login(scopes: ["openid", "profile"])
print(session.userinfo?.nickname ?? "")
```

- 无需在 App 内嵌 AppKey；
- SDK 生成 PKCE 并拉起 `ASWebAuthenticationSession`，scheme 回跳自动捕获；
- App 在后台被 scheme 唤起时（如从 Safari 独立窗口返回），在 SceneDelegate 的 `scene(_:openURLContexts:)` 中调用：

```swift
func scene(_ scene: UIScene, openURLContexts URLContexts: Set<UIOpenURLContext>) {
    guard let url = URLContexts.first?.url else { return }
    Task {
        // verifier / expectedState 需与发起时一致（建议持久化到登录中转状态）
        let session = try await client.handleOAuth2Callback(url, verifier: savedVerifier, expectedState: savedState)
    }
}
```

### REST 签名（兼容彩虹生态，需内嵌 AppKey）

```swift
let url = try await client.restLoginURL(type: "gitee")
let callback = try await client.presentWebAuth(url: url, scheme: "myapp", prefersEphemeral: false)
let session = try await client.handleRESTCallback(callback)
```

### 设备码（PC / 输入受限场景，需 AppKey）

```swift
let session = try await client.deviceLogin()   // 自动打开 verification_uri_complete 并轮询
```

## 3. 令牌刷新（可选）

```swift
let (data, _) = try await URLSession.shared.data(from: URLRequest(url: URL(string: "\(host)/token")!))
// grant_type=refresh_token&client_id=...&refresh_token=...
```

开启 refresh_token 需在应用后台打开「签发刷新令牌」。
