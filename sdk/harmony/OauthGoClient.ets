/**
 * OauthGo 客户端（HarmonyOS 薄壳）：OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三栈合一。
 *
 * 协议编排全部在共享核心 OauthGoCore（KMP 三端同源），本壳层只提供平台能力：
 * @ohos.http 传输、Ability 拉起系统浏览器、cryptoFramework 安全随机数。
 *
 * scheme 回跳：module.json5 中 ability 配置 uris（scheme/host/path 与应用后台登记一致），
 * UIAbility.onNewWant(want) 中把 want.uri 交给 handleOAuth2Callback / handleRESTCallback。
 */
import { common, Want } from '@kit.AbilityKit';
import {
  CoreClient,
  Pkce,
  Callbacks,
  CallbackResult,
  RestLoginResult,
  DeviceAuthResult,
  DeviceTokenResult,
  DeviceTokenResultPending,
  DeviceTokenResultSlowDown,
  DeviceTokenResultFailure,
  DeviceTokenResultSuccess,
  OauthUserInfo
} from './CoreBinding';
import { ArkHttpTransport } from './Transport';
import { Secure } from './Secure';
import {
  OauthGoConfig,
  OauthGoTokens,
  OauthGoUserinfo,
  OauthGoRestUser,
  OauthGoSession,
  OauthGoDeviceAuth,
  OauthGoException,
  fromCoreError
} from './Models';

/** OAuth2 授权发起请求（回跳处理时需要携带） */
export class OAuth2AuthorizeRequest {
  url: string = '';
  verifier: string = '';
  state: string = '';
}

/** 设备码单次轮询结果 */
export class DevicePollOutcome {
  static readonly PENDING = 'pending';
  static readonly SLOW_DOWN = 'slow_down';
  status: string = '';
  session?: OauthGoSession;
  error?: string;
  description?: string;
}

export class OauthGoClient {
  private core: CoreClient;
  private config: OauthGoConfig;

  constructor(context: common.UIAbilityContext, config: OauthGoConfig) {
    this.config = config;
    this.coreContext = context;
    this.core = new CoreClient(config.host, config.appID,
      config.appKey && config.appKey.length > 0 ? config.appKey : undefined,
      new ArkHttpTransport());
  }

  private coreContext: common.UIAbilityContext;

  private get redirectURI(): string {
    return `${this.config.scheme}://oauth${this.config.callbackPath ?? '/oauth/callback'}`;
  }

  // ---------- 浏览器 ----------

  /** 用系统浏览器打开（第三方渠道登录页禁止内嵌 Web 组件，会被封禁） */
  openBrowser(url: string): void {
    const want: Want = {
      action: 'ohos.want.action.viewData',
      uri: url,
      type: 'text/plain'
    };
    this.coreContext.startAbility(want).catch((err: Error) => {
      throw new OauthGoException(`无法打开浏览器: ${err.message}`);
    });
  }

  // ---------- 方式一：OAuth2 + PKCE（推荐） ----------

  /** 生成授权 URL 与 PKCE 素材（自行处理拉起浏览器时使用） */
  async makeOAuth2AuthorizeURL(scopes: string[] = ['openid', 'profile']): Promise<OAuth2AuthorizeRequest> {
    const verifier = await Secure.pkceVerifier();
    const state = await Secure.randomState();
    const challenge = Pkce.challengeS256(verifier);
    const url = this.core.oauth2AuthorizeUrl(
      this.redirectURI, challenge, state, scopes.join(' '));
    const req = new OAuth2AuthorizeRequest();
    req.url = url;
    req.verifier = verifier;
    req.state = state;
    return req;
  }

  /** 拉起浏览器完成 OAuth2 + PKCE 登录；等 scheme 回跳后调 handleOAuth2Callback */
  async startOAuth2Login(scopes: string[] = ['openid', 'profile']): Promise<OAuth2AuthorizeRequest> {
    const req = await this.makeOAuth2AuthorizeURL(scopes);
    this.openBrowser(req.url);
    return req;
  }

  /** 用 code + verifier 兑换令牌（公共客户端，无需 client_secret） */
  async exchangeOAuth2Code(code: string, verifier: string): Promise<OauthGoTokens> {
    try {
      return OauthGoTokens.fromCore(await this.core.oauth2ExchangeCode(
        code, this.redirectURI, verifier));
    } catch (err) {
      throw fromCoreError(err);
    }
  }

  /** 获取 OIDC userinfo */
  async fetchUserinfo(accessToken: string): Promise<OauthGoUserinfo> {
    try {
      return OauthGoUserinfo.fromCore(await this.core.oauth2Userinfo(accessToken));
    } catch (err) {
      throw fromCoreError(err);
    }
  }

  /** 处理 scheme 回跳 URI（UIAbility.onNewWant 中把 want.uri 交给本方法） */
  async handleOAuth2Callback(uri: string, request: OAuth2AuthorizeRequest): Promise<OauthGoSession> {
    let callback: CallbackResult;
    try {
      callback = Callbacks.parse(uri, request.state);
    } catch (err) {
      throw fromCoreError(err);
    }
    const tokens = await this.exchangeOAuth2Code(callback.code, request.verifier);
    const userinfo = await this.fetchUserinfo(tokens.accessToken)
      .catch((): OauthGoUserinfo | undefined => undefined);
    const session = new OauthGoSession();
    session.tokens = tokens;
    session.userinfo = userinfo;
    session.provider = 'oauth2';
    return session;
  }

  // ---------- 方式二：REST 签名（兼容彩虹生态） ----------

  /** 获取渠道授权页地址（需内嵌 AppKey），并自动拉起浏览器 */
  async startRESTLogin(type: string): Promise<void> {
    if (!this.config.appKey) {
      throw OauthGoException.missingAppKey();
    }
    let result: RestLoginResult;
    try {
      result = await this.core.restLogin(type, this.redirectURI);
    } catch (err) {
      throw fromCoreError(err);
    }
    if (!result.url) {
      throw new OauthGoException('登录地址获取失败', 'OAUTH');
    }
    this.openBrowser(result.url);
  }

  /** REST code 换用户信息（签名校验） */
  async restExchange(type: string, code: string): Promise<OauthGoSession> {
    if (!this.config.appKey) {
      throw OauthGoException.missingAppKey();
    }
    let user: OauthUserInfo;
    try {
      user = await this.core.restUserInfo(code, type);
    } catch (err) {
      throw fromCoreError(err);
    }
    const session = new OauthGoSession();
    session.restUser = OauthGoRestUser.fromCore(user);
    session.provider = type;
    return session;
  }

  /** 处理 REST 模式的 scheme 回跳（取 type + code 并换取用户信息） */
  async handleRESTCallback(uri: string): Promise<OauthGoSession> {
    const idx = uri.indexOf('?');
    if (idx < 0) {
      throw new OauthGoException(`回跳缺少 type/code: ${uri}`, 'OAUTH');
    }
    const query: Map<string, string> = new Map();
    uri.slice(idx + 1).split('&').forEach((pair: string) => {
      const eq = pair.indexOf('=');
      if (eq > 0) {
        query.set(decodeURIComponent(pair.slice(0, eq)), decodeURIComponent(pair.slice(eq + 1)));
      }
    });
    const type = query.get('type');
    const code = query.get('code');
    if (!type || !code) {
      throw new OauthGoException(`回跳缺少 type/code: ${uri}`, 'OAUTH');
    }
    return this.restExchange(type, code);
  }

  // ---------- 方式三：设备码（RFC 8628） ----------

  /** 发起设备码授权（需 AppKey：设备码无法像 scheme 那样绑定客户端，公开发起会被用于跨设备钓鱼） */
  async deviceAuthorize(scopes: string[] = ['openid', 'profile']): Promise<OauthGoDeviceAuth> {
    if (!this.config.appKey) {
      throw OauthGoException.missingAppKey();
    }
    let auth: DeviceAuthResult;
    try {
      auth = await this.core.deviceAuthorizeStandard(scopes.join(' '));
    } catch (err) {
      throw fromCoreError(err);
    }
    return OauthGoDeviceAuth.fromCore(auth);
  }

  /** 单次设备码轮询（标准 token 端点） */
  async devicePollOnce(auth: OauthGoDeviceAuth): Promise<DevicePollOutcome> {
    const outcome = new DevicePollOutcome();
    let result: DeviceTokenResult;
    try {
      result = await this.core.deviceTokenStandard(auth.deviceCode);
    } catch (err) {
      throw fromCoreError(err);
    }
    if (result instanceof DeviceTokenResultPending) {
      outcome.status = DevicePollOutcome.PENDING;
      return outcome;
    }
    if (result instanceof DeviceTokenResultSlowDown) {
      outcome.status = DevicePollOutcome.SLOW_DOWN;
      return outcome;
    }
    if (result instanceof DeviceTokenResultFailure) {
      throw OauthGoException.oauth(result.error.message ?? 'unknown');
    }
    const success = result as DeviceTokenResultSuccess;
    const tokens = OauthGoTokens.fromCore(success.token);
    const userinfo = await this.fetchUserinfo(tokens.accessToken)
      .catch((): OauthGoUserinfo | undefined => undefined);
    outcome.status = 'done';
    const session = new OauthGoSession();
    session.tokens = tokens;
    session.userinfo = userinfo;
    session.provider = 'device_code';
    outcome.session = session;
    return outcome;
  }

  /** 设备码一步到位：发起 → 打开 verification_uri_complete → 自动轮询（含 slow_down 退避） */
  async deviceLogin(scopes: string[] = ['openid', 'profile'],
                    onUserCode?: (code: string) => void): Promise<OauthGoSession> {
    const auth = await this.deviceAuthorize(scopes);
    if (onUserCode) {
      onUserCode(auth.userCode);
    }
    this.openBrowser(auth.verificationUrl);
    let interval = Math.max(auth.interval, 2) * 1000;
    const deadline = Date.now() + auth.expiresIn * 1000;
    while (Date.now() < deadline) {
      await new Promise<void>((resolve) => setTimeout(resolve, interval));
      const r = await this.devicePollOnce(auth);
      if (r.status === DevicePollOutcome.PENDING) {
        continue;
      }
      if (r.status === DevicePollOutcome.SLOW_DOWN) {
        interval += 5000;
        continue;
      }
      if (r.status === 'done' && r.session) {
        return r.session;
      }
      throw OauthGoException.oauth(r.error ?? 'unknown', r.description);
    }
    throw OauthGoException.oauth('expired_token', '设备码已过期，请重新发起');
  }
}
