package com.manjiuqi.oauthgo.sdk

import com.manjiuqi.oauthgo.core.TokenResponse
import java.security.SecureRandom

/** OauthGo 接入配置 */
data class OauthGoConfig(
    /** OauthGo 服务地址，如 https://sso.example.com */
    val host: String,
    /** 应用 AppID（OAuth2 client_id） */
    val appID: String,
    /** 应用 AppKey（REST / 设备码模式需要；OAuth2+PKCE 公共客户端可不内嵌） */
    val appKey: String = "",
    /** 已在应用后台登记的自定义 scheme（不含 ://） */
    val scheme: String,
    /** scheme 回跳落点路径，默认 /oauth/callback */
    val callbackPath: String = "/oauth/callback"
) {
    /** scheme://oauth/path 形态的回跳地址 */
    val redirectURI: String get() = "$scheme://oauth$callbackPath"
}

/** OAuth2 令牌响应 */
data class OauthGoTokens(
    val accessToken: String,
    val tokenType: String?,
    val expiresIn: Long?,
    val refreshToken: String?,
    val idToken: String?,
    val scope: String?
) {
    companion object {
        fun fromCore(t: TokenResponse): OauthGoTokens = OauthGoTokens(
            accessToken = t.accessToken,
            tokenType = t.tokenType,
            expiresIn = t.expiresIn,
            refreshToken = t.refreshToken,
            idToken = t.idToken,
            scope = t.scope
        )
    }
}

/** /userinfo 响应（OIDC 标准字段 + 平台扩展） */
data class OauthGoUserinfo(
    val sub: String,
    val name: String?,
    val preferredUsername: String?,
    val nickname: String?,
    val picture: String?,
    val email: String?,
    val phone: String?
)

/** REST 模式的渠道用户信息（open_id / nickname / avatar 等） */
data class OauthGoRestUser(
    val type: String,
    val openid: String,
    val unionid: String,
    val nickname: String,
    val avatar: String,
    val email: String,
    val gender: String,
    val location: String,
    val accessToken: String,
    val ip: String
)

/** 一次完整登录得到的会话 */
data class OauthGoSession(
    val tokens: OauthGoTokens?,
    val userinfo: OauthGoUserinfo?,
    /** REST 模式下为渠道用户信息 */
    val restUser: OauthGoRestUser?,
    /** 本次登录使用的平台渠道（如 gitee / wechat），设备码模式为 device_code */
    val provider: String
)

/** 设备码授权响应（RFC 8628 §3.2） */
data class OauthGoDeviceAuth(
    val deviceCode: String,
    val userCode: String,
    val verificationUri: String,
    val verificationUriComplete: String,
    val expiresIn: Long,
    val interval: Long
) {
    /** 浏览器直接打开的审批页地址（已预填 user_code） */
    val verificationUrl: String get() = verificationUriComplete.ifBlank { verificationUri }
}

/** SDK 错误 */
class OauthGoException(message: String, val kind: Kind = Kind.GENERIC, cause: Throwable? = null) :
    Exception(message, cause) {
    enum class Kind { GENERIC, CANCELLED, OAUTH, HTTP, MISSING_APP_KEY, STATE_MISMATCH }

    companion object {
        fun cancelled() = OauthGoException("用户取消了登录", Kind.CANCELLED)
        fun missingAppKey() = OauthGoException("REST / 设备码模式需要配置 appKey", Kind.MISSING_APP_KEY)
        fun stateMismatch() = OauthGoException("state 校验失败，请重试", Kind.STATE_MISMATCH)

        /** 包装共享核心抛出的协议错误（签名失败 / state 不匹配 / 服务端业务码等） */
        fun fromCore(e: com.manjiuqi.oauthgo.core.OauthGoException): OauthGoException =
            OauthGoException(e.message ?: "登录失败", Kind.OAUTH, e)
    }
}

/** 安全随机数（壳层职责：平台 CSPRNG；核心只做派生与校验） */
internal object Secure {
    private val random = SecureRandom()
    private const val ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"

    /** PKCE code_verifier（RFC 7636：43~128 位 URL 安全字符） */
    fun pkceVerifier(length: Int = 64): String = randomString(length)

    /** OAuth2 state */
    fun randomState(length: Int = 24): String = randomString(length)

    private fun randomString(length: Int): String {
        val sb = StringBuilder(length)
        // 拒绝采样消除模偏差：91*2=182 以内均匀映射到字母表
        while (sb.length < length) {
            val bytes = ByteArray(1)
            random.nextBytes(bytes)
            val b = bytes[0].toInt() and 0xFF
            if (b < ALPHABET.length * 2) sb.append(ALPHABET[b % ALPHABET.length])
        }
        return sb.toString()
    }
}
