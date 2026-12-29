package com.oauthgo.sdk

import org.json.JSONObject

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
    /** scheme://host/path 形态的回跳地址 */
    val redirectURI: String get() = "$scheme://oauth$callbackPath"
    val authorizeURL: String get() = "$host/authorize"
    val tokenURL: String get() = "$host/token"
    val userinfoURL: String get() = "$host/userinfo"
    val restLoginURL: String get() = "$host/api/v1/oauth/login"
    val restUserinfoURL: String get() = "$host/api/v1/oauth/userinfo"
    val deviceAuthorizeURL: String get() = "$host/device/authorize"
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
        fun fromJSON(json: JSONObject): OauthGoTokens = OauthGoTokens(
            accessToken = json.optString("access_token"),
            tokenType = json.optStringOrNull("token_type"),
            expiresIn = json.optLongOrNull("expires_in"),
            refreshToken = json.optStringOrNull("refresh_token"),
            idToken = json.optStringOrNull("id_token"),
            scope = json.optStringOrNull("scope")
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
) {
    companion object {
        fun fromJSON(json: JSONObject): OauthGoUserinfo = OauthGoUserinfo(
            sub = json.optString("sub"),
            name = json.optStringOrNull("name"),
            preferredUsername = json.optStringOrNull("preferred_username"),
            nickname = json.optStringOrNull("nickname"),
            picture = json.optStringOrNull("picture"),
            email = json.optStringOrNull("email"),
            phone = json.optStringOrNull("phone")
        )
    }
}

/** 一次完整登录得到的会话 */
data class OauthGoSession(
    val tokens: OauthGoTokens?,
    val userinfo: OauthGoUserinfo?,
    /** REST 模式下为渠道用户信息（open_id / nickname / avatar 等） */
    val restUser: JSONObject?,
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
)

/** SDK 错误 */
class OauthGoException(message: String, val kind: Kind = Kind.GENERIC) : Exception(message) {
    enum class Kind { GENERIC, CANCELLED, OAUTH, HTTP, MISSING_APP_KEY, STATE_MISMATCH }

    companion object {
        fun cancelled() = OauthGoException("用户取消了登录", Kind.CANCELLED)
        fun missingAppKey() = OauthGoException("REST / 设备码模式需要配置 appKey", Kind.MISSING_APP_KEY)
        fun stateMismatch() = OauthGoException("state 校验失败，请重试", Kind.STATE_MISMATCH)
        fun oauth(error: String, description: String?) =
            OauthGoException("OAuth 错误 $error: ${description ?: ""}", Kind.OAUTH)
    }
}

internal fun JSONObject.optStringOrNull(key: String): String? =
    if (has(key) && !isNull(key)) getString(key) else null

internal fun JSONObject.optLongOrNull(key: String): Long? =
    if (has(key) && !isNull(key)) getLong(key) else null
