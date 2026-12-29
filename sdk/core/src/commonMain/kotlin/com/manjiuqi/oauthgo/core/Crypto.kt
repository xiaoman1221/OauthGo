@file:OptIn(ExperimentalUnsignedTypes::class)

package com.manjiuqi.oauthgo.core

/**
 * 纯 Kotlin 实现的 MD5（RFC 1321）与 SHA-256（FIPS 180-4）。
 *
 * 零平台依赖，三端行为完全一致；正确性由 RFC 官方向量与服务端 Go 实现黄金向量
 * 双重回归保证（见 commonTest/CryptoTest）。仅用于协议层签名与 PKCE 派生，
 * 不得用于口令存储。
 */
object Crypto {

    fun md5Hex(text: String): String = toHex(md5(text.encodeToByteArray()))

    fun sha256Hex(text: String): String = toHex(sha256(text.encodeToByteArray()))

    fun md5(message: ByteArray): ByteArray {
        val bitLen = message.size.toLong() * 8
        var paddedLen = message.size + 1
        while (paddedLen % 64 != 56) paddedLen++
        val padded = ByteArray(paddedLen + 8)
        message.copyInto(padded)
        padded[message.size] = 0x80.toByte()
        // 64 位小端比特长度
        for (i in 0 until 8) {
            padded[paddedLen + i] = ((bitLen ushr (8 * i)) and 0xFFL).toByte()
        }

        val m = UIntArray(16)
        var a0 = 0x67452301u
        var b0 = 0xefcdab89u
        var c0 = 0x98badcfeu
        var d0 = 0x10325476u

        var chunk = 0
        while (chunk < padded.size) {
            for (j in 0 until 16) {
                val o = chunk + j * 4
                m[j] = (padded[o].toUInt() and 0xFFu) or
                    ((padded[o + 1].toUInt() and 0xFFu) shl 8) or
                    ((padded[o + 2].toUInt() and 0xFFu) shl 16) or
                    ((padded[o + 3].toUInt() and 0xFFu) shl 24)
            }
            var a = a0
            var b = b0
            var c = c0
            var d = d0
            for (i in 0 until 64) {
                val f: UInt
                val g: Int
                when {
                    i < 16 -> { f = (b and c) or (b.inv() and d); g = i }
                    i < 32 -> { f = (d and b) or (d.inv() and c); g = (5 * i + 1) % 16 }
                    i < 48 -> { f = b xor c xor d; g = (3 * i + 5) % 16 }
                    else -> { f = c xor (b or d.inv()); g = (7 * i) % 16 }
                }
                val tmp = d
                d = c
                c = b
                b = b + rotl(a + f + m[g] + MD5_K[i].toUInt(), MD5_S[i])
                a = tmp
            }
            a0 += a
            b0 += b
            c0 += c
            d0 += d
            chunk += 64
        }

        val out = ByteArray(16)
        putLe(a0, out, 0)
        putLe(b0, out, 4)
        putLe(c0, out, 8)
        putLe(d0, out, 12)
        return out
    }

    fun sha256(message: ByteArray): ByteArray {
        val bitLen = message.size.toLong() * 8
        var paddedLen = message.size + 1
        while (paddedLen % 64 != 56) paddedLen++
        val padded = ByteArray(paddedLen + 8)
        message.copyInto(padded)
        padded[message.size] = 0x80.toByte()
        // 64 位大端比特长度
        for (i in 0 until 8) {
            padded[paddedLen + i] = ((bitLen ushr (8 * (7 - i))) and 0xFFL).toByte()
        }

        var h0 = 0x6a09e667u
        var h1 = 0xbb67ae85u
        var h2 = 0x3c6ef372u
        var h3 = 0xa54ff53au
        var h4 = 0x510e527fu
        var h5 = 0x9b05688cu
        var h6 = 0x1f83d9abu
        var h7 = 0x5be0cd19u

        val w = UIntArray(64)
        var chunk = 0
        while (chunk < padded.size) {
            for (t in 0 until 16) {
                val o = chunk + t * 4
                w[t] = ((padded[o].toUInt() and 0xFFu) shl 24) or
                    ((padded[o + 1].toUInt() and 0xFFu) shl 16) or
                    ((padded[o + 2].toUInt() and 0xFFu) shl 8) or
                    (padded[o + 3].toUInt() and 0xFFu)
            }
            for (t in 16 until 64) {
                val s0 = rotr(w[t - 15], 7) xor rotr(w[t - 15], 18) xor (w[t - 15] shr 3)
                val s1 = rotr(w[t - 2], 17) xor rotr(w[t - 2], 19) xor (w[t - 2] shr 10)
                w[t] = w[t - 16] + s0 + w[t - 7] + s1
            }
            var a = h0
            var b = h1
            var c = h2
            var d = h3
            var e = h4
            var f = h5
            var g = h6
            var h = h7
            for (t in 0 until 64) {
                val s1 = rotr(e, 6) xor rotr(e, 11) xor rotr(e, 25)
                val ch = (e and f) xor (e.inv() and g)
                val temp1 = h + s1 + ch + SHA256_K[t].toUInt() + w[t]
                val s0 = rotr(a, 2) xor rotr(a, 13) xor rotr(a, 22)
                val maj = (a and b) xor (a and c) xor (b and c)
                val temp2 = s0 + maj
                h = g
                g = f
                f = e
                e = d + temp1
                d = c
                c = b
                b = a
                a = temp1 + temp2
            }
            h0 += a
            h1 += b
            h2 += c
            h3 += d
            h4 += e
            h5 += f
            h6 += g
            h7 += h
            chunk += 64
        }

        val out = ByteArray(32)
        putBe(h0, out, 0)
        putBe(h1, out, 4)
        putBe(h2, out, 8)
        putBe(h3, out, 12)
        putBe(h4, out, 16)
        putBe(h5, out, 20)
        putBe(h6, out, 24)
        putBe(h7, out, 28)
        return out
    }

    private fun rotl(x: UInt, n: Int): UInt = (x shl n) or (x shr (32 - n))

    private fun rotr(x: UInt, n: Int): UInt = (x shr n) or (x shl (32 - n))

    private fun putLe(v: UInt, out: ByteArray, offset: Int) {
        out[offset] = (v and 0xFFu).toByte()
        out[offset + 1] = ((v shr 8) and 0xFFu).toByte()
        out[offset + 2] = ((v shr 16) and 0xFFu).toByte()
        out[offset + 3] = ((v shr 24) and 0xFFu).toByte()
    }

    private fun putBe(v: UInt, out: ByteArray, offset: Int) {
        out[offset] = ((v shr 24) and 0xFFu).toByte()
        out[offset + 1] = ((v shr 16) and 0xFFu).toByte()
        out[offset + 2] = ((v shr 8) and 0xFFu).toByte()
        out[offset + 3] = (v and 0xFFu).toByte()
    }

    private fun toHex(bytes: ByteArray): String {
        val sb = StringBuilder(bytes.size * 2)
        for (b in bytes) {
            val v = b.toInt() and 0xFF
            sb.append(HEX_LOWER[v ushr 4]).append(HEX_LOWER[v and 0x0F])
        }
        return sb.toString()
    }

    private const val HEX_LOWER = "0123456789abcdef"

    // RFC 1321 §3.4：K[i] = floor(abs(sin(i+1)) * 2^32)
    private val MD5_K = intArrayOf(
        0xd76aa478.toInt(), 0xe8c7b756.toInt(), 0x242070db.toInt(), 0xc1bdceee.toInt(),
        0xf57c0faf.toInt(), 0x4787c62a.toInt(), 0xa8304613.toInt(), 0xfd469501.toInt(),
        0x698098d8.toInt(), 0x8b44f7af.toInt(), 0xffff5bb1.toInt(), 0x895cd7be.toInt(),
        0x6b901122.toInt(), 0xfd987193.toInt(), 0xa679438e.toInt(), 0x49b40821.toInt(),
        0xf61e2562.toInt(), 0xc040b340.toInt(), 0x265e5a51.toInt(), 0xe9b6c7aa.toInt(),
        0xd62f105d.toInt(), 0x02441453.toInt(), 0xd8a1e681.toInt(), 0xe7d3fbc8.toInt(),
        0x21e1cde6.toInt(), 0xc33707d6.toInt(), 0xf4d50d87.toInt(), 0x455a14ed.toInt(),
        0xa9e3e905.toInt(), 0xfcefa3f8.toInt(), 0x676f02d9.toInt(), 0x8d2a4c8a.toInt(),
        0xfffa3942.toInt(), 0x8771f681.toInt(), 0x6d9d6122.toInt(), 0xfde5380c.toInt(),
        0xa4beea44.toInt(), 0x4bdecfa9.toInt(), 0xf6bb4b60.toInt(), 0xbebfbc70.toInt(),
        0x289b7ec6.toInt(), 0xeaa127fa.toInt(), 0xd4ef3085.toInt(), 0x04881d05.toInt(),
        0xd9d4d039.toInt(), 0xe6db99e5.toInt(), 0x1fa27cf8.toInt(), 0xc4ac5665.toInt(),
        0xf4292244.toInt(), 0x432aff97.toInt(), 0xab9423a7.toInt(), 0xfc93a039.toInt(),
        0x655b59c3.toInt(), 0x8f0ccc92.toInt(), 0xffeff47d.toInt(), 0x85845dd1.toInt(),
        0x6fa87e4f.toInt(), 0xfe2ce6e0.toInt(), 0xa3014314.toInt(), 0x4e0811a1.toInt(),
        0xf7537e82.toInt(), 0xbd3af235.toInt(), 0x2ad7d2bb.toInt(), 0xeb86d391.toInt(),
    )

    private val MD5_S = intArrayOf(
        7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22,
        5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20,
        4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23,
        6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21,
    )

    // FIPS 180-4 §4.2.3
    private val SHA256_K = intArrayOf(
        0x428a2f98.toInt(), 0x71374491.toInt(), 0xb5c0fbcf.toInt(), 0xe9b5dba5.toInt(),
        0x3956c25b.toInt(), 0x59f111f1.toInt(), 0x923f82a4.toInt(), 0xab1c5ed5.toInt(),
        0xd807aa98.toInt(), 0x12835b01.toInt(), 0x243185be.toInt(), 0x550c7dc3.toInt(),
        0x72be5d74.toInt(), 0x80deb1fe.toInt(), 0x9bdc06a7.toInt(), 0xc19bf174.toInt(),
        0xe49b69c1.toInt(), 0xefbe4786.toInt(), 0x0fc19dc6.toInt(), 0x240ca1cc.toInt(),
        0x2de92c6f.toInt(), 0x4a7484aa.toInt(), 0x5cb0a9dc.toInt(), 0x76f988da.toInt(),
        0x983e5152.toInt(), 0xa831c66d.toInt(), 0xb00327c8.toInt(), 0xbf597fc7.toInt(),
        0xc6e00bf3.toInt(), 0xd5a79147.toInt(), 0x06ca6351.toInt(), 0x14292967.toInt(),
        0x27b70a85.toInt(), 0x2e1b2138.toInt(), 0x4d2c6dfc.toInt(), 0x53380d13.toInt(),
        0x650a7354.toInt(), 0x766a0abb.toInt(), 0x81c2c92e.toInt(), 0x92722c85.toInt(),
        0xa2bfe8a1.toInt(), 0xa81a664b.toInt(), 0xc24b8b70.toInt(), 0xc76c51a3.toInt(),
        0xd192e819.toInt(), 0xd6990624.toInt(), 0xf40e3585.toInt(), 0x106aa070.toInt(),
        0x19a4c116.toInt(), 0x1e376c08.toInt(), 0x2748774c.toInt(), 0x34b0bcb5.toInt(),
        0x391c0cb3.toInt(), 0x4ed8aa4a.toInt(), 0x5b9cca4f.toInt(), 0x682e6ff3.toInt(),
        0x748f82ee.toInt(), 0x78a5636f.toInt(), 0x84c87814.toInt(), 0x8cc70208.toInt(),
        0x90befffa.toInt(), 0xa4506ceb.toInt(), 0xbef9a3f7.toInt(), 0xc67178f2.toInt(),
    )
}
