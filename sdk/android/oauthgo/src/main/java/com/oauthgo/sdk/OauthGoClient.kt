package com.oauthgo.sdk

import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder

/**
 * OauthGo 客户端：OAuth2+PKCE / REST 签名 / 设备码（RFC 8628）三栈合一。
 *
 * 全部网络请求走调用线程之外的 IO 调度器（suspend 函数），UI 层直接在协程中调用。
 */
class OauthGoClient(
    private val context: Context,
    private val config: OauthGoConfig
) {

    // ---------- 网络基础 ----------

    private fun httpPost(url: String, form: Map<String, String>): Pair<Int, String> = withContext(Dispatchers.IO) {
        val conn = URL(url).openConnection() as HttpURLConnection
        conn.requestMethod = "POST"
        conn.doOutput = true
        conn.connectTimeout = 15_000
        conn.readTimeout = 30_000
        conn.setRequestProperty("Content-Type", "application/x-www-form-urlencoded")
        conn.outputStream.use { os ->
            os.write(form.entries.joinToString("&") {
                "${URLEncoder.encode(it.key, "UTF-8")}=${URLEncoder.encode(it.value, "UTF-8")}"
            }.toByteArray(Charsets.UTF_8))
        }
        val body = conn.inputStream.use { it.readBytes() }.toString(Charsets.UTF_8)
        conn.responseCode to body
    }

    private fun httpPostJSON(url: String, body: JSONObject): Pair<Int, String> = withContext(Dispatchers.IO) {
        val conn = URL(url).openConnection() as HttpURLConnection
        conn.requestMethod = "POST"
        conn.doOutput = true
        conn.connectTimeout = 15_000
        conn.readTimeout = 30_000
        conn.setRequestProperty("Content-Type", "application/json")
        conn.outputStream.use { it.write(body.toString().toByteArray(Charsets.UTF_8)) }
        val text = conn.inputStream.use { it.readBytes() }.toString(Charsets.UTF_8)
        conn.responseCode to text
    }

    private fun httpGetJSON(url: String, token: String): Pair<Int, String> = withContext(Dispatchers.IO) {
        val conn = URL(url).openConnection() as HttpURLConnection
        conn.requestMethod = "GET"
        conn.connectTimeout = 15_000
        conn.readTimeout = 30_000
        conn.setRequestProperty("Authorization", "Bearer $token")
        val text = conn.inputStream.use { it.readBytes() }.toString(Charsets.UTF_8)
        conn.responseCode to text
    }

    /** 解包 REST 协议统一响应 { code: 0, data: ... } */
    private fun unwrapREST(status: Int, body: String): JSONObject {
        val root = JSONObject(body)
        val code = root.optInt("code", -1)
        if (code != 0) throw OauthGoException("REST 请求失败: ${root.optString("message")}", OauthGoException.Kind.OAUTH)
        _ = status
        return root.optJSONObject("data") ?: JSONObject()
    }

    // ---------- 浏览器 ----------

    /** 用 Custom Tabs 拉起浏览器（第三方渠道登录页禁止内嵌 WebView，会被封禁） */
    fun openBrowser(url: String) {
        CustomTabsIntent.Builder().build().launchUrl(context, Uri.parse(url))
    }

    // ---------- 方式一：OAuth2 + PKCE（推荐） ----------

    /** 生成授权 URL 与 PKCE 素材（自行处理拉起浏览器时使用） */
    fun makeOAuth2AuthorizeURL(scopes: List<String> = listOf("openid", "profile")): OAuth2AuthorizeRequest {
        val verifier = Crypto.pkceVerifier()
        val state = Crypto.randomState()
        val url = "${config.authorizeURL}?response_type=code" +
            "&client_id=${enc(config.appID)}" +
            "&redirect_uri=${enc(config.redirectURI)}" +
            "&scope=${enc(scopes.joinToString(" "))}" +
            "&state=$state" +
            "&code_challenge=${Crypto.pkceChallengeS256(verifier)}" +
            "&code_challenge_method=S256"
        return OAuth2AuthorizeRequest(url, verifier, state)
    }

    data class OAuth2AuthorizeRequest(val url: String, val verifier: String, val state: String)

    /** 用 code + verifier 兑换令牌（公共客户端，无需 client_secret） */
    suspend fun exchangeOAuth2Code(code: String, verifier: String): OauthGoTokens {
        val (status, body) = httpPost(config.tokenURL, mapOf(
            "grant_type" to "authorization_code",
            "client_id" to config.appID,
            "code" to code,
            "redirect_uri" to config.redirectURI,
            "code_verifier" to verifier
        ))
        val json = JSONObject(body)
        if (json.has("error")) throw OauthGoException.oauth(json.getString("error"), json.optStringOrNull("error_description"))
        _ = status
        return OauthGoTokens.fromJSON(json)
    }

    /** 获取 OIDC userinfo */
    suspend fun fetchUserinfo(accessToken: String): OauthGoUserinfo {
        val (status, body) = httpGetJSON(config.userinfoURL, accessToken)
        if (status != 200) throw OauthGoException("userinfo HTTP $status: $body", OauthGoException.Kind.HTTP)
        return OauthGoUserinfo.fromJSON(JSONObject(body))
    }

    /** 拉起浏览器完成 OAuth2 + PKCE 登录；返回发起请求，等 scheme 回跳后调 [handleOAuth2Callback] */
    fun startOAuth2Login(scopes: List<String> = listOf("openid", "profile")): OAuth2AuthorizeRequest {
        val req = makeOAuth2AuthorizeURL(scopes)
        openBrowser(req.url)
        return req
    }

    /** 处理 scheme 回跳 URL（Activity 的 onNewIntent / onCreate 中把 intent.data 交给本方法） */
    suspend fun handleOAuth2Callback(data: Uri, request: OAuth2AuthorizeRequest): OauthGoSession {
        val code = data.getQueryParameter("code")
            ?: throw OauthGoException("回跳缺少 code: $data", OauthGoException.Kind.OAUTH)
        val state = data.getQueryParameter("state") ?: ""
        if (state != request.state) throw OauthGoException.stateMismatch()
        val tokens = exchangeOAuth2Code(code, request.verifier)
        val userinfo = runCatching { fetchUserinfo(tokens.accessToken) }.getOrNull()
        return OauthGoSession(tokens, userinfo, null, "oauth2")
    }

    // ---------- 方式二：REST 签名（兼容彩虹生态） ----------

    /** 获取渠道授权页地址（需内嵌 AppKey），并自动拉起浏览器 */
    suspend fun startRESTLogin(type: String) {
        guardAppKey()
        val body = JSONObject()
            .put("appid", config.appID)
            .put("appkey", config.appKey)
            .put("type", type)
            .put("redirect_uri", config.redirectURI)
        val (status, text) = httpPostJSON(config.restLoginURL, body)
        val url = unwrapREST(status, text).optString("url")
        if (url.isBlank()) throw OauthGoException("登录地址获取失败", OauthGoException.Kind.OAUTH)
        openBrowser(url)
    }

    /** REST code 换用户信息（签名校验） */
    suspend fun restExchange(type: String, code: String): OauthGoSession {
        guardAppKey()
        val sign = Crypto.restSign(mapOf("appid" to config.appID, "code" to code, "type" to type), config.appKey)
        val body = JSONObject()
            .put("appid", config.appID)
            .put("code", code)
            .put("type", type)
            .put("sign", sign)
        val (status, text) = httpPostJSON(config.restUserinfoURL, body)
        val user = unwrapREST(status, text)
        return OauthGoSession(null, null, user, type)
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
    suspend fun deviceAuthorize(scopes: List<String> = listOf("openid", "profile")): OauthGoDeviceAuth {
        guardAppKey()
        val (status, body) = httpPost(config.deviceAuthorizeURL, mapOf(
            "client_id" to config.appID,
            "client_secret" to config.appKey,
            "scope" to scopes.joinToString(" ")
        ))
        if (status != 200) throw OauthGoException("device authorize HTTP $status: $body", OauthGoException.Kind.HTTP)
        val json = JSONObject(body)
        return OauthGoDeviceAuth(
            deviceCode = json.getString("device_code"),
            userCode = json.getString("user_code"),
            verificationUri = json.getString("verification_uri"),
            verificationUriComplete = json.getString("verification_uri_complete"),
            expiresIn = json.getLong("expires_in"),
            interval = json.optLong("interval", 5)
        )
    }

    /** 单次设备码轮询（标准 token 端点）。返回结果或 null（pending / slow_down 需继续轮询） */
    suspend fun devicePollOnce(auth: OauthGoDeviceAuth): DevicePollResult {
        val (_, body) = httpPost(config.tokenURL, mapOf(
            "grant_type" to "urn:ietf:params:oauth:grant-type:device_code",
            "device_code" to auth.deviceCode,
            "client_id" to config.appID,
            "client_secret" to config.appKey
        ))
        val json = JSONObject(body)
        return when (val error = json.optStringOrNull("error")) {
            null -> DevicePollResult.Done(
                OauthGoSession(OauthGoTokens.fromJSON(json), runCatching { fetchUserinfo(json.getString("access_token")) }.getOrNull(), null, "device_code")
            )
            "authorization_pending" -> DevicePollResult.Pending
            "slow_down" -> DevicePollResult.SlowDown
            else -> DevicePollResult.Failed(error, json.optStringOrNull("error_description"))
        }
    }

    sealed class DevicePollResult {
        object Pending : DevicePollResult()
        object SlowDown : DevicePollResult()
        data class Done(val session: OauthGoSession) : DevicePollResult()
        data class Failed(val error: String, val description: String?) : DevicePollResult()
    }

    /** 设备码一步到位：发起 → 打开 verification_uri_complete → 自动轮询（含 slow_down 退避） */
    suspend fun deviceLogin(scopes: List<String> = listOf("openid", "profile"), onUserCode: ((String) -> Unit)? = null): OauthGoSession {
        val auth = deviceAuthorize(scopes)
        onUserCode?.invoke(auth.userCode)
        openBrowser(auth.verificationUriComplete)
        var interval = maxOf(auth.interval, 2) * 1000L
        val deadline = System.currentTimeMillis() + auth.expiresIn * 1000L
        while (System.currentTimeMillis() < deadline) {
            Thread.sleep(interval)
            when (val r = devicePollOnce(auth)) {
                is DevicePollResult.Pending -> continue
                is DevicePollResult.SlowDown -> interval += 5000
                is DevicePollResult.Done -> return r.session
                is DevicePollResult.Failed -> throw OauthGoException.oauth(r.error, r.description)
            }
        }
        throw OauthGoException.oauth("expired_token", "设备码已过期，请重新发起")
    }

    private fun guardAppKey() {
        if (config.appKey.isBlank()) throw OauthGoException.missingAppKey()
    }

    private fun enc(s: String) = URLEncoder.encode(s, "UTF-8")
}
