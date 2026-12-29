package com.manjiuqi.oauthgo.core

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** MD5/SHA-256 回归：RFC 官方向量 + 服务端 Go 实现黄金向量（utils.MD5 / ComputeSign）。 */
class CryptoTest {

    @Test
    fun md5Rfc1321Vectors() {
        assertEquals("d41d8cd98f00b204e9800998ecf8427e", Crypto.md5Hex(""))
        assertEquals("0cc175b9c0f1b6a831c399e269772661", Crypto.md5Hex("a"))
        assertEquals("900150983cd24fb0d6963f7d28e17f72", Crypto.md5Hex("abc"))
        assertEquals("f96b697d7cb7938d525a2f31aaf161d0", Crypto.md5Hex("message digest"))
        assertEquals("c3fcd3d76192e4007dfb496cca67e13b", Crypto.md5Hex("abcdefghijklmnopqrstuvwxyz"))
        assertEquals(
            "d174ab98d277d9f5a5611c2c9f419d9f",
            Crypto.md5Hex("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"),
        )
        assertEquals(
            "57edf4a22be3c955ac49da2e2107b67a",
            Crypto.md5Hex("12345678901234567890123456789012345678901234567890123456789012345678901234567890"),
        )
    }

    @Test
    fun md5ServerGoldenVectors() {
        // 由服务端 Go utils.MD5 实时生成，确保跨端与服务端逐字节一致
        assertEquals("07d85498dd34e865a2b9deb1054777a1", Crypto.md5Hex("中文签名测试"))
    }

    @Test
    fun sha256Fips180Vectors() {
        assertEquals(
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
            Crypto.sha256Hex(""),
        )
        assertEquals(
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
            Crypto.sha256Hex("abc"),
        )
        assertEquals(
            "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1",
            Crypto.sha256Hex("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq"),
        )
    }

    @Test
    fun md5HandlesMultiBlockBoundaries() {
        // 55/56/57/63/64 字节：跨越填充边界
        for (len in intArrayOf(55, 56, 57, 63, 64, 65)) {
            val input = "x".repeat(len)
            assertEquals(GoMd5Reference.forX(len), Crypto.md5Hex(input), "len=$len")
        }
    }

    @Test
    fun base64UrlEncoding() {
        // 期望值由 Go base64.RawURLEncoding 生成（服务端 challenge 对比同源），Kotlin 侧为带填充形式
        assertEquals("SGVsbG8=", Base64Url.encode("Hello".encodeToByteArray()))
        assertEquals("SGVsbG8h", Base64Url.encode("Hello!".encodeToByteArray()))
        assertEquals("SGVsbG8hIQ==", Base64Url.encode("Hello!!".encodeToByteArray()))
        // URL 安全字母表：'-' 与 '_' 均被触发（Go: ff9f3e -> _58-）
        assertEquals("_58-", Base64Url.encode(byteArrayOf(0xFF.toByte(), 0x9F.toByte(), 0x3E.toByte())))
        assertEquals("----", Base64Url.encode(byteArrayOf(0xFB.toByte(), 0xEF.toByte(), 0xBE.toByte())))
        assertEquals("gA==", Base64Url.encode(byteArrayOf(0x80.toByte())))
    }
}

/** 与服务端 Go 交叉验证用的参考值（由 utils.MD5 程序生成，见 sdk/core/README.md）。 */
internal object GoMd5Reference {
    private val map = mapOf(
        55 to "04364420e25c512fd958a70738aa8f72",
        56 to "668a72d5ba17f08e62dabcafad6db14b",
        57 to "693037871c4a9d3d8685018905cb530a",
        63 to "7dc2ca208106a2f703567bdff99d8981",
        64 to "c1bb4f81d892b2d57947682aeb252456",
        65 to "1bc932052302d074bdec39795fe00cf6",
    )

    fun forX(len: Int): String = map.getValue(len)
}
