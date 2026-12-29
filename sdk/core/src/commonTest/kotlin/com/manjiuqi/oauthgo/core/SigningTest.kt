package com.manjiuqi.oauthgo.core

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** 签名回归：黄金向量由服务端 Go services.ComputeSign 实时生成。 */
class SigningTest {

    @Test
    fun computeMatchesServerImplementation() {
        assertEquals(
            "929092b16dcd189aa573b9ce69f9a543",
            Signing.compute(linkedMapOf("appid" to "testapp", "code" to "ABC123XYZ", "type" to "gitee"), "secretkey123"),
        )
        assertEquals(
            "2281206fe3f2e148f23ad4b866bf7783",
            Signing.compute(
                linkedMapOf("appid" to "app1", "type" to "device", "code" to "A1B2C3D4E5F6G7H8I9J0K1L2"),
                "k3y",
            ),
        )
    }

    @Test
    fun excludesSignAndSortsKeys() {
        // 与 Crypto.md5Hex 的裸拼接对照：排除 sign、key 升序
        val params = linkedMapOf(
            "type" to "gitee",
            "sign" to "IGNORED",
            "code" to "C1",
            "appid" to "a1",
        )
        assertEquals(
            Crypto.md5Hex("appid=a1&code=C1&type=gitee&key=k"),
            Signing.compute(params, "k"),
        )
    }

    @Test
    fun utf8ValuesEncodedAsServer() {
        // 值含中文时按 UTF-8 字节参与 MD5（与服务端 Go string 语义一致）
        assertEquals(
            Crypto.md5Hex("appid=a&nickname=中&key=k"),
            Signing.compute(linkedMapOf("appid" to "a", "nickname" to "中"), "k"),
        )
    }
}

/** PKCE（RFC 7636）与回调解析。 */
class PkceAndCallbackTest {

    @Test
    fun challengeS256Rfc7636AppendixB() {
        val verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
        assertEquals("E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", Pkce.challengeS256(verifier))
    }

    @Test
    fun verifierValidation() {
        assertTrue(Pkce.isValidVerifier("a".repeat(43)))
        assertTrue(Pkce.isValidVerifier("a".repeat(128)))
        assertTrue(Pkce.isValidVerifier("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"))
        assertFalse(Pkce.isValidVerifier("a".repeat(42)))
        assertFalse(Pkce.isValidVerifier("a".repeat(129)))
        assertFalse(Pkce.isValidVerifier("a".repeat(43) + "+"))
        assertFalse(Pkce.isValidVerifier("a".repeat(43) + "/"))
    }

    @Test
    fun parseCallbackSuccess() {
        val result = Callbacks.parse("myapp://oauth/callback?code=ABC123&state=xyz", "xyz")
        assertEquals("ABC123", result.code)
        assertEquals("xyz", result.state)
        assertEquals(true, result.isSuccessful)
    }

    @Test
    fun parseCallbackDecodesValues() {
        val result = Callbacks.parse("myapp://cb?code=1%2F2&state=a+b%20c")
        assertEquals("1/2", result.code)
        assertEquals("a b c", result.state)
    }

    @Test
    fun parseCallbackStateMismatch() {
        assertFailsWith<OauthGoException> {
            Callbacks.parse("myapp://cb?code=C&state=expected", "actual")
        }
    }

    @Test
    fun parseCallbackError() {
        val ex = assertFailsWith<OauthGoException> {
            Callbacks.parse("myapp://cb?error=access_denied&error_description=%E7%94%A8%E6%88%B7%E6%8B%92%E7%BB%9D")
        }
        assertEquals("用户拒绝", ex.message)
    }

    @Test
    fun parseCallbackMissingCode() {
        assertFailsWith<OauthGoException> {
            Callbacks.parse("myapp://cb?state=s", "s")
        }
    }
}
