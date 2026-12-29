import Foundation

/// OauthGo 接入配置
public struct OauthGoConfig: Sendable {
    /// OauthGo 服务地址，如 https://sso.example.com
    public var host: String
    /// 应用 AppID（OAuth2 client_id）
    public var appID: String
    /// 应用 AppKey（REST 模式 / 设备码模式需要；OAuth2+PKCE 公共客户端可不内嵌）
    public var appKey: String
    /// 已在应用后台登记的自定义 scheme（不含 ://）
    public var scheme: String
    /// scheme 回跳落点路径，默认 /oauth/callback
    public var callbackPath: String

    public init(host: String, appID: String, appKey: String = "", scheme: String, callbackPath: String = "/oauth/callback") {
        self.host = host.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        self.appID = appID
        self.appKey = appKey
        self.scheme = scheme
        self.callbackPath = callbackPath
    }

    /// scheme://host/path 形态的回跳地址
    public var redirectURI: String { "\(scheme)://oauth\(callbackPath)" }
    public var authorizeURL: String { "\(host)/authorize" }
    public var tokenURL: String { "\(host)/token" }
    public var userinfoURL: String { "\(host)/userinfo" }
    public var restLoginURL: String { "\(host)/api/v1/oauth/login" }
    public var restUserinfoURL: String { "\(host)/api/v1/oauth/userinfo" }
    public var deviceAuthorizeURL: String { "\(host)/device/authorize" }
}

/// OAuth2 令牌响应
public struct OauthGoTokens: Decodable, Sendable {
    public let accessToken: String
    public let tokenType: String?
    public let expiresIn: Int?
    public let refreshToken: String?
    public let idToken: String?
    public let scope: String?
    public let error: String?
    public let errorDescription: String?

    enum CodingKeys: String, CodingKey {
        case accessToken = "access_token"
        case tokenType = "token_type"
        case expiresIn = "expires_in"
        case refreshToken = "refresh_token"
        case idToken = "id_token"
        case scope
        case error
        case errorDescription = "error_description"
    }
}

/// /userinfo 响应（OIDC 标准字段 + 平台扩展）
public struct OauthGoUserinfo: Decodable, Sendable {
    public let sub: String
    public let name: String?
    public let preferredUsername: String?
    public let nickname: String?
    public let picture: String?
    public let email: String?
    public let phone: String?

    enum CodingKeys: String, CodingKey {
        case sub, name, nickname, picture, email, phone
        case preferredUsername = "preferred_username"
    }
}

/// 一次完整登录得到的会话
public struct OauthGoSession: Sendable {
    public let tokens: OauthGoTokens?
    public let userinfo: OauthGoUserinfo?
    /// REST 模式下为渠道用户信息（open_id 等）
    public let restUser: [String: AnyCodableValue]?
    /// 本次登录使用的平台渠道（如 gitee / wechat），设备码模式为 "device_code"
    public let provider: String
}

/// REST /userinfo 的宽松 JSON 值
public enum AnyCodableValue: Decodable, Sendable {
    case string(String)
    case number(Double)
    case bool(Bool)
    case null

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if let v = try? container.decode(String.self) { self = .string(v) }
        else if let v = try? container.decode(Double.self) { self = .number(v) }
        else if let v = try? container.decode(Bool.self) { self = .bool(v) }
        else { self = .null }
    }

    public var stringValue: String? {
        if case .string(let s) = self { return s }
        return nil
    }
}

/// SDK 错误
public enum OauthGoError: Error, LocalizedError, Sendable {
    case invalidURL(String)
    case http(Int, String)
    case oauth(String, String)
    case cancelled
    case missingAppKey
    case invalidRedirect(String)
    case stateMismatch

    public var errorDescription: String? {
        switch self {
        case .invalidURL(let u): return "无效地址: \(u)"
        case .http(let code, let body): return "HTTP \(code): \(body)"
        case .oauth(let e, let d): return "OAuth 错误 \(e): \(d)"
        case .cancelled: return "用户取消了登录"
        case .missingAppKey: return "REST / 设备码模式需要配置 appKey"
        case .invalidRedirect(let u): return "回跳地址不合法: \(u)"
        case .stateMismatch: return "state 校验失败，请重试"
        }
    }
}
