import Foundation
import AuthenticationServices

/// OauthGo 客户端：OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三栈合一
public final class OauthGoClient: NSObject, Sendable {

    public let config: OauthGoConfig
    private let session: URLSession

    public init(config: OauthGoConfig, session: URLSession? = nil) {
        self.config = config
        let cfg = URLSessionConfiguration.default
        cfg.timeoutIntervalForRequest = 30
        self.session = session ?? URLSession(configuration: cfg)
        super.init()
    }

    // MARK: - 网络基础

    private struct HTTPError: Decodable { let error: String?; let message: String? }

    private func get(_ url: URL) async throws -> (Data, HTTPURLResponse) {
        let (data, resp) = try await session.data(from: url)
        guard let http = resp as? HTTPURLResponse else { throw OauthGoError.invalidURL(url.absoluteString) }
        return (data, http)
    }

    private func post(_ url: URL, form: [String: String]) async throws -> (Data, HTTPURLResponse) {
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
        req.httpBody = form.map { "\($0.key)=\($0.value.urlEncoded)" }.joined(separator: "&").data(using: .utf8)
        let (data, resp) = try await session.data(for: req)
        guard let http = resp as? HTTPURLResponse else { throw OauthGoError.invalidURL(url.absoluteString) }
        return (data, http)
    }

    private func postJSON(_ url: URL, body: [String: String]) async throws -> (Data, HTTPURLResponse) {
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONSerialization.data(withJSONObject: body)
        let (data, resp) = try await session.data(for: req)
        guard let http = resp as? HTTPURLResponse else { throw OauthGoError.invalidURL(url.absoluteString) }
        return (data, http)
    }

    private static func decodeREST<T: Decodable>(_ type: T.Type, _ data: Data, _ status: Int) throws -> T {
        // REST 响应统一包裹为 { code: 0, data: {...} }
        struct Wrapper<T: Decodable>: Decodable { let code: Int; let message: String?; let data: T? }
        let wrapper = try JSONDecoder().decode(Wrapper<T>.self, from: data)
        guard wrapper.code == 0, let payload = wrapper.data else {
            throw OauthGoError.oauth("rest_\(wrapper.code)", wrapper.message ?? "请求失败")
        }
        _ = status
        return payload
    }

    // MARK: - 方式一：OAuth2 + PKCE（推荐）

    /// 生成授权 URL（自行处理浏览器拉起时使用）
    public func makeOAuth2AuthorizeURL(scopes: [String] = ["openid", "profile"]) -> (url: URL, verifier: String, state: String) {
        let verifier = Crypto.pkceVerifier()
        let state = Crypto.randomState()
        var comp = URLComponents(string: config.authorizeURL)!
        comp.queryItems = [
            .init(name: "response_type", value: "code"),
            .init(name: "client_id", value: config.appID),
            .init(name: "redirect_uri", value: config.redirectURI),
            .init(name: "scope", value: scopes.joined(separator: " ")),
            .init(name: "state", value: state),
            .init(name: "code_challenge", value: Crypto.pkceChallengeS256(verifier: verifier)),
            .init(name: "code_challenge_method", value: "S256")
        ]
        return (comp.url!, verifier, state)
    }

    /// 用 code + verifier 兑换令牌（公共客户端，无需 client_secret）
    public func exchangeOAuth2Code(_ code: String, verifier: String) async throws -> OauthGoTokens {
        let (data, status) = try await post(URL(string: config.tokenURL)!, form: [
            "grant_type": "authorization_code",
            "client_id": config.appID,
            "code": code,
            "redirect_uri": config.redirectURI,
            "code_verifier": verifier
        ])
        let tokens = try JSONDecoder().decode(OauthGoTokens.self, from: data)
        if let e = tokens.error {
            throw OauthGoError.oauth(e, tokens.errorDescription ?? "令牌兑换失败（HTTP \(status.statusCode)）")
        }
        return tokens
    }

    /// 获取 OIDC userinfo
    public func fetchUserinfo(accessToken: String) async throws -> OauthGoUserinfo {
        var req = URLRequest(url: URL(string: config.userinfoURL)!)
        req.setValue("Bearer \(accessToken)", forHTTPHeaderField: "Authorization")
        let (data, resp) = try await session.data(for: req)
        guard let http = resp as? HTTPURLResponse else { throw OauthGoError.invalidURL(config.userinfoURL) }
        guard (200..<300).contains(http.statusCode) else {
            throw OauthGoError.http(http.statusCode, String(data: data, encoding: .utf8) ?? "")
        }
        return try JSONDecoder().decode(OauthGoUserinfo.self, from: data)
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
        guard let comp = URLComponents(url: callbackURL, resolvingAgainstBaseURL: false) else {
            throw OauthGoError.invalidRedirect(callbackURL.absoluteString)
        }
        let query = comp.queryItems ?? []
        if let e = query.first(where: { $0.name == "error" })?.value {
            throw OauthGoError.oauth(e, query.first(where: { $0.name == "error_description" })?.value ?? "授权失败")
        }
        guard let code = query.first(where: { $0.name == "code" })?.value, !code.isEmpty else {
            throw OauthGoError.invalidRedirect(callbackURL.absoluteString)
        }
        let state = query.first(where: { $0.name == "state" })?.value ?? ""
        if !expectedState.isEmpty && state != expectedState {
            throw OauthGoError.stateMismatch
        }
        let tokens = try await exchangeOAuth2Code(code, verifier: verifier)
        let userinfo = try? await fetchUserinfo(accessToken: tokens.accessToken)
        return OauthGoSession(tokens: tokens, userinfo: userinfo, restUser: nil, provider: "oauth2")
    }

    // MARK: - 方式二：REST 签名（兼容彩虹生态）

    /// 获取渠道授权页地址（需内嵌 AppKey）
    public func restLoginURL(type: String) async throws -> URL {
        guard !config.appKey.isEmpty else { throw OauthGoError.missingAppKey }
        let body: [String: String] = [
            "appid": config.appID,
            "appkey": config.appKey,
            "type": type,
            "redirect_uri": config.redirectURI
        ]
        struct LoginData: Decodable { let url: String }
        let (data, status) = try await postJSON(URL(string: config.restLoginURL)!, body: body)
        let payload = try Self.decodeREST(LoginData.self, data, status.statusCode)
        guard let url = URL(string: payload.url) else { throw OauthGoError.invalidURL(payload.url) }
        return url
    }

    /// REST code 换用户信息（签名校验）
    public func restExchange(type: String, code: String) async throws -> OauthGoSession {
        guard !config.appKey.isEmpty else { throw OauthGoError.missingAppKey }
        let sign = Crypto.restSign(["appid": config.appID, "code": code, "type": type], appKey: config.appKey)
        let (data, status) = try await postJSON(URL(string: config.restUserinfoURL)!, body: [
            "appid": config.appID, "code": code, "type": type, "sign": sign
        ])
        let payload = try Self.decodeREST([String: AnyCodableValue].self, data, status.statusCode)
        let nickname = payload["nickname"]?.stringValue
        let userinfo = OauthGoUserinfo(
            sub: payload["openid"]?.stringValue ?? "",
            name: nickname, preferredUsername: nickname, nickname: nickname,
            picture: payload["avatar"]?.stringValue,
            email: payload["email"]?.stringValue, phone: nil
        )
        return OauthGoSession(tokens: nil, userinfo: userinfo, restUser: payload, provider: type)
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

    public struct DeviceAuth: Sendable {
        public let deviceCode: String
        public let userCode: String
        public let verificationURI: URL
        public let verificationURIComplete: URL
        public let expiresIn: Int
        public let interval: Int
    }

    /// 发起设备码授权（需 AppKey：设备码无法像 scheme 那样绑定客户端，公开发起会被用于跨设备钓鱼）
    public func deviceAuthorize(scopes: [String] = ["openid", "profile"]) async throws -> DeviceAuth {
        guard !config.appKey.isEmpty else { throw OauthGoError.missingAppKey }
        let (data, status) = try await post(URL(string: config.deviceAuthorizeURL)!, form: [
            "client_id": config.appID,
            "client_secret": config.appKey,
            "scope": scopes.joined(separator: " ")
        ])
        guard (200..<300).contains(status.statusCode) else {
            throw OauthGoError.http(status.statusCode, String(data: data, encoding: .utf8) ?? "")
        }
        struct Resp: Decodable {
            let deviceCode: String; let userCode: String
            let verificationUri: String; let verificationUriComplete: String
            let expiresIn: Int; let interval: Int
            enum CodingKeys: String, CodingKey {
                case deviceCode = "device_code", userCode = "user_code"
                case verificationUri = "verification_uri"
                case verificationUriComplete = "verification_uri_complete"
                case expiresIn = "expires_in", interval
            }
        }
        let r = try JSONDecoder().decode(Resp.self, from: data)
        return DeviceAuth(
            deviceCode: r.deviceCode, userCode: r.userCode,
            verificationURI: URL(string: r.verificationUri)!,
            verificationURIComplete: URL(string: r.verificationUriComplete)!,
            expiresIn: r.expiresIn, interval: r.interval
        )
    }

    /// 轮询设备码直至批准 / 拒绝 / 过期（自动处理 slow_down 与 authorization_pending）
    public func devicePollUntilDone(_ auth: DeviceAuth, deadline: Date? = nil) async throws -> OauthGoSession {
        var interval = max(auth.interval, 2)
        let limit = deadline ?? Date().addingTimeInterval(TimeInterval(auth.expiresIn))
        while Date() < limit {
            try await Task.sleep(nanoseconds: UInt64(interval) * 1_000_000_000)
            let (data, status) = try await post(URL(string: config.tokenURL)!, form: [
                "grant_type": "urn:ietf:params:oauth:grant-type:device_code",
                "device_code": auth.deviceCode,
                "client_id": config.appID,
                "client_secret": config.appKey
            ])
            let tokens = try JSONDecoder().decode(OauthGoTokens.self, from: data)
            switch tokens.error {
            case "authorization_pending": continue
            case "slow_down": interval += 5; continue
            case "expired_token": throw OauthGoError.oauth("expired_token", "设备码已过期，请重新发起")
            case "access_denied": throw OauthGoError.oauth("access_denied", "用户拒绝了授权")
            case .some(let e): throw OauthGoError.oauth(e, tokens.errorDescription ?? "")
            case .none:
                _ = status
                let userinfo = try? await fetchUserinfo(accessToken: tokens.accessToken)
                return OauthGoSession(tokens: tokens, userinfo: userinfo, restUser: nil, provider: "device_code")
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
        await MainActor.run { UIApplication.shared.open(url, options: [:], completionHandler: nil) }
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
}

/// ASWebAuthenticationSession 的展示上下文
final class WebAuthContextProvider: NSObject, ASWebAuthenticationPresentationContextProviding {
    private let window: UIWindow
    init(window: UIWindow) { self.window = window }

    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor { window }
}

private extension String {
    var urlEncoded: String {
        addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? self
    }
}
