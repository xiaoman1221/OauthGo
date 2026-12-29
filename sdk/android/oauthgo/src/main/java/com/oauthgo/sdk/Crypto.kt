package com.oauthgo.sdk

import java.security.MessageDigest
import java.security.SecureRandom

/** 加密工具：MD5（仅用于 OauthGo REST 协议签名——协议规范固定 MD5）、PKCE、随机 state */
internal object Crypto {

    fun md5Hex(s: String): String =
        MessageDigest.getInstance("MD5").digest(s.toByteArray(Charsets.UTF_8)).joinToString("") { "%02x".format(it) }

    /** REST 签名：参数按 key 升序拼接 k=v&...，末尾拼 &key=AppKey，取 MD5 小写 */
    fun restSign(params: Map<String, String>, appKey: String): String {
        val sorted = params.filterKeys { it != "sign" }.toSortedMap()
            .entries.joinToString("&") { "${it.key}=${it.value}" }
        return md5Hex("$sorted&key=$appKey")
    }

    fun pkceVerifier(): String {
        val bytes = ByteArray(48)
        SecureRandom().nextBytes(bytes)
        return bytes.toBase64URL()
    }

    fun pkceChallengeS256(verifier: String): String =
        MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray(Charsets.UTF_8)).toBase64URL()

    fun randomState(): String {
        val bytes = ByteArray(16)
        SecureRandom().nextBytes(bytes)
        return bytes.joinToString("") { "%02x".format(it) }
    }

    private fun ByteArray.toBase64URL(): String =
        android.util.Base64.encodeToString(
            this,
            android.util.Base64.URL_SAFE or android.util.Base64.NO_PADDING or android.util.Base64.NO_WRAP
        )
}
