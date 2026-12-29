package com.manjiuqi.oauthgo.core

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertTrue

/** 记录请求并按路由回放的假传输层。 */
private class FakeTransport(
    private val handler: (HttpRequest) -> HttpResponse,
) : HttpTransport {
    val requests = mutableListOf<HttpRequest>()

    override fun execute(request: HttpRequest): HttpResponse {
        requests.add(request)
        return handler(request)
    }
}

private fun ok(data: String) = HttpResponse(200, """{"code":0,"message":"success","data":$data}""")

private fun fail(message: String, code: Int = 1) = HttpResponse(200, """{"code":$code,"message":"$message"}""")

class ClientTest {

    private val base = "https://sso.example.com"

    @Test
    fun restLoginPostsSignedQueryAndReturnsUrl() {
        val t = FakeTransport { ok("""{"url":"https://x/auth?client=1","type":"gitee"}""") }
        val client = OauthGoClient(base, "app1", "key1", t)
        val result = client.restLogin("gitee", "myapp://cb")

        assertEquals("https://x/auth?client=1", result.url)
        assertEquals("gitee", result.type)
        val req = t.requests.single()
        assertEquals("POST", req.method)
        assertTrue(req.url.startsWith("$base/api/v1/oauth/login?"))
        val query = req.url.substringAfter('?')
        val params = query.split('&').associate {
            val (k, v) = it.split('=', limit = 2)
            Urls.decodeQueryComponent(k) to Urls.decodeQueryComponent(v)
        }
        assertEquals("app1", params["appid"])
        assertEquals("key1", params["appkey"])
        assertEquals("gitee", params["type"])
        assertEquals("myapp://cb", params["redirect_uri"])
    }

    @Test
    fun restUserInfoSignsRequest() {
        val t = FakeTransport {
            ok(
                """{"type":"gitee","openid":"o1","unionid":"u1","nickname":"张三","avatar":"http://a/1.png",
                    "email":"a@b.c","gender":"m","location":"","access_token":"","ip":"1.2.3.4"}""",
            )
        }
        val client = OauthGoClient(base, "app1", "key1", t)
        val info = client.restUserInfo("CODE1", "gitee")

        assertEquals("张三", info.nickname)
        assertEquals("o1", info.openid)
        assertEquals("a@b.c", info.email)
        val params = t.requests.single().url.substringAfter('?').split('&').associate {
            val (k, v) = it.split('=', limit = 2)
            Urls.decodeQueryComponent(k) to Urls.decodeQueryComponent(v)
        }
        // 签名与服务端 ComputeSign 同源同键序
        assertEquals(
            Signing.compute(
                linkedMapOf("appid" to "app1", "code" to "CODE1", "type" to "gitee"),
                "key1",
            ),
            params["sign"],
        )
    }

    @Test
    fun restErrorThrowsWithServerCode() {
        val client = OauthGoClient(base, "app1", "key1") { fail("签名校验失败") }
        val ex = assertFailsWith<OauthGoException> { client.restUserInfo("C", "gitee") }
        assertEquals("签名校验失败", ex.message)
        assertEquals(1, ex.code)
    }

    @Test
    fun requiresAppKeyForRestAndDevice() {
        val client = OauthGoClient(base, "app1", null) { ok("{}") }
        val ex = assertFailsWith<OauthGoException> { client.restLogin("gitee") }
        assertTrue(ex.message!!.contains("AppKey"))
        assertFailsWith<OauthGoException> { client.deviceAuthorize() }
        assertFailsWith<OauthGoException> { client.devicePoll("dc") }
    }

    @Test
    fun devicePollMapsStatusesToDecisions() {
        // 注意：负载用普通字符串转义，避免原始字符串结尾引号与 """ 相邻被吞
        val responses = listOf<Pair<String, (DevicePollResult) -> Unit>>(
            "\"status\":\"pending\",\"interval\":5" to { r ->
                assertEquals(DevicePollDecision.Retry(5, slowDown = false), r.nextAction())
            },
            "\"status\":\"slow_down\",\"interval\":5" to { r ->
                val d = r.nextAction()
                assertTrue(d is DevicePollDecision.Retry && d.slowDown)
            },
            "\"status\":\"ok\",\"code\":\"L1\",\"type\":\"device\",\"sign\":\"s1\"" to { r ->
                assertEquals(DevicePollDecision.Done, r.nextAction())
                assertEquals("L1", r.code)
            },
            "\"status\":\"denied\"" to { r ->
                assertTrue(r.nextAction() is DevicePollDecision.Terminal)
            },
            "\"status\":\"expired\"" to { r ->
                assertTrue(r.nextAction() is DevicePollDecision.Terminal)
            },
        )
        for ((payload, check) in responses) {
            val t = FakeTransport { ok("{$payload}") }
            val client = OauthGoClient(base, "app1", "key1", t)
            val result = client.devicePoll("DC1")
            check(result)
            val params = t.requests.single().url.substringAfter('?').split('&').associate {
                val (k, v) = it.split('=', limit = 2)
                Urls.decodeQueryComponent(k) to Urls.decodeQueryComponent(v)
            }
            assertEquals("DC1", params["device_code"])
        }
    }

    @Test
    fun oauth2AuthorizeUrlShape() {
        val client = OauthGoClient(base, "app1", null) { ok("{}") }
        val url = client.oauth2AuthorizeUrl(
            redirectUri = "myapp://oauth/callback",
            codeChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
            state = "st1",
        )
        assertEquals(
            "$base/authorize?response_type=code&client_id=app1&redirect_uri=myapp%3A%2F%2Foauth%2Fcallback" +
                "&scope=openid%20profile&state=st1&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" +
                "&code_challenge_method=S256",
            url,
        )
    }

    @Test
    fun oauth2ExchangeCodeSendsFormBody() {
        val t = FakeTransport {
            HttpResponse(
                200,
                """{"access_token":"at1","token_type":"Bearer","expires_in":7200,
                     "refresh_token":"rt1","id_token":"id1","scope":"openid profile"}""",
            )
        }
        val client = OauthGoClient(base, "app1", null, t)
        val token = client.oauth2ExchangeCode("C1", "myapp://cb", "verifier1")

        assertEquals("at1", token.accessToken)
        assertEquals("rt1", token.refreshToken)
        assertEquals("id1", token.idToken)
        assertEquals(7200L, token.expiresIn)
        val req = t.requests.single()
        assertEquals("POST", req.method)
        assertEquals("application/x-www-form-urlencoded", req.headers["Content-Type"])
        val body = req.body!!.split('&').associate {
            val (k, v) = it.split('=', limit = 2)
            Urls.decodeQueryComponent(k) to Urls.decodeQueryComponent(v)
        }
        assertEquals("authorization_code", body["grant_type"])
        assertEquals("app1", body["client_id"])
        assertEquals("C1", body["code"])
        assertEquals("myapp://cb", body["redirect_uri"])
        assertEquals("verifier1", body["code_verifier"])
    }

    @Test
    fun oauth2TokenErrorThrowsDescription() {
        val client = OauthGoClient(base, "app1", null) {
            HttpResponse(400, """{"error":"invalid_grant","error_description":"授权码已使用"}""")
        }
        val ex = assertFailsWith<OauthGoException> { client.oauth2ExchangeCode("C", "r", "v") }
        assertEquals("授权码已使用", ex.message)
        assertEquals(400, ex.code)
    }

    @Test
    fun deviceTokenStandardMiddleStates() {
        val pending = OauthGoClient(base, "app1", "key1") {
            HttpResponse(400, """{"error":"authorization_pending","error_description":"用户尚未完成授权"}""")
        }.deviceTokenStandard("DC1")
        assertTrue(pending is DeviceTokenResult.Pending)

        val slow = OauthGoClient(base, "app1", "key1") {
            HttpResponse(400, """{"error":"slow_down","error_description":"轮询过快"}""")
        }.deviceTokenStandard("DC1")
        assertTrue(slow is DeviceTokenResult.SlowDown)

        val denied = OauthGoClient(base, "app1", "key1") {
            HttpResponse(400, """{"error":"access_denied","error_description":"用户拒绝了授权"}""")
        }.deviceTokenStandard("DC1")
        assertTrue(denied is DeviceTokenResult.Failure && denied.error.message == "用户拒绝了授权")

        val success = OauthGoClient(base, "app1", "key1") {
            HttpResponse(200, """{"access_token":"at","token_type":"Bearer","expires_in":3600,"id_token":"it"}""")
        }.deviceTokenStandard("DC1")
        assertTrue(success is DeviceTokenResult.Success && success.token.idToken == "it")
    }

    @Test
    fun deviceAuthorizeStandardUsesClientSecret() {
        val t = FakeTransport {
            HttpResponse(
                200,
                """{"device_code":"dc1","user_code":"ABCD-EFGH","verification_uri":"$base/device",
                     "verification_uri_complete":"$base/device?user_code=ABCD-EFGH",
                     "expires_in":600,"interval":5}""",
            )
        }
        val client = OauthGoClient(base, "app1", "key1", t)
        val result = client.deviceAuthorizeStandard()

        assertEquals("dc1", result.deviceCode)
        assertEquals("ABCD-EFGH", result.userCode)
        assertEquals("$base/device?user_code=ABCD-EFGH", result.verificationUrl)
        val req = t.requests.single()
        val body = req.body!!.split('&').associate {
            val (k, v) = it.split('=', limit = 2)
            Urls.decodeQueryComponent(k) to Urls.decodeQueryComponent(v)
        }
        assertEquals("app1", body["client_id"])
        assertEquals("key1", body["client_secret"])
    }

    @Test
    fun oauth2UserinfoSendsBearer() {
        val t = FakeTransport {
            HttpResponse(
                200,
                """{"sub":"1","name":"管理员","preferred_username":"admin","nickname":"管理员",
                     "picture":"http://a/1.png","email":"a@b.c","email_verified":true}""",
            )
        }
        val client = OauthGoClient(base, "app1", null, t)
        val ui = client.oauth2Userinfo("ACCESS")

        assertEquals("admin", ui.preferredUsername)
        assertEquals(true, ui.emailVerified)
        assertEquals("Bearer ACCESS", t.requests.single().headers["Authorization"])
    }

    @Test
    fun parseCallbackIntegrated() {
        val client = OauthGoClient(base, "app1", null) { ok("{}") }
        assertEquals("CODE9", client.parseCallback("myapp://cb?code=CODE9&state=s1", "s1").code)
    }

    @Test
    fun rejectsInvalidBaseUrl() {
        assertFailsWith<IllegalArgumentException> {
            OauthGoClient("sso.example.com", "app1", null) { ok("{}") }
        }
    }
}
