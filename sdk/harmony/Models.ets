/**
 * OauthGo SDK 数据模型（HarmonyOS / ArkTS）。
 *
 * 公开类型与 iOS / Android 保持同构；字段映射自共享核心
 * （com.manjiuqi.oauthgo:core，KMP 三端同源）。
 */
import { TokenResponse, OidcUserinfo, OauthUserInfo, DeviceAuthResult } from './CoreBinding';
 */

/** OauthGo 接入配置 */
export interface OauthGoConfig {
  /** OauthGo 服务地址，如 https://sso.example.com */
  host: string;
  /** 应用 AppID（OAuth2 client_id） */
  appID: string;
  /** 应用 AppKey（REST / 设备码模式需要；OAuth2+PKCE 公共客户端可不内嵌） */
  appKey?: string;
  /** 已在应用后台登记的自定义 scheme（不含 ://） */
  scheme: string;
  /** scheme 回跳落点路径，默认 /oauth/callback */
  callbackPath?: string;
}

/** OAuth2 令牌响应 */
export class OauthGoTokens {
  accessToken: string = '';
  tokenType?: string;
  expiresIn?: number;
  refreshToken?: string;
  idToken?: string;
  scope?: string;

  static fromCore(t: TokenResponse): OauthGoTokens {
    const x = new OauthGoTokens();
    x.accessToken = t.accessToken;
    x.tokenType = t.tokenType ?? undefined;
    x.expiresIn = t.expiresIn > 0 ? t.expiresIn : undefined;
    x.refreshToken = t.refreshToken ?? undefined;
    x.idToken = t.idToken ?? undefined;
    x.scope = t.scope ?? undefined;
    return x;
  }
}

/** /userinfo 响应（OIDC 标准字段 + 平台扩展） */
export class OauthGoUserinfo {
  sub: string = '';
  name?: string;
  preferredUsername?: string;
  nickname?: string;
  picture?: string;
  email?: string;
  phone?: string;

  static fromCore(ui: OidcUserinfo): OauthGoUserinfo {
    const x = new OauthGoUserinfo();
    x.sub = ui.sub;
    x.name = ui.name ?? undefined;
    x.preferredUsername = ui.preferredUsername ?? undefined;
    x.nickname = ui.nickname ?? undefined;
    x.picture = ui.picture ?? undefined;
    x.email = ui.email ?? undefined;
    return x;
  }
}

/** REST 模式的渠道用户信息 */
export class OauthGoRestUser {
  type: string = '';
  openid: string = '';
  unionid: string = '';
  nickname: string = '';
  avatar: string = '';
  email: string = '';
  gender: string = '';
  location: string = '';
  accessToken: string = '';
  ip: string = '';

  static fromCore(u: OauthUserInfo): OauthGoRestUser {
    const x = new OauthGoRestUser();
    x.type = u.type;
    x.openid = u.openid;
    x.unionid = u.unionid;
    x.nickname = u.nickname;
    x.avatar = u.avatar;
    x.email = u.email;
    x.gender = u.gender;
    x.location = u.location;
    x.accessToken = u.accessToken;
    x.ip = u.ip;
    return x;
  }
}

/** 一次完整登录得到的会话 */
export class OauthGoSession {
  tokens?: OauthGoTokens;
  userinfo?: OauthGoUserinfo;
  /** REST 模式下为渠道用户信息 */
  restUser?: OauthGoRestUser;
  /** 本次登录使用的平台渠道（如 gitee / wechat），设备码模式为 device_code */
  provider: string = '';
}

/** 设备码授权响应（RFC 8628 §3.2） */
export class OauthGoDeviceAuth {
  deviceCode: string = '';
  userCode: string = '';
  verificationUri: string = '';
  verificationUriComplete: string = '';
  expiresIn: number = 0;
  interval: number = 5;

  /** 浏览器直接打开的审批页地址（已预填 user_code） */
  get verificationUrl(): string {
    return this.verificationUriComplete.length > 0 ? this.verificationUriComplete : this.verificationUri;
  }

  static fromCore(a: DeviceAuthResult): OauthGoDeviceAuth {
    const x = new OauthGoDeviceAuth();
    x.deviceCode = a.deviceCode;
    x.userCode = a.userCode;
    x.verificationUri = a.verificationUri;
    x.verificationUriComplete = a.verificationUriComplete;
    x.expiresIn = a.expiresIn;
    x.interval = a.interval;
    return x;
  }
}

/** SDK 错误 */
export class OauthGoException extends Error {
  readonly kind: string;
  constructor(message: string, kind: string = 'GENERIC') {
    super(message);
    this.kind = kind;
  }

  static cancelled(): OauthGoException {
    return new OauthGoException('用户取消了登录', 'CANCELLED');
  }

  static oauth(error: string, description?: string): OauthGoException {
    return new OauthGoException(`OAuth 错误 ${error}: ${description ?? ''}`, 'OAUTH');
  }

  static missingAppKey(): OauthGoException {
    return new OauthGoException('REST / 设备码模式需要配置 appKey', 'MISSING_APP_KEY');
  }

  static stateMismatch(): OauthGoException {
    return new OauthGoException('state 校验失败，请重试', 'STATE_MISMATCH');
  }
}

/** 共享核心（KMP）抛出的协议错误 → SDK 错误 */
export function fromCoreError(err: Object): OauthGoException {
  const message = (err as { message?: string }).message ?? '登录失败';
  return new OauthGoException(message, 'OAUTH');
}
