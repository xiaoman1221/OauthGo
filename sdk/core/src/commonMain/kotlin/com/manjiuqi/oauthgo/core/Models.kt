package com.manjiuqi.oauthgo.core

/** 登录会话创建结果：url 为第三方渠道授权页地址，由壳层用浏览器打开并等待回调。 */
class RestLoginResult internal constructor(
    /** 渠道授权页地址 */
    val url: String,
    /** 渠道类型标识 */
    val type: String,
)

/**
 * 设备码签发结果（REST /api/v1/device/authorize 与标准 RFC 8628 端点同构）。
 */
class DeviceAuthResult internal constructor(
    val deviceCode: String,
    val userCode: String,
    val verificationUri: String,
    val verificationUriComplete: String,
    /** 设备码有效期（秒） */
    val expiresIn: Int,
    /** 建议轮询间隔（秒） */
    val interval: Int,
) {
    /** 浏览器直接打开的审批页地址（已预填 user_code）。 */
    val verificationUrl: String
        get() = verificationUriComplete.ifEmpty { verificationUri }
}

/** 设备码单次轮询结果。 */
class DevicePollResult internal constructor(
    /** ok / pending / slow_down / denied / expired */
    val status: String,
    /** ok 时返回的一次性授权码（用于 restUserInfo） */
    val code: String?,
    val type: String?,
    /** 服务端对 (type, code) 的签名，可用于校验响应完整性 */
    val sign: String?,
    /** 服务端要求/建议的轮询间隔（秒） */
    val interval: Int?,
) {
    /** 纯逻辑轮询状态机：壳层按决策决定重试间隔或终止。 */
    fun nextAction(): DevicePollDecision = when (status) {
        "ok" -> DevicePollDecision.Done
        "pending" -> DevicePollDecision.Retry(interval ?: DEFAULT_POLL_INTERVAL, slowDown = false)
        "slow_down" -> DevicePollDecision.Retry(interval ?: DEFAULT_POLL_INTERVAL, slowDown = true)
        "denied" -> DevicePollDecision.Terminal("用户拒绝了授权")
        "expired" -> DevicePollDecision.Terminal("设备码已过期，请重新发起")
        else -> DevicePollDecision.Terminal("未知状态: $status")
    }

    companion object {
        const val DEFAULT_POLL_INTERVAL = 5
    }
}

/** [DevicePollResult.nextAction] 的决策。 */
sealed class DevicePollDecision {
    /** 登录完成；用 [DevicePollResult.code] 调用 [OauthGoClient.restUserInfo] 获取用户信息。 */
    object Done : DevicePollDecision()

    /** 继续轮询；slowDown=true 表示上一轮询过快，务必遵守返回的 interval。 */
    data class Retry(val interval: Int, val slowDown: Boolean) : DevicePollDecision()

    /** 终态失败，停止轮询。 */
    data class Terminal(val reason: String) : DevicePollDecision()
}

/** 标准设备码 grant（RFC 8628 §3.4/§3.5）单次请求结果。 */
sealed class DeviceTokenResult {
    /** 用户尚未完成授权：等待 interval 后重试。 */
    object Pending : DeviceTokenResult()

    /** 轮询过快：增大间隔后重试。 */
    object SlowDown : DeviceTokenResult()

    data class Success(val token: TokenResponse) : DeviceTokenResult()

    data class Failure(val error: OauthGoException) : DeviceTokenResult()
}

/** REST /api/v1/oauth/userinfo 返回的聚合登录用户信息。 */
class OauthUserInfo internal constructor(
    val type: String,
    val openid: String,
    val unionid: String,
    val nickname: String,
    val avatar: String,
    val email: String,
    val gender: String,
    val location: String,
    val accessToken: String,
    val ip: String,
) {
    internal companion object {
        fun fromJson(data: Map<String, Any?>): OauthUserInfo = OauthUserInfo(
            type = data.str("type") ?: "",
            openid = data.str("openid") ?: "",
            unionid = data.str("unionid") ?: "",
            nickname = data.str("nickname") ?: "",
            avatar = data.str("avatar") ?: "",
            email = data.str("email") ?: "",
            gender = data.str("gender") ?: "",
            location = data.str("location") ?: "",
            accessToken = data.str("access_token") ?: "",
            ip = data.str("ip") ?: "",
        )
    }
}

/** OAuth2 / OIDC 令牌响应（/token）。 */
class TokenResponse internal constructor(
    val accessToken: String,
    val tokenType: String,
    val expiresIn: Long,
    val refreshToken: String?,
    val idToken: String?,
    val scope: String?,
) {
    internal companion object {
        fun fromJson(root: Map<String, Any?>): TokenResponse = TokenResponse(
            accessToken = root.str("access_token") ?: throw OauthGoException("令牌响应缺少 access_token", -1),
            tokenType = root.str("token_type") ?: "Bearer",
            expiresIn = root.longVal("expires_in") ?: 0L,
            refreshToken = root.str("refresh_token"),
            idToken = root.str("id_token"),
            scope = root.str("scope"),
        )
    }
}

/** OIDC userinfo（/userinfo）声明。 */
class OidcUserinfo internal constructor(
    val sub: String,
    val name: String,
    val preferredUsername: String,
    val nickname: String,
    val picture: String,
    val email: String,
    val emailVerified: Boolean?,
) {
    internal companion object {
        fun fromJson(root: Map<String, Any?>): OidcUserinfo = OidcUserinfo(
            sub = root.str("sub") ?: "",
            name = root.str("name") ?: "",
            preferredUsername = root.str("preferred_username") ?: "",
            nickname = root.str("nickname") ?: "",
            picture = root.str("picture") ?: "",
            email = root.str("email") ?: "",
            emailVerified = root.boolVal("email_verified"),
        )
    }
}

internal fun Map<String, Any?>.str(key: String): String? = this[key] as? String

internal fun Map<String, Any?>.intVal(key: String): Int? =
    (this[key] as? Long)?.toInt() ?: (this[key] as? Double)?.toInt()

internal fun Map<String, Any?>.longVal(key: String): Long? =
    (this[key] as? Long) ?: (this[key] as? Double)?.toLong()

internal fun Map<String, Any?>.boolVal(key: String): Boolean? = this[key] as? Boolean

/** 解包 REST 协议统一响应 {"code":0,"message":"success","data":{...}}。 */
internal fun unwrapRestResponse(body: String): Map<String, Any?> {
    val root = Json.parseObject(body)
    val code = (root["code"] as? Long)?.toInt() ?: -1
    if (code != 0) {
        throw OauthGoException(root.str("message") ?: "请求失败", code)
    }
    @Suppress("UNCHECKED_CAST")
    return root["data"] as? Map<String, Any?>
        ?: throw OauthGoException("响应缺少 data 字段", -1)
}
