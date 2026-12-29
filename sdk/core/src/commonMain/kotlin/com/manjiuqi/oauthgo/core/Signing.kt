package com.manjiuqi.oauthgo.core

/**
 * REST 协议签名（与服务端 services.ComputeSign 逐字节一致）：
 * 除 sign 外的所有参数按 key 升序排列为 k1=v1&k2=v2，拼接 "&key=AppKey" 后取 MD5（小写十六进制）。
 */
object Signing {

    fun compute(params: Map<String, String>, appKey: String): String {
        val raw = params.entries
            .filter { it.key != "sign" }
            .sortedBy { it.key }
            .joinToString("&") { "${it.key}=${it.value}" } + "&key=$appKey"
        return Crypto.md5Hex(raw)
    }
}
