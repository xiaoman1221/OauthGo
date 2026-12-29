package com.manjiuqi.oauthgo.core

/**
 * SDK 统一错误。
 * @param code 服务端业务码（REST 协议响应 code 字段）或 HTTP 状态码；本地校验失败为 -1。
 */
class OauthGoException(message: String, val code: Int = -1) : Exception(message)

/** 平台无关的 HTTP 请求。body 均为字符串（本协议全部为 form / JSON）。 */
class HttpRequest(
    val method: String,
    val url: String,
    val headers: Map<String, String> = emptyMap(),
    val body: String? = null,
)

class HttpResponse(val statusCode: Int, val body: String)

/**
 * HTTP 传输接口：由各平台壳层实现（Android HttpURLConnection / iOS URLSession /
 * HarmonyOS @ohos.http）。共享核心只描述「要发什么」，不关心「怎么发」。
 */
fun interface HttpTransport {
    fun execute(request: HttpRequest): HttpResponse
}

/** 查询串编码/解码（与服务端 Go url.QueryUnescape 语义一致：'+' 解码为空格）。 */
object Urls {

    private const val HEX_UPPER = "0123456789ABCDEF"

    private fun isUnreserved(c: Char): Boolean =
        c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c == '-' || c == '.' || c == '_' || c == '~'

    fun encodeQueryComponent(value: String): String {
        val sb = StringBuilder(value.length)
        for (b in value.encodeToByteArray()) {
            val v = b.toInt() and 0xFF
            val c = v.toChar()
            if (isUnreserved(c)) {
                sb.append(c)
            } else {
                sb.append('%').append(HEX_UPPER[v ushr 4]).append(HEX_UPPER[v and 0x0F])
            }
        }
        return sb.toString()
    }

    fun decodeQueryComponent(value: String): String {
        val bytes = ArrayList<Byte>(value.length)
        var i = 0
        while (i < value.length) {
            val c = value[i]
            when {
                c == '+' -> { bytes.add(' '.code.toByte()); i++ }
                c == '%' -> {
                    if (i + 2 >= value.length) throw IllegalArgumentException("非法百分号编码: $value")
                    val code = value.substring(i + 1, i + 3).toIntOrNull(16)
                        ?: throw IllegalArgumentException("非法百分号编码: $value")
                    bytes.add(code.toByte())
                    i += 3
                }
                else -> {
                    for (b in c.toString().encodeToByteArray()) bytes.add(b)
                    i++
                }
            }
        }
        return bytes.toByteArray().decodeToString()
    }

    fun buildQuery(params: Map<String, String>): String =
        params.entries.joinToString("&") { "${encodeQueryComponent(it.key)}=${encodeQueryComponent(it.value)}" }
}
