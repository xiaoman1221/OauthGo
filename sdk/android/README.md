# OauthGo Android SDK

Kotlin Gradle 库（AAR）接入 OauthGo 登录服务，支持 OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三种方式。

## 集成

1. 复制 `oauthgo/` 库模块到你的工程，并在 `settings.gradle.kts` 中 `include(":oauthgo")`；
2. 在应用模块中添加依赖：`implementation(project(":oauthgo"))`；
3. Manifest 注册 scheme 回跳（与应用后台登记的 scheme 一致）：

```xml
<intent-filter>
    <action android:name="android.intent.action.VIEW" />
    <category android:name="android.intent.category.DEFAULT" />
    <category android:name="android.intent.category.BROWSABLE" />
    <data android:scheme="myapp" android:host="oauth" android:path="/callback" />
</intent-filter>
```

## 三种登录方式

```kotlin
val client = OauthGoClient(context, OauthGoConfig(
    host = "https://sso.example.com",
    appID = "YOUR_APPID",
    appKey = "",        // OAuth2+PKCE 公共客户端留空；REST / 设备码模式填入
    scheme = "myapp"
))
```

### OAuth2 + PKCE（推荐，公共客户端免密）

```kotlin
// 发起（拉起 Custom Tabs）
val request = client.startOAuth2Login(listOf("openid", "profile"))

// 回跳（onNewIntent / onCreate 中）
override fun onNewIntent(intent: Intent) {
    intent.data?.let { data ->
        lifecycleScope.launch {
            val session = client.handleOAuth2Callback(data, request)
            // session.userinfo?.nickname
        }
    }
}
```

### REST 签名（兼容彩虹生态，需内嵌 AppKey）

```kotlin
client.startRESTLogin("gitee")           // 拉起浏览器
// 回跳后：
val session = client.handleRESTCallback(data)
val openid = session.restUser?.optString("openid")
```

### 设备码（RFC 8628，需 AppKey）

```kotlin
val session = client.deviceLogin(onUserCode = { code ->
    // 展示设备码，用户在浏览器打开 verification_uri 输入
})
```

## 注意

- 第三方渠道登录页**不要使用内嵌 WebView**（渠道方会封禁），SDK 默认使用 Custom Tabs；
- `handleOAuth2Callback` 会校验 `state`，请保证发起与回跳使用同一个 `OAuth2AuthorizeRequest`；
- 编译验证见 `.github/workflows/sdk-android.yml`。
