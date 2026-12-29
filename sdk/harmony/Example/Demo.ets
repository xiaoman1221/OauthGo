import { OauthGoClient, OauthGoConfig } from '@oauthgo/sdk';

/**
 * OauthGo HarmonyOS 最小接入示例（EntryAbility / 页面中调用）
 *
 * 1. oh-package.json5 引入 @oauthgo/sdk（或复制本 HAR 源码）
 * 2. module.json5 中 EntryAbility 配置 uris 接收 scheme 回跳：
 *    "uris": [{ "scheme": "myapp", "host": "oauth", "path": "/callback" }]
 * 3. onNewWant 中把 want.uri 交给 client.handleOAuth2Callback / handleRESTCallback
 */

// 全局保存发起时的 PKCE 请求（回跳处理需要）
let pendingRequest: OAuth2Request | undefined;

interface OAuth2Request {
  url: string;
  verifier: string;
  state: string;
}

async function oauth2Login(context: Context): Promise<string> {
  const client = new OauthGoClient(context, {
    host: 'https://sso.example.com',
    appID: 'YOUR_APPID',
    appKey: '',          // OAuth2+PKCE 公共客户端留空；REST / 设备码模式填入
    scheme: 'myapp'
  } as OauthGoConfig);

  const req = await client.startOAuth2Login(['openid', 'profile']);
  pendingRequest = { url: req.url, verifier: req.verifier, state: req.state };
  return '已打开浏览器，等待回跳';
}

async function deviceLogin(context: Context): Promise<string> {
  const client = new OauthGoClient(context, {
    host: 'https://sso.example.com',
    appID: 'YOUR_APPID',
    appKey: 'YOUR_APPKEY',
    scheme: 'myapp'
  } as OauthGoConfig);

  const session = await client.deviceLogin(['openid', 'profile'], (code: string) => {
    // 展示设备码：请在浏览器打开 verification_uri 并输入
    console.info('设备码: ' + code);
  });
  return `登录成功：${session.userinfo?.nickname ?? session.userinfo?.sub ?? ''}`;
}

export { oauth2Login, deviceLogin, pendingRequest };
