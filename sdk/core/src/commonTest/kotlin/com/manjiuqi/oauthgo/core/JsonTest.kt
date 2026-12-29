package com.manjiuqi.oauthgo.core

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertTrue

class JsonTest {

    @Test
    fun parsesFlatObject() {
        val obj = Json.parseObject("""{"code":0,"message":"success","data":{"url":"https://x","type":"gitee"}}""")
        assertEquals(0L, obj["code"])
        assertEquals("success", obj["message"])
        @Suppress("UNCHECKED_CAST")
        val data = obj["data"] as Map<String, Any?>
        assertEquals("https://x", data["url"])
        assertEquals("gitee", data["type"])
    }

    @Test
    fun parsesTypes() {
        val obj = Json.parseObject(
            """{"i":42,"neg":-7,"d":1.5,"exp":1e3,"t":true,"f":false,"n":null,"s":"text","arr":[1,"a",true,null]}""",
        )
        assertEquals(42L, obj["i"])
        assertEquals(-7L, obj["neg"])
        assertEquals(1.5, obj["d"])
        assertEquals(1000.0, obj["exp"])
        assertEquals(true, obj["t"])
        assertEquals(false, obj["f"])
        assertEquals(null, obj["n"])
        assertEquals("text", obj["s"])
        assertEquals(listOf<Any?>(1L, "a", true, null), obj["arr"])
    }

    @Test
    fun parsesEscapes() {
        val obj = Json.parseObject("""{"nl":"a\nb","u":"中文","quote":"he said \"hi\"","slash":"a/b"}""")
        assertEquals("a\nb", obj["nl"])
        assertEquals("中文", obj["u"])
        assertEquals("he said \"hi\"", obj["quote"])
        assertEquals("a/b", obj["slash"])
    }

    @Test
    fun parsesWhitespaceAndNesting() {
        val obj = Json.parseObject("  {  \"a\" : { \"b\" : [ 1 , 2 ] } }  ")
        @Suppress("UNCHECKED_CAST")
        val a = obj["a"] as Map<String, Any?>
        assertEquals(listOf<Any?>(1L, 2L), a["b"])
    }

    @Test
    fun rejectsMalformed() {
        assertFailsWith<Json.SyntaxError> { Json.parse("{") }
        assertFailsWith<Json.SyntaxError> { Json.parse("{\"a\":}") }
        assertFailsWith<Json.SyntaxError> { Json.parse("[1,]") }
        assertFailsWith<Json.SyntaxError> { Json.parse("{\"a\":1}x") }
        assertFailsWith<Json.SyntaxError> { Json.parse("{\"a\" 1}") }
        assertFailsWith<Json.SyntaxError> { Json.parse("\"unclosed") }
        assertFailsWith<Json.SyntaxError> { Json.parse("[1] extra") }
        assertFailsWith<Json.SyntaxError> { Json.parseObject("[1,2]") }
    }

    @Test
    fun surrogatePairsAcrossEscapes() {
        // 😀 = \uD83D\uDE00 分成两个转义出现
        val obj = Json.parseObject("""{"e":"\uD83D\uDE00"}""")
        assertEquals("😀", obj["e"])
        assertTrue(obj["e"] is String)
    }
}
