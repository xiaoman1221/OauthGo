import Foundation
import OauthGoCore

// MARK: - 接入配置

/// OauthGo 接入配置
public struct OauthGoConfig: Sendable {
    /// OauthGo 服务地址，如 https://sso.example.com
    public var host: String
    /// 应用 AppID（OAuth2 client_id）
    public var appID: String
    /// 应用 AppKey（REST / 设备码模式需要；OAuth2+PKCE 公共客户端可不内嵌）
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
}

// MARK: - 公开模型（映射自共享核心）

/// OAuth2 令牌响应
public struct OauthGoTokens: Sendable {
    public let accessToken: String
    public let tokenType: String?
    public let expiresIn: Int?
    public let refreshToken: String?
    public let idToken: String?
    public let scope: String?

    static func fromCore(_ t: TokenResponse) -> OauthGoTokens {
        OauthGoTokens(
            accessToken: t.accessToken,
            tokenType: t.tokenType,
            expiresIn: Int(t.expiresIn),
            refreshToken: t.refreshToken,
            idToken: t.idToken,
            scope: t.scope
        )
    }
}

/// /userinfo 响应（OIDC 标准字段 + 平台扩展）
public struct OauthGoUserinfo: Sendable {
    public let sub: String
    public let name: String?
    public let preferredUsername: String?
    public let nickname: String?
    public let picture: String?
    public let email: String?
    public let phone: String?

    static func fromCore(_ ui: OidcUserinfo) -> OauthGoUserinfo {
        OauthGoUserinfo(
            sub: ui.sub, name: ui.name, preferredUsername: ui.preferredUsername,
            nickname: ui.nickname, picture: ui.picture, email: ui.email, phone: nil
        )
    }
}

/// REST 模式的渠道用户信息
public struct OauthGoRestUser: Sendable {
    public let type: String
    public let openid: String
    public let unionid: String
    public let nickname: String
    public let avatar: String
    public let email: String
    public let gender: String
    public let location: String
    public let accessToken: String
    public let ip: String

    static func fromCore(_ u: OauthUserInfo) -> OauthGoRestUser {
        OauthGoRestUser(
            type: u.type, openid: u.openid, unionid: u.unionid,
            nickname: u.nickname, avatar: u.avatar, email: u.email,
            gender: u.gender, location: u.location,
            accessToken: u.accessToken, ip: u.ip
        )
    }
}

/// 一次完整登录得到的会话
public struct OauthGoSession: Sendable {
    public let tokens: OauthGoTokens?
    public let userinfo: OauthGoUserinfo?
    /// REST 模式下为渠道用户信息
    public let restUser: OauthGoRestUser?
    /// 本次登录使用的平台渠道（如 gitee / wechat），设备码模式为 "device_code"
    public let provider: String
}

/// 设备码授权响应（RFC 8628 §3.2）
public struct OauthGoDeviceAuth: Sendable {
    public let deviceCode: String
    public let userCode: String
    public let verificationURI: URL
    public let verificationURIComplete: URL
    public let expiresIn: Int
    public let interval: Int
}

// MARK: - 错误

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

    /// 包装共享核心抛出的协议错误（签名失败 / state 不匹配 / 服务端业务码等）
    static func fromCore(_ error: Error) -> OauthGoError {
        let ns = error as NSError
        if ns.domain == "KotlinException", let base = ns.userInfo["KotlinException"] as? OauthGoCore.OauthGoException {
            return .oauth("core", base.message ?? "登录失败")
        }
        return .oauth("core", ns.localizedDescription)
    }
}

// MARK: - 安全随机数（壳层职责：平台 CSPRNG；核心只做派生与校验）

enum Secure {
    private static let alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"

    /// PKCE code_verifier（RFC 7636：43~128 位 URL 安全字符）
    static func pkceVerifier(length: Int = 64) -> String {
        randomString(length: length)
    }

    /// OAuth2 state
    static func randomState(length: Int = 24) -> String {
        randomString(length: length)
    }

    /// SecRandomCopyBytes + 拒绝采样（91×2=182 内均匀映射，消除模偏差）
    private static func randomString(length: Int) -> String {
        var bytes = [UInt8](repeating: 0, count: length)
        var result = ""
        var i = 0
        while result.count < length {
            if i >= bytes.count {
                var refill = [UInt8](repeating: 0, count: max(length, 16))
                let status = SecRandomCopyBytes(kSecRandomDefault, refill.count, &refill)
                precondition(status == errSecSuccess, "SecRandomCopyBytes 失败: \(status)")
                bytes = refill
                i = 0
            }
            let b = bytes[i]
            i += 1
            if Int(b) < alphabet.count * 2 {
                result.append(alphabet[Int(b) % alphabet.count])
            }
        }
        return result
    }
}
