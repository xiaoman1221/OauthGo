import { common, Want } from '@kit.AbilityKit';
import { http } from '@kit.NetworkKit';
import { Crypto } from './Crypto';
import {
  OauthGoConfig,
  OauthGoTokens,
  OauthGoUserinfo,
  OauthGoSession,
  OauthGoDeviceAuth,
  OauthGoException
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

/**
 * OauthGo 客户端：OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三栈合一（HarmonyOS）。
 *
 * scheme 回跳：module.json5 中 ability 配置 uris（scheme/host/path 与应用后台登记一致），
 * UIAbility.onNewWant(want) 中把 want.uri 交给 handleOAuth2Callback / handleRESTCallback。
 */
export class OauthGoClient {
  private context: common.UIAbilityContext;
  private config: OauthGoConfig;

  constructor(context: common.UIAbilityContext, config: OauthGoConfig) {
    this.context = context;
    this.config = config;
  }

  private get redirectURI(): string {
    return `${this.config.scheme}://oauth${this.config.callbackPath ?? '/oauth/callback'}`;
  }

  private get host(): string {
    return this.config.host.replace(/\/+$/, '');
  }

  // ---------- 网络基础 ----------

  private httpRequest(method: string, url: string, headers: Record<string, string>, body?: string): Promise<{ code: number; text: string }> {
    return new Promise((resolve, reject) => {
      const req = http.createHttp();
      const options: http.HttpRequestOptions = {
        method: method as http.HttpRequestMethod,
        header: headers,
        connectTimeout: 15000,
        readTimeout: 30000,
        expectDataType: http.HttpDataType.STRING
      };
      if (body !== undefined) {
        options.extraData = body;
      }
      req.request(url, options, (err, data) => {
        if (err) {
          reject(new OauthGoException(`网络请求失败: ${err.message}`));
        } else {
          resolve({ code: data.responseCode, text: data.result as string });
        }
        req.destroy();
      });
    });
  }

  private async httpPostForm(url: string, form: Record<string, string>): Promise<{ code: number; text: string }> {
    const encoded = Object.keys(form)
      .map((k: string) => `${encodeURIComponent(k)}=${encodeURIComponent(form[k])}`)
      .join('&');
    return this.httpRequest(http.RequestMethod.POST, url,
      { 'Content-Type': 'application/x-www-form-urlencoded' }, encoded);
  }

  private async httpPostJSON(url: string, body: object): Promise<{ code: number; text: string }> {
    return this.httpRequest(http.RequestMethod.POST, url,
      { 'Content-Type': 'application/json' }, JSON.stringify(body));
  }

  /** 解包 REST 协议统一响应 { code: 0, data: ... } */
  private unwrapREST(code: number, text: string): Record<string, Object | null> {
    const root: Record<string, Object | null> = JSON.parse(text) as Record<string, Object | null>;
    const rc = root['code'] as number ?? -1;
    if (rc !== 0) {
      throw new OauthGoException(`REST 请求失败: ${root['message'] as string ?? ''}`, 'OAUTH');
    }
    _ = code;
    return (root['data'] as Record<string, Object | null>) ?? {};
  }

  // ---------- 浏览器 ----------

  /** 用系统浏览器打开（第三方渠道登录页禁止内嵌 Web 组件，会被封禁） */
  openBrowser(url: string): void {
    const want: Want = {
      action: 'ohos.want.action.viewData',
      uri: url,
      type: 'text/plain'
    };
    this.context.startAbility(want).catch((err: Error) => {
      throw new OauthGoException(`无法打开浏览器: ${err.message}`);
    });
  }

  // ---------- 方式一：OAuth2 + PKCE（推荐） ----------

  /** 生成授权 URL 与 PKCE 素材（自行处理拉起浏览器时使用） */
  async makeOAuth2AuthorizeURL(scopes: string[] = ['openid', 'profile']): Promise<OAuth2AuthorizeRequest> {
    const verifier = await Crypto.pkceVerifier();
    const state = await Crypto.randomState();
    const challenge = await Crypto.pkceChallengeS256(verifier);
    const url = `${this.host}/authorize?response_type=code`
      + `&client_id=${encodeURIComponent(this.config.appID)}`
      + `&redirect_uri=${encodeURIComponent(this.redirectURI)}`
      + `&scope=${encodeURIComponent(scopes.join(' '))}`
      + `&state=${state}`
      + `&code_challenge=${challenge}`
      + '&code_challenge_method=S256';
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
    const resp = await this.httpPostForm(`${this.host}/token`, {
      'grant_type': 'authorization_code',
      'client_id': this.config.appID,
      'code': code,
      'redirect_uri': this.redirectURI,
      'code_verifier': verifier
    });
    const json: Record<string, Object | null> = JSON.parse(resp.text) as Record<string, Object | null>;
    if (json['error']) {
      throw OauthGoException.oauth(json['error'] as string, json['error_description'] as string);
    }
    return OauthGoTokens.fromJSON(json);
  }

  /** 获取 OIDC userinfo */
  async fetchUserinfo(accessToken: string): Promise<OauthGoUserinfo> {
    const resp = await this.httpRequest(http.RequestMethod.GET, `${this.host}/userinfo`,
      { 'Authorization': `Bearer ${accessToken}` });
    if (resp.code !== 200) {
      throw new OauthGoException(`userinfo HTTP ${resp.code}: ${resp.text}`, 'HTTP');
    }
    return OauthGoUserinfo.fromJSON(JSON.parse(resp.text) as Record<string, Object | null>);
  }

  /** 处理 scheme 回跳 URI（UIAbility.onNewWant 中把 want.uri 交给本方法） */
  async handleOAuth2Callback(uri: string, request: OAuth2AuthorizeRequest): Promise<OauthGoSession> {
    const parsed = uri.match(/[?&]([^=&]+)=([^&]*)/g);
    const query: Record<string, string> = {};
    parsed?.forEach((pair: string) => {
      const idx = pair.indexOf('=');
      const key = pair.startsWith('?') || pair.startsWith('&') ? pair.slice(1, idx) : pair.slice(0, idx);
      query[key] = decodeURIComponent(pair.slice(idx + 1));
    });
    if (query['error']) {
      throw OauthGoException.oauth(query['error'], query['error_description']);
    }
    const code = query['code'];
    if (!code) {
      throw new OauthGoException(`回跳缺少 code: ${uri}`, 'OAUTH');
    }
    if (query['state'] !== request.state) {
      throw new OauthGoException('state 校验失败，请重试', 'STATE_MISMATCH');
    }
    const tokens = await this.exchangeOAuth2Code(code, request.verifier);
    const userinfo = await this.fetchUserinfo(tokens.accessToken).catch((): OauthGoUserinfo | undefined => undefined);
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
      throw new OauthGoException('REST 模式需要配置 appKey', 'MISSING_APP_KEY');
    }
    const resp = await this.httpPostJSON(`${this.host}/api/v1/oauth/login`, {
      'appid': this.config.appID,
      'appkey': this.config.appKey,
      'type': type,
      'redirect_uri': this.redirectURI
    });
    const url = this.unwrapREST(resp.code, resp.text)['url'] as string;
    if (!url) {
      throw new OauthGoException('登录地址获取失败', 'OAUTH');
    }
    this.openBrowser(url);
  }

  /** REST code 换用户信息（签名校验） */
  async restExchange(type: string, code: string): Promise<OauthGoSession> {
    if (!this.config.appKey) {
      throw new OauthGoException('REST 模式需要配置 appKey', 'MISSING_APP_KEY');
    }
    const sign = await Crypto.restSign({ 'appid': this.config.appID, 'code': code, 'type': type }, this.config.appKey);
    const resp = await this.httpPostJSON(`${this.host}/api/v1/oauth/userinfo`, {
      'appid': this.config.appID, 'code': code, 'type': type, 'sign': sign
    });
    const user = this.unwrapREST(resp.code, resp.text);
    const session = new OauthGoSession();
    session.restUser = user;
    session.provider = type;
    return session;
  }

  /** 处理 REST 模式的 scheme 回跳（取 type + code 并换取用户信息） */
  async handleRESTCallback(uri: string): Promise<OauthGoSession> {
    const parsed = uri.match(/[?&]([^=&]+)=([^&]*)/g);
    const query: Record<string, string> = {};
    parsed?.forEach((pair: string) => {
      const idx = pair.indexOf('=');
      const key = pair.startsWith('?') || pair.startsWith('&') ? pair.slice(1, idx) : pair.slice(0, idx);
      query[key] = decodeURIComponent(pair.slice(idx + 1));
    });
    const type = query['type'];
    const code = query['code'];
    if (!type || !code) {
      throw new OauthGoException(`回跳缺少 type/code: ${uri}`, 'OAUTH');
    }
    return this.restExchange(type, code);
  }

  // ---------- 方式三：设备码（RFC 8628） ----------

  /** 发起设备码授权（需 AppKey：设备码无法像 scheme 那样绑定客户端，公开发起会被用于跨设备钓鱼） */
  async deviceAuthorize(scopes: string[] = ['openid', 'profile']): Promise<OauthGoDeviceAuth> {
    if (!this.config.appKey) {
      throw new OauthGoException('设备码模式需要配置 appKey', 'MISSING_APP_KEY');
    }
    const resp = await this.httpPostForm(`${this.host}/device/authorize`, {
      'client_id': this.config.appID,
      'client_secret': this.config.appKey,
      'scope': scopes.join(' ')
    });
    if (resp.code !== 200) {
      throw new OauthGoException(`device authorize HTTP ${resp.code}: ${resp.text}`, 'HTTP');
    }
    const json = JSON.parse(resp.text) as Record<string, Object | null>;
    const auth = new OauthGoDeviceAuth();
    auth.deviceCode = json['device_code'] as string;
    auth.userCode = json['user_code'] as string;
    auth.verificationUri = json['verification_uri'] as string;
    auth.verificationUriComplete = json['verification_uri_complete'] as string;
    auth.expiresIn = json['expires_in'] as number;
    auth.interval = (json['interval'] as number) ?? 5;
    return auth;
  }

  /** 单次设备码轮询（标准 token 端点） */
  async devicePollOnce(auth: OauthGoDeviceAuth): Promise<DevicePollOutcome> {
    const resp = await this.httpPostForm(`${this.host}/token`, {
      'grant_type': 'urn:ietf:params:oauth:grant-type:device_code',
      'device_code': auth.deviceCode,
      'client_id': this.config.appID,
      'client_secret': this.config.appKey
    });
    const json = JSON.parse(resp.text) as Record<string, Object | null>;
    const outcome = new DevicePollOutcome();
    if (json['error']) {
      const error = json['error'] as string;
      if (error === 'authorization_pending') {
        outcome.status = DevicePollOutcome.PENDING;
        return outcome;
      }
      if (error === 'slow_down') {
        outcome.status = DevicePollOutcome.SLOW_DOWN;
        return outcome;
      }
      outcome.status = 'failed';
      outcome.error = error;
      outcome.description = json['error_description'] as string;
      return outcome;
    }
    const tokens = OauthGoTokens.fromJSON(json);
    const userinfo = await this.fetchUserinfo(tokens.accessToken).catch((): OauthGoUserinfo | undefined => undefined);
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
    this.openBrowser(auth.verificationUriComplete);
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
