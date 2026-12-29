package com.manjiuqi.oauthgo.sdk

import com.manjiuqi.oauthgo.core.HttpRequest
import com.manjiuqi.oauthgo.core.HttpResponse
import com.manjiuqi.oauthgo.core.HttpTransport
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.net.HttpURLConnection
import java.net.URL

/** 平台 HTTP 传输实现（HttpURLConnection），交付给共享核心调用。 */
internal class AndroidHttpTransport : HttpTransport {

    override fun execute(request: HttpRequest): HttpResponse {
        val conn = URL(request.url).openConnection() as HttpURLConnection
        conn.requestMethod = request.method
        conn.connectTimeout = 15_000
        conn.readTimeout = 30_000
        for ((k, v) in request.headers) conn.setRequestProperty(k, v)
        val requestBody: String? = request.body
        if (requestBody != null) {
            conn.doOutput = true
            conn.outputStream.use { it.write(requestBody.toByteArray(Charsets.UTF_8)) }
        }
        val body = (conn.inputStream ?: conn.errorStream)?.use {
            it.readBytes().toString(Charsets.UTF_8)
        } ?: ""
        return HttpResponse(conn.responseCode, body)
    }

    /** 在 IO 线程执行（壳层线程模型：核心 API 为同步阻塞式） */
    suspend fun executeAsync(request: HttpRequest): HttpResponse =
        withContext(Dispatchers.IO) { execute(request) }
}
