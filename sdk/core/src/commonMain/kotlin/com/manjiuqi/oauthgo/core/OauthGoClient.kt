package com.manjiuqi.oauthgo.core

/**
 * OauthGo 跨三端共享核心客户端：协议编排全部在此实现，三端壳层仅提供
 * HttpTransport、浏览器会话（scheme 拉起/回跳捕获）与安全随机数。
 *
 * API 为同步阻塞式——线程模型由壳层决定（Android 协程/IO 线程、iOS 后台队列、
 * ArkTS TaskPool），保持核心零第三方依赖。
 *
 * @param baseUrl 服务端根地址，如 https://sso.example.com
 * @param appId   应用 appid
 * @param appKey  应用 appkey（REST / 设备码协议必填；纯 OAuth2 公共客户端可空）
 * @param transport 平台 HTTP 实现
 */
class OauthGoClient(
    private val baseUrl: String,
    private val appId: String,
    private val appKey: String?,
    private val transport: HttpTransport,
) {
    init {
        require(baseUrl.startsWith("http://") || baseUrl.startsWith("https://")) {
            "baseUrl 必须以 http(s):// 开头"
        }
    }

    // ---------- REST 协议（/api/v1/oauth/*，需要 AppKey） ----------

    /** 创建登录会话：返回第三方渠道授权页地址，壳层用浏览器打开并等待回调。 */
    fun restLogin(type: String, redirectUri: String? = null): RestLoginResult {
        val appKey = requireAppKey()
        val data = postRest(
            "/api/v1/oauth/login",
            linkedMapOf(
                "appid" to appId,
                "appkey" to appKey,
                "type" to type,
                "redirect_uri" to (redirectUri ?: ""),
            ),
        )
        val url = data.str("url") ?: throw OauthGoException("响应缺少登录地址", -1)
        return RestLoginResult(url, data.str("type") ?: type)
    }

    /** 用回调授权码换取用户信息（服务端签名校验）。 */
    fun restUserInfo(code: String, type: String): OauthUserInfo {
        val appKey = requireAppKey()
        val params = linkedMapOf("appid" to appId, "code" to code, "type" to type)
        params["sign"] = Signing.compute(params, appKey)
        return OauthUserInfo.fromJson(postRest("/api/v1/oauth/userinfo", params))
    }

    /** 按第三方 UID 查询本站绑定用户。 */
    fun restQuery(type: String, socialUid: String): OauthUserInfo {
        val appKey = requireAppKey()
        val params = linkedMapOf("appid" to appId, "type" to type, "social_uid" to socialUid)
        params["sign"] = Signing.compute(params, appKey)
        return OauthUserInfo.fromJson(postRest("/api/v1/oauth/query", params))
    }

    // ---------- 设备码：REST 风格端点（/api/v1/device/*） ----------

    /** 签发设备码；壳层展示 user_code 并引导用户打开 [DeviceAuthResult.verificationUrl]。 */
    fun deviceAuthorize(scope: String? = null): DeviceAuthResult {
        val appKey = requireAppKey()
        val params = linkedMapOf("appid" to appId, "appkey" to appKey)
        if (!scope.isNullOrEmpty()) params["scope"] = scope
        return deviceAuthResultFromJson(postRest("/api/v1/device/authorize", params))
    }

    /** 单次轮询。循环、计时与取消由壳层负责，按 [DevicePollResult.nextAction] 决策。 */
    fun devicePoll(deviceCode: String): DevicePollResult {
        val appKey = requireAppKey()
        return devicePollResultFromJson(
            postRest(
                "/api/v1/device/poll",
                linkedMapOf("appid" to appId, "appkey" to appKey, "device_code" to deviceCode),
            ),
        )
    }
    // ---------- 设备码：标准 RFC 8628 端点（/device/authorize + /token） ----------

    /**
     * 标准设备授权端点。本平台设备码端点要求客户端认证（防跨设备钓鱼）：
     * secret 缺省取 appKey。
     */
    fun deviceAuthorizeStandard(scope: String? = null, clientSecret: String? = null): DeviceAuthResult {
        val form = linkedMapOf("client_id" to appId)
        val secret = clientSecret ?: appKey
        if (!secret.isNullOrEmpty()) form["client_secret"] = secret
        if (!scope.isNullOrEmpty()) form["scope"] = scope
        val resp = postForm("/device/authorize", form)
        if (resp.statusCode >= 400) throw tokenErrorFromBody(resp)
        val root = Json.parseObject(resp.body)
        return DeviceAuthResult(
            deviceCode = root.str("device_code") ?: throw OauthGoException("响应缺少 device_code", -1),
            userCode = root.str("user_code") ?: "",
            verificationUri = root.str("verification_uri") ?: "",
            verificationUriComplete = root.str("verification_uri_complete") ?: "",
            expiresIn = root.intVal("expires_in") ?: 0,
            interval = root.intVal("interval") ?: DevicePollResult.DEFAULT_POLL_INTERVAL,
        )
    }

    /**
     * 标准设备码 grant 单次请求；pending / slow_down 是正常中间态，
     * 由 [DeviceTokenResult] 区分，终态令牌在 [DeviceTokenResult.Success]。
     */
    fun deviceTokenStandard(deviceCode: String, clientSecret: String? = null): DeviceTokenResult {
        val form = linkedMapOf(
            "grant_type" to GRANT_DEVICE_CODE,
            "device_code" to deviceCode,
            "client_id" to appId,
        )
        val secret = clientSecret ?: appKey
        if (!secret.isNullOrEmpty()) form["client_secret"] = secret
        val resp = postForm("/token", form)
        val root = Json.parseObject(resp.body)
        if (resp.statusCode >= 400 || root.containsKey("error")) {
            val error = root.str("error") ?: "server_error"
            val desc = root.str("error_description") ?: error
            return when (error) {
                "authorization_pending" -> DeviceTokenResult.Pending
                "slow_down" -> DeviceTokenResult.SlowDown
                else -> DeviceTokenResult.Failure(OauthGoException(desc, resp.statusCode))
            }
        }
        return DeviceTokenResult.Success(TokenResponse.fromJson(root))
    }

    // ---------- OAuth2 / OIDC 公共客户端（免 AppKey，scheme 回跳强制 PKCE） ----------

    /** 构造授权页 URL（scheme 回跳必须携带 PKCE）。 */
    fun oauth2AuthorizeUrl(
        redirectUri: String,
        codeChallenge: String,
        state: String,
        scope: String = "openid profile",
    ): String = buildString {
        append(baseUrl.trimEnd('/'))
        append("/authorize?")
        append(
            Urls.buildQuery(
                linkedMapOf(
                    "response_type" to "code",
                    "client_id" to appId,
                    "redirect_uri" to redirectUri,
                    "scope" to scope,
                    "state" to state,
                    "code_challenge" to codeChallenge,
                    "code_challenge_method" to "S256",
                ),
            ),
        )
    }

    /** 授权码兑换令牌（公共客户端免密，code_verifier 必填）。 */
    fun oauth2ExchangeCode(code: String, redirectUri: String, codeVerifier: String): TokenResponse =
        parseTokenResponse(
            postForm(
                "/token",
                linkedMapOf(
                    "grant_type" to "authorization_code",
                    "client_id" to appId,
                    "code" to code,
                    "redirect_uri" to redirectUri,
                    "code_verifier" to codeVerifier,
                ),
            ),
        )

    /** 刷新令牌（服务端校验 redirect_uri 一致性，如首次交换时使用请回传）。 */
    fun oauth2Refresh(refreshToken: String, redirectUri: String? = null, clientSecret: String? = null): TokenResponse {
        val form = linkedMapOf(
            "grant_type" to "refresh_token",
            "client_id" to appId,
            "refresh_token" to refreshToken,
        )
        val secret = clientSecret ?: appKey
        if (!secret.isNullOrEmpty()) form["client_secret"] = secret
        if (!redirectUri.isNullOrEmpty()) form["redirect_uri"] = redirectUri
        return parseTokenResponse(postForm("/token", form))
    }

    /** OIDC userinfo。 */
    fun oauth2Userinfo(accessToken: String): OidcUserinfo {
        val resp = transport.execute(
            HttpRequest(
                method = "GET",
                url = endpoint("/userinfo"),
                headers = mapOf("Authorization" to "Bearer $accessToken", "Accept" to "application/json"),
            ),
        )
        val root = Json.parseObject(resp.body)
        if (resp.statusCode >= 400) {
            throw OauthGoException(
                root.str("error_description") ?: root.str("error") ?: "userinfo 请求失败(${resp.statusCode})",
                resp.statusCode,
            )
        }
        return OidcUserinfo.fromJson(root)
    }

    // ---------- 工具 ----------

    /** 解析回调并校验 state（防 CSRF）；成功返回携带 code 的结果。 */
    fun parseCallback(uri: String, expectedState: String? = null): CallbackResult =
        Callbacks.parse(uri, expectedState)

    private fun endpoint(path: String): String = baseUrl.trimEnd('/') + path

    private fun requireAppKey(): String =
        appKey?.takeIf { it.isNotEmpty() }
            ?: throw OauthGoException("该接口需要 AppKey（REST / 设备码协议）", -1)

    /** REST 端点：参数走 URL 查询串（服务端 restParams 支持），响应为统一包裹结构。 */
    private fun postRest(path: String, params: Map<String, String>): Map<String, Any?> {
        val url = endpoint(path) + "?" + Urls.buildQuery(params)
        val resp = transport.execute(
            HttpRequest(method = "POST", url = url, headers = mapOf("Accept" to "application/json")),
        )
        if (resp.statusCode >= 500) {
            throw OauthGoException("服务端错误(${resp.statusCode})", resp.statusCode)
        }
        return unwrapRestResponse(resp.body)
    }

    /** OAuth2 端点：form 编码 POST（服务端 c.PostForm 解析）。 */
    private fun postForm(path: String, params: Map<String, String>): HttpResponse =
        transport.execute(
            HttpRequest(
                method = "POST",
                url = endpoint(path),
                headers = mapOf(
                    "Content-Type" to "application/x-www-form-urlencoded",
                    "Accept" to "application/json",
                ),
                body = Urls.buildQuery(params),
            ),
        )

    private fun parseTokenResponse(resp: HttpResponse): TokenResponse {
        val root = Json.parseObject(resp.body)
        if (resp.statusCode >= 400 || root.containsKey("error")) {
            throw OauthGoException(
                root.str("error_description") ?: root.str("error") ?: "令牌请求失败(${resp.statusCode})",
                resp.statusCode,
            )
        }
        return TokenResponse.fromJson(root)
    }

    private fun tokenErrorFromBody(resp: HttpResponse): OauthGoException {
        val root = runCatching { Json.parseObject(resp.body) }.getOrNull()
        return OauthGoException(
            root?.str("error_description") ?: root?.str("error") ?: "请求失败(${resp.statusCode})",
            resp.statusCode,
        )
    }

    companion object {
        /** RFC 8628 设备码 grant 类型。 */
        const val GRANT_DEVICE_CODE = "urn:ietf:params:oauth:grant-type:device_code"
    }
}

internal fun deviceAuthResultFromJson(data: Map<String, Any?>): DeviceAuthResult = DeviceAuthResult(
    deviceCode = data.str("device_code") ?: throw OauthGoException("响应缺少 device_code", -1),
    userCode = data.str("user_code") ?: "",
    verificationUri = data.str("verification_uri") ?: "",
    verificationUriComplete = data.str("verification_uri_complete") ?: "",
    expiresIn = data.intVal("expires_in") ?: 0,
    interval = data.intVal("interval") ?: DevicePollResult.DEFAULT_POLL_INTERVAL,
)

internal fun devicePollResultFromJson(data: Map<String, Any?>): DevicePollResult = DevicePollResult(
    status = data.str("status") ?: throw OauthGoException("响应缺少 status", -1),
    code = data.str("code"),
    type = data.str("type"),
    sign = data.str("sign"),
    interval = data.intVal("interval"),
)
