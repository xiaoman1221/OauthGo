package com.manjiuqi.oauthgo.core

/** PKCE（RFC 7636）工具：verifier 由壳层用安全随机数生成，核心负责派生与校验。 */
object Pkce {

    /** 推荐 verifier 长度（43~128 位 URL 安全字符）。 */
    const val VERIFIER_LENGTH = 64

    /** S256 method：challenge = BASE64URL-ENCODE(SHA256(ASCII(verifier)))，去填充。 */
    fun challengeS256(verifier: String): String =
        Base64Url.encode(Crypto.sha256(verifier.encodeToByteArray())).trimEnd('=')

    /** RFC 7636 §4.1 verifier 字符集与长度约束。 */
    fun isValidVerifier(verifier: String): Boolean =
        verifier.length in 43..128 && verifier.all { it in 'A'..'Z' || it in 'a'..'z' || it in '0'..'9' || it == '-' || it == '.' || it == '_' || it == '~' }
}

/** RFC 4648 Base64（URL 安全字母表 -_）。 */
object Base64Url {

    private const val ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

    fun encode(data: ByteArray): String {
        val sb = StringBuilder(((data.size + 2) / 3) * 4)
        var i = 0
        while (i + 3 <= data.size) {
            val n = ((data[i].toInt() and 0xFF) shl 16) or
                ((data[i + 1].toInt() and 0xFF) shl 8) or
                (data[i + 2].toInt() and 0xFF)
            sb.append(ALPHABET[(n ushr 18) and 63])
                .append(ALPHABET[(n ushr 12) and 63])
                .append(ALPHABET[(n ushr 6) and 63])
                .append(ALPHABET[n and 63])
            i += 3
        }
        val rest = data.size - i
        if (rest == 1) {
            val n = (data[i].toInt() and 0xFF) shl 16
            sb.append(ALPHABET[(n ushr 18) and 63]).append(ALPHABET[(n ushr 12) and 63]).append("==")
        } else if (rest == 2) {
            val n = ((data[i].toInt() and 0xFF) shl 16) or ((data[i + 1].toInt() and 0xFF) shl 8)
            sb.append(ALPHABET[(n ushr 18) and 63])
                .append(ALPHABET[(n ushr 12) and 63])
                .append(ALPHABET[(n ushr 6) and 63])
                .append('=')
        }
        return sb.toString()
    }
}
