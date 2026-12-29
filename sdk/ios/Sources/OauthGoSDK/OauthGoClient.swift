import Foundation
import AuthenticationServices
import OauthGoCore

// 共享核心客户端（协议编排全部在 OauthGoCore，KMP 三端同源）
internal typealias CoreClient = OauthGoCore.OauthGoClient

/// OauthGo 客户端：OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三栈合一。
///
/// 协议编排全部在共享核心 OauthGoCore（com.manjiuqi.oauthgo:core，KMP 三端同源），
/// 本壳层只提供平台能力：URLSession 传输、ASWebAuthenticationSession 浏览器会话、
/// 安全随机数与 async/await 线程模型。
public final class OauthGoClient: NSObject, Sendable {

    public let config: OauthGoConfig
    private let core: CoreClient

    public init(config: OauthGoConfig, session: URLSession? = nil) {
        self.config = config
        self.core = CoreClient(
            baseUrl: config.host,
            appId: config.appID,
            appKey: config.appKey.isEmpty ? nil : config.appKey,
            transport: URLSessionTransport(session: session)
        )
        super.init()
    }

    // MARK: - 方式一：OAuth2 + PKCE（推荐）

    /// 生成授权 URL 与 PKCE 素材（自行处理浏览器拉起时使用）
    public func makeOAuth2AuthorizeURL(scopes: [String] = ["openid", "profile"])
        -> (url: URL, verifier: String, state: String) {
        let verifier = Secure.pkceVerifier()
        let state = Secure.randomState()
        let url = core.oauth2AuthorizeUrl(
            redirectUri: config.redirectURI,
            codeChallenge: Pkce.shared.challengeS256(verifier: verifier),
            state: state,
            scope: scopes.joined(separator: " ")
        )
        return (URL(string: url)!, verifier, state)
    }

    /// 用 code + verifier 兑换令牌（公共客户端，无需 client_secret）
    public func exchangeOAuth2Code(_ code: String, verifier: String) async throws -> OauthGoTokens {
        let t = try core.oauth2ExchangeCode(code: code, redirectUri: config.redirectURI, codeVerifier: verifier)
        return .fromCore(t)
    }

    /// 获取 OIDC userinfo
    public func fetchUserinfo(accessToken: String) async throws -> OauthGoUserinfo {
        .fromCore(try core.oauth2Userinfo(accessToken: accessToken))
    }

    /// 拉起系统浏览器完成 OAuth2 + PKCE 登录（ASWebAuthenticationSession，自动处理 scheme 回跳）
    @MainActor
    public func presentOAuth2Login(
        scopes: [String] = ["openid", "profile"],
        prefersEphemeral: Bool = false
    ) async throws -> OauthGoSession {
        let authorize = makeOAuth2AuthorizeURL(scopes: scopes)
        let callbackURL = try await presentWebAuth(url: authorize.url, scheme: config.scheme, prefersEphemeral: prefersEphemeral)
        return try await handleOAuth2Callback(callbackURL, verifier: authorize.verifier, expectedState: authorize.state)
    }

    /// 处理 scheme 回跳 URL（App 被 scheme 唤起时，把 URL 交给本方法）
    public func handleOAuth2Callback(_ callbackURL: URL, verifier: String, expectedState: String) async throws -> OauthGoSession {
        let callback: CallbackResult
        do {
            callback = try Callbacks.shared.parse(uri: callbackURL.absoluteString, expectedState: expectedState)
        } catch {
            if error is OauthGoError { throw error }
            throw OauthGoError.fromCore(error)
        }
        let tokens = try await exchangeOAuth2Code(callback.code!, verifier: verifier)
        let userinfo = try? await fetchUserinfo(accessToken: tokens.accessToken)
        return OauthGoSession(tokens: tokens, userinfo: userinfo, restUser: nil, provider: "oauth2")
    }

    // MARK: - 方式二：REST 签名（兼容彩虹生态）

    /// 获取渠道授权页地址（需内嵌 AppKey）
    public func restLoginURL(type: String) async throws -> URL {
        guard !config.appKey.isEmpty else { throw OauthGoError.missingAppKey }
        let result: RestLoginResult
        do {
            result = try core.restLogin(type: type, redirectUri: config.redirectURI)
        } catch { throw mapCore(error) }
        guard let url = URL(string: result.url) else { throw OauthGoError.invalidURL(result.url) }
        return url
    }

    /// REST code 换用户信息（签名校验）
    public func restExchange(type: String, code: String) async throws -> OauthGoSession {
        guard !config.appKey.isEmpty else { throw OauthGoError.missingAppKey }
        let user: OauthUserInfo
        do {
            user = try core.restUserInfo(code: code, type: type)
        } catch { throw mapCore(error) }
        return OauthGoSession(
            tokens: nil, userinfo: nil,
            restUser: .fromCore(user), provider: type
        )
    }

    /// 处理 REST 模式的 scheme 回跳（取 type + code 并换取用户信息）
    public func handleRESTCallback(_ callbackURL: URL) async throws -> OauthGoSession {
        guard let comp = URLComponents(url: callbackURL, resolvingAgainstBaseURL: false),
              let query = comp.queryItems else {
            throw OauthGoError.invalidRedirect(callbackURL.absoluteString)
        }
        guard let type = query.first(where: { $0.name == "type" })?.value,
              let code = query.first(where: { $0.name == "code" })?.value else {
            throw OauthGoError.invalidRedirect(callbackURL.absoluteString)
        }
        return try await restExchange(type: type, code: code)
    }

    // MARK: - 方式三：设备码（RFC 8628）

    /// 发起设备码授权（需 AppKey：设备码无法像 scheme 那样绑定客户端，公开发起会被用于跨设备钓鱼）
    public func deviceAuthorize(scopes: [String] = ["openid", "profile"]) async throws -> OauthGoDeviceAuth {
        guard !config.appKey.isEmpty else { throw OauthGoError.missingAppKey }
        let auth: DeviceAuthResult
        do {
            auth = try core.deviceAuthorizeStandard(scope: scopes.joined(separator: " "))
        } catch { throw mapCore(error) }
        guard let uri = URL(string: auth.verificationUri),
              let complete = URL(string: auth.verificationUriComplete) else {
            throw OauthGoError.invalidURL(auth.verificationUri)
        }
        return OauthGoDeviceAuth(
            deviceCode: auth.deviceCode, userCode: auth.userCode,
            verificationURI: uri, verificationURIComplete: complete,
            expiresIn: Int(auth.expiresIn), interval: Int(auth.interval)
        )
    }

    /// 单次设备码轮询（标准 token 端点）。Pending / SlowDown 需按返回继续轮询
    public func devicePollOnce(_ auth: OauthGoDeviceAuth) async throws -> DevicePollResult {
        let result = try core.deviceTokenStandard(deviceCode: auth.deviceCode)
        switch result {
        case is DeviceTokenResultPending:
            return .pending
        case is DeviceTokenResultSlowDown:
            return .slowDown
        case let failure as DeviceTokenResultFailure:
            throw OauthGoError.oauth("core", failure.error.message ?? "登录失败")
        case let success as DeviceTokenResultSuccess:
            let tokens = OauthGoTokens.fromCore(success.token)
            let userinfo = try? await fetchUserinfo(accessToken: tokens.accessToken)
            return .done(OauthGoSession(tokens: tokens, userinfo: userinfo, restUser: nil, provider: "device_code"))
        default:
            throw OauthGoError.oauth("core", "未知轮询结果")
        }
    }

    public enum DevicePollResult {
        case pending
        case slowDown
        case done(OauthGoSession)
    }

    /// 轮询设备码直至批准 / 拒绝 / 过期（自动处理 slow_down 与 authorization_pending）
    public func devicePollUntilDone(_ auth: OauthGoDeviceAuth, deadline: Date? = nil) async throws -> OauthGoSession {
        var interval = max(auth.interval, 2)
        let limit = deadline ?? Date().addingTimeInterval(TimeInterval(auth.expiresIn))
        while Date() < limit {
            try await Task.sleep(nanoseconds: UInt64(interval) * 1_000_000_000)
            switch try await devicePollOnce(auth) {
            case .pending: continue
            case .slowDown: interval += 5
            case .done(let session): return session
            }
        }
        throw OauthGoError.oauth("expired_token", "设备码已过期，请重新发起")
    }

    /// 设备码一步到位：发起 → 拉起浏览器 → 轮询返回会话
    @MainActor
    public func deviceLogin(scopes: [String] = ["openid", "profile"]) async throws -> OauthGoSession {
        let auth = try await deviceAuthorize(scopes: scopes)
        try await openInBrowser(auth.verificationURIComplete)
        return try await devicePollUntilDone(auth)
    }

    // MARK: - 浏览器

    /// 拉起系统浏览器（设备码 / 自定义跳转用）
    @MainActor
    public func openInBrowser(_ url: URL) async throws {
        await UIApplication.shared.open(url, options: [:])
    }

    /// ASWebAuthenticationSession 包装：等待 scheme 回跳
    @MainActor
    public func presentWebAuth(url: URL, scheme: String, prefersEphemeral: Bool) async throws -> URL {
        try await withCheckedThrowingContinuation { continuation in
            let handler: (URL?, Error?) -> Void = { callbackURL, error in
                if let error {
                    let ns = error as NSError
                    if ns.code == ASWebAuthenticationSessionError.canceledLogin.rawValue {
                        continuation.resume(throwing: OauthGoError.cancelled)
                    } else {
                        continuation.resume(throwing: error)
                    }
                    return
                }
                guard let callbackURL else {
                    continuation.resume(throwing: OauthGoError.cancelled)
                    return
                }
                continuation.resume(returning: callbackURL)
            }
            let s = ASWebAuthenticationSession(url: url, callbackURLScheme: scheme, completionHandler: handler)
            s.prefersEphemeralWebBrowserSession = prefersEphemeral
            if let windowScene = UIApplication.shared.connectedScenes
                .compactMap({ $0 as? UIWindowScene }).first,
               let window = windowScene.windows.first(where: { $0.isKeyWindow }) {
                s.presentationContextProvider = WebAuthContextProvider(window: window)
            }
            s.start()
        }
    }

    private func mapCore(_ error: Error) -> OauthGoError {
        if error is OauthGoError { return error as! OauthGoError }
        return .fromCore(error)
    }
}

/// ASWebAuthenticationSession 的展示上下文
final class WebAuthContextProvider: NSObject, ASWebAuthenticationPresentationContextProviding {
    private let window: UIWindow
    init(window: UIWindow) { self.window = window }

    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor { window }
}
