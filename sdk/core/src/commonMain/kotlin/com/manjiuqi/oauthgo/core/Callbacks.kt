package com.manjiuqi.oauthgo.core

/** 登录回调 URI（scheme://...?code=..&state=.. 或 error 响应）解析结果。 */
class CallbackResult internal constructor(
    val code: String?,
    val state: String?,
    val error: String?,
    val errorDescription: String?,
) {
    val isSuccessful: Boolean
        get() = !code.isNullOrEmpty() && error == null
}

/** 回调 URI 解析。 */
object Callbacks {

    /**
     * 解析 scheme / http 回调；expectedState 非空时校验一致性（防 CSRF）。
     *
     * @throws OauthGoException 回调携带 error、state 不匹配或缺少 code。
     */
    fun parse(uri: String, expectedState: String? = null): CallbackResult {
        val q = uri.indexOf('?')
        if (q < 0) throw OauthGoException("回调缺少查询参数: $uri")

        val params = HashMap<String, String>()
        for (pair in uri.substring(q + 1).split('&')) {
            if (pair.isEmpty()) continue
            val eq = pair.indexOf('=')
            val key = Urls.decodeQueryComponent(if (eq >= 0) pair.substring(0, eq) else pair)
            val value = Urls.decodeQueryComponent(if (eq >= 0) pair.substring(eq + 1) else "")
            params[key] = value
        }

        val result = CallbackResult(
            code = params["code"],
            state = params["state"],
            error = params["error"],
            errorDescription = params["error_description"],
        )
        if (!result.error.isNullOrEmpty()) {
            throw OauthGoException(
                result.errorDescription?.takeIf { it.isNotEmpty() } ?: "登录失败: ${result.error}",
                -1,
            )
        }
        if (expectedState != null && result.state != expectedState) {
            throw OauthGoException("state 不匹配，可能存在 CSRF 风险", -1)
        }
        if (result.code.isNullOrEmpty()) {
            throw OauthGoException("回调缺少 code 参数", -1)
        }
        return result
    }
}
