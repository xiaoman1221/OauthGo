import { common } from '@kit.AbilityKit';
import { OauthGoClient, OauthGoConfig, OAuth2AuthorizeRequest, OauthGoSession } from '@manjiuqi/oauthgo-sdk';

/**
 * OauthGo HarmonyOS 最小接入示例（EntryAbility / 页面中调用）
 *
 * 1. oh-package.json5 引入 @manjiuqi/oauthgo-sdk
 * 2. module.json5 中 EntryAbility 配置 uris 接收 scheme 回跳：
 *    "uris": [{ "scheme": "myapp", "host": "oauth", "path": "/callback" }]
 * 3. onNewWant 中把 want.uri 交给 client.handleOAuth2Callback / handleRESTCallback
 */

// 全局保存发起时的 PKCE 请求（回跳处理需要）
let pendingRequest: OAuth2AuthorizeRequest | undefined;

async function oauth2Login(context: common.UIAbilityContext): Promise<string> {
  const config: OauthGoConfig = {
    host: 'https://sso.example.com',
    appID: 'YOUR_APPID',
    appKey: '',          // OAuth2+PKCE 公共客户端留空；REST / 设备码模式填入
    scheme: 'myapp',
    callbackPath: '/oauth/callback'
  };
  const client = new OauthGoClient(context, config);
  pendingRequest = await client.startOAuth2Login(['openid', 'profile']);
  return '已打开浏览器，等待回跳';
}

/** EntryAbility.onNewWant 中调用 */
async function handleCallback(context: common.UIAbilityContext, wantUri: string): Promise<OauthGoSession> {
  const config: OauthGoConfig = {
    host: 'https://sso.example.com',
    appID: 'YOUR_APPID',
    scheme: 'myapp',
    callbackPath: '/oauth/callback'
  };
  const client = new OauthGoClient(context, config);
  if (!pendingRequest) {
    throw new Error('未找到登录发起记录');
  }
  return client.handleOAuth2Callback(wantUri, pendingRequest);
}

async function deviceLogin(context: common.UIAbilityContext): Promise<string> {
  const config: OauthGoConfig = {
    host: 'https://sso.example.com',
    appID: 'YOUR_APPID',
    appKey: 'YOUR_APPKEY',
    scheme: 'myapp',
    callbackPath: '/oauth/callback'
  };
  const client = new OauthGoClient(context, config);
  const session = await client.deviceLogin(['openid', 'profile'], (code: string) => {
    // 展示设备码：请在浏览器打开 verification_uri 并输入
    console.info('设备码: ' + code);
  });
  return `登录成功：${session.userinfo?.nickname ?? session.userinfo?.sub ?? ''}`;
}

export { oauth2Login, handleCallback, deviceLogin, pendingRequest };
