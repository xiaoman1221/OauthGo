/**
 * OauthGo SDK 数据模型（HarmonyOS / ArkTS）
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

  static fromJSON(json: Record<string, Object | null>): OauthGoTokens {
    const t = new OauthGoTokens();
    t.accessToken = json['access_token'] as string ?? '';
    t.tokenType = json['token_type'] as string ?? undefined;
    t.expiresIn = json['expires_in'] as number ?? undefined;
    t.refreshToken = json['refresh_token'] as string ?? undefined;
    t.idToken = json['id_token'] as string ?? undefined;
    t.scope = json['scope'] as string ?? undefined;
    return t;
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

  static fromJSON(json: Record<string, Object | null>): OauthGoUserinfo {
    const u = new OauthGoUserinfo();
    u.sub = json['sub'] as string ?? '';
    u.name = json['name'] as string ?? undefined;
    u.preferredUsername = json['preferred_username'] as string ?? undefined;
    u.nickname = json['nickname'] as string ?? undefined;
    u.picture = json['picture'] as string ?? undefined;
    u.email = json['email'] as string ?? undefined;
    u.phone = json['phone'] as string ?? undefined;
    return u;
  }
}

/** 一次完整登录得到的会话 */
export class OauthGoSession {
  tokens?: OauthGoTokens;
  userinfo?: OauthGoUserinfo;
  /** REST 模式下为渠道用户信息（open_id / nickname / avatar 等） */
  restUser?: Record<string, Object | null>;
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
}
