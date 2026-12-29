package com.manjiuqi.oauthgo.sdk

import android.content.Context
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent
import com.manjiuqi.oauthgo.core.Callbacks
import com.manjiuqi.oauthgo.core.DeviceTokenResult
import com.manjiuqi.oauthgo.core.OauthGoClient as CoreClient
import com.manjiuqi.oauthgo.core.Pkce
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * OauthGo 客户端：OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三栈合一。
 *
 * 协议编排全部在共享核心 [CoreClient]（com.manjiuqi.oauthgo:core，KMP 三端同源），
 * 本壳层只提供平台能力：HTTP 传输、Custom Tabs 浏览器会话、安全随机数与协程线程模型。
 *
 * 全部网络请求走 IO 调度器（suspend 函数），UI 层直接在协程中调用。
 */
class OauthGoClient(
    private val context: Context,
    private val config: OauthGoConfig
) {

    private val transport = AndroidHttpTransport()
    private val core = CoreClient(
        baseUrl = config.host,
        appId = config.appID,
        appKey = config.appKey.ifBlank { null },
        transport = transport,
    )

    // ---------- 浏览器 ----------

    /** 用 Custom Tabs 拉起浏览器（第三方渠道登录页禁止内嵌 WebView，会被封禁） */
    fun openBrowser(url: String) {
        CustomTabsIntent.Builder().build().launchUrl(context, Uri.parse(url))
    }

    // ---------- 方式一：OAuth2 + PKCE（推荐） ----------

    /** 生成授权 URL 与 PKCE 素材（自行处理拉起浏览器时使用） */
    fun makeOAuth2AuthorizeURL(scopes: List<String> = listOf("openid", "profile")): OAuth2AuthorizeRequest {
        val verifier = Secure.pkceVerifier(Pkce.VERIFIER_LENGTH)
        val state = Secure.randomState()
        val url = core.oauth2AuthorizeUrl(
            redirectUri = config.redirectURI,
            codeChallenge = Pkce.challengeS256(verifier),
            state = state,
            scope = scopes.joinToString(" "),
        )
        return OAuth2AuthorizeRequest(url, verifier, state)
    }

    data class OAuth2AuthorizeRequest(val url: String, val verifier: String, val state: String)

    /** 用 code + verifier 兑换令牌（公共客户端，无需 client_secret） */
    suspend fun exchangeOAuth2Code(code: String, verifier: String): OauthGoTokens = withContext(Dispatchers.IO) {
        OauthGoTokens.fromCore(core.oauth2ExchangeCode(code, config.redirectURI, verifier))
    }

    /** 获取 OIDC userinfo */
    suspend fun fetchUserinfo(accessToken: String): OauthGoUserinfo = withContext(Dispatchers.IO) {
        val ui = core.oauth2Userinfo(accessToken)
        OauthGoUserinfo(ui.sub, ui.name, ui.preferredUsername, ui.nickname, ui.picture, ui.email, null)
    }

    /** 拉起浏览器完成 OAuth2 + PKCE 登录；返回发起请求，等 scheme 回跳后调 [handleOAuth2Callback] */
    fun startOAuth2Login(scopes: List<String> = listOf("openid", "profile")): OAuth2AuthorizeRequest {
        val req = makeOAuth2AuthorizeURL(scopes)
        openBrowser(req.url)
        return req
    }

    /** 处理 scheme 回跳 URL（Activity 的 onNewIntent / onCreate 中把 intent.data 交给本方法） */
    suspend fun handleOAuth2Callback(data: Uri, request: OAuth2AuthorizeRequest): OauthGoSession {
        val callback = try {
            Callbacks.parse(data.toString(), request.state)
        } catch (e: com.manjiuqi.oauthgo.core.OauthGoException) {
            throw OauthGoException.fromCore(e)
        }
        val tokens = exchangeOAuth2Code(callback.code!!, request.verifier)
        val userinfo = runCatching { fetchUserinfo(tokens.accessToken) }.getOrNull()
        return OauthGoSession(tokens, userinfo, null, "oauth2")
    }

    // ---------- 方式二：REST 签名（兼容彩虹生态） ----------

    /** 获取渠道授权页地址（需内嵌 AppKey），并自动拉起浏览器 */
    suspend fun startRESTLogin(type: String): Unit = withContext(Dispatchers.IO) {
        guardAppKey()
        val result = try {
            core.restLogin(type, config.redirectURI)
        } catch (e: com.manjiuqi.oauthgo.core.OauthGoException) {
            throw OauthGoException.fromCore(e)
        }
        openBrowser(result.url)
    }

    /** REST code 换用户信息（签名校验） */
    suspend fun restExchange(type: String, code: String): OauthGoSession = withContext(Dispatchers.IO) {
        guardAppKey()
        val user = try {
            core.restUserInfo(code, type)
        } catch (e: com.manjiuqi.oauthgo.core.OauthGoException) {
            throw OauthGoException.fromCore(e)
        }
        OauthGoSession(
            tokens = null,
            userinfo = null,
            restUser = OauthGoRestUser(
                type = user.type, openid = user.openid, unionid = user.unionid,
                nickname = user.nickname, avatar = user.avatar, email = user.email,
                gender = user.gender, location = user.location,
                accessToken = user.accessToken, ip = user.ip,
            ),
            provider = type,
        )
    }

    /** 处理 REST 模式的 scheme 回跳（取 type + code 并换取用户信息） */
    suspend fun handleRESTCallback(data: Uri): OauthGoSession {
        val type = data.getQueryParameter("type")
            ?: throw OauthGoException("回跳缺少 type: $data", OauthGoException.Kind.OAUTH)
        val code = data.getQueryParameter("code")
            ?: throw OauthGoException("回跳缺少 code: $data", OauthGoException.Kind.OAUTH)
        return restExchange(type, code)
    }

    // ---------- 方式三：设备码（RFC 8628） ----------

    /** 发起设备码授权（需 AppKey：设备码无法像 scheme 那样绑定客户端，公开发起会被用于跨设备钓鱼） */
    suspend fun deviceAuthorize(scopes: List<String> = listOf("openid", "profile")): OauthGoDeviceAuth =
        withContext(Dispatchers.IO) {
            guardAppKey()
            val auth = try {
                core.deviceAuthorizeStandard(scope = scopes.joinToString(" "))
            } catch (e: com.manjiuqi.oauthgo.core.OauthGoException) {
                throw OauthGoException.fromCore(e)
            }
            OauthGoDeviceAuth(
                deviceCode = auth.deviceCode,
                userCode = auth.userCode,
                verificationUri = auth.verificationUri,
                verificationUriComplete = auth.verificationUriComplete,
                expiresIn = auth.expiresIn.toLong(),
                interval = auth.interval.toLong(),
            )
        }

    /** 单次设备码轮询（标准 token 端点）。Pending / SlowDown 需按返回继续轮询 */
    suspend fun devicePollOnce(auth: OauthGoDeviceAuth): DevicePollResult = withContext(Dispatchers.IO) {
        when (val r = core.deviceTokenStandard(auth.deviceCode)) {
            is DeviceTokenResult.Pending -> DevicePollResult.Pending
            is DeviceTokenResult.SlowDown -> DevicePollResult.SlowDown
            is DeviceTokenResult.Failure ->
                DevicePollResult.Failed(r.error.code.toString(), r.error.message ?: "登录失败")
            is DeviceTokenResult.Success -> DevicePollResult.Done(
                OauthGoSession(
                    OauthGoTokens.fromCore(r.token),
                    runCatching { fetchUserinfo(r.token.accessToken) }.getOrNull(),
                    null,
                    "device_code",
                )
            )
        }
    }

    sealed class DevicePollResult {
        object Pending : DevicePollResult()
        object SlowDown : DevicePollResult()
        data class Done(val session: OauthGoSession) : DevicePollResult()
        data class Failed(val error: String, val description: String?) : DevicePollResult()
    }

    /** 设备码一步到位：发起 → 打开 verification_uri_complete → 自动轮询（含 slow_down 退避） */
    suspend fun deviceLogin(
        scopes: List<String> = listOf("openid", "profile"),
        onUserCode: ((String) -> Unit)? = null
    ): OauthGoSession {
        val auth = deviceAuthorize(scopes)
        onUserCode?.invoke(auth.userCode)
        openBrowser(auth.verificationUrl)
        var interval = maxOf(auth.interval, 2) * 1000L
        val deadline = System.currentTimeMillis() + auth.expiresIn * 1000L
        while (System.currentTimeMillis() < deadline) {
            withContext(Dispatchers.IO) { Thread.sleep(interval) }
            when (val r = devicePollOnce(auth)) {
                is DevicePollResult.Pending -> continue
                is DevicePollResult.SlowDown -> interval += 5000
                is DevicePollResult.Done -> return r.session
                is DevicePollResult.Failed -> throw OauthGoException(r.description ?: "登录失败", OauthGoException.Kind.OAUTH)
            }
        }
        throw OauthGoException("设备码已过期，请重新发起", OauthGoException.Kind.OAUTH)
    }

    private fun guardAppKey() {
        if (config.appKey.isBlank()) throw OauthGoException.missingAppKey()
    }
}
