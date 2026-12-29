# OauthGo HarmonyOS SDK

ArkTS HAR 包接入 OauthGo 登录服务，支持 OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三种方式。

## 集成

1. 把本目录作为 HAR 引入：`oh-package.json5` 的 `dependencies` 中添加 `"@oauthgo/sdk": "file:./libs/oauthgo"`（或将 `Index.ets / Models.ets / OauthGoClient.ets / Crypto.ets` 复制进工程）；
2. `module.json5` 的 EntryAbility 中配置 uris 接收 scheme 回跳：

```json5
"abilities": [
  {
    "skills": [
      {
        "uris": [{ "scheme": "myapp", "host": "oauth", "path": "/callback" }]
      }
    ]
  }
]
```

3. EntryAbility 的 `onNewWant(want, launchParam)` 中把 `want.uri` 交给 SDK 回跳处理。

## 三种登录方式

```ts
const client = new OauthGoClient(this.context, {
  host: 'https://sso.example.com',
  appID: 'YOUR_APPID',
  appKey: '',      // OAuth2+PKCE 公共客户端留空；REST / 设备码模式填入
  scheme: 'myapp'
} as OauthGoConfig);
```

### OAuth2 + PKCE（推荐，公共客户端免密）

```ts
// 发起（拉起系统浏览器）
const req = await client.startOAuth2Login(['openid', 'profile']);

// onNewWant(want) 中处理回跳
const session = await client.handleOAuth2Callback(want.uri as string, req);
console.info(session.userinfo?.nickname);
```

### REST 签名（兼容彩虹生态，需内嵌 AppKey）

```ts
await client.startRESTLogin('gitee');
// 回跳后：
const session = await client.handleRESTCallback(want.uri as string);
const openid = session.restUser?.['openid'];
```

### 设备码（RFC 8628，需 AppKey）

```ts
const session = await client.deviceLogin(['openid', 'profile'], (code: string) => {
  // 展示设备码，用户在浏览器打开 verification_uri 输入
});
```

## 注意

- 第三方渠道登录页**不要使用内嵌 Web 组件**（渠道方会封禁），SDK 使用 want 拉起系统浏览器；
- HarmonyOS NEXT 使用 `cryptoFramework` 实现 MD5 / SHA256 / 随机数；
- 编译验证见 `.github/workflows/sdk-harmony.yml`（需 DevEco 命令行环境）。
