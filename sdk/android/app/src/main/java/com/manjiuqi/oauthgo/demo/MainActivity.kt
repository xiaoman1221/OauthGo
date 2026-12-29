package com.manjiuqi.oauthgo.demo

import android.content.Intent
import android.os.Bundle
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Button
import androidx.appcompat.app.AppCompatActivity
import com.manjiuqi.oauthgo.sdk.OauthGoClient
import com.manjiuqi.oauthgo.sdk.OauthGoConfig
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch

/**
 * OauthGo Android 最小接入示例：
 * 1. oauthgo 库加入依赖（Maven：com.manjiuqi.oauthgo:core + sdk）
 * 2. Manifest 注册 scheme intent-filter（与本文件 SCHEME 一致）
 * 3. 三种登录方式见按钮
 */
class MainActivity : AppCompatActivity() {

    companion object {
        private const val HOST = "https://sso.example.com"
        private const val APP_ID = "YOUR_APPID"
        private const val APP_KEY = "" // REST / 设备码模式填入；OAuth2+PKCE 公共客户端留空
        private const val SCHEME = "myapp"
    }

    private lateinit var client: OauthGoClient
    private lateinit var statusView: TextView
    private lateinit var nicknameView: TextView
    private var pendingRequest: OauthGoClient.OAuth2AuthorizeRequest? = null

    private val scope = CoroutineScope(Dispatchers.Main)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        client = OauthGoClient(this, OauthGoConfig(host = HOST, appID = APP_ID, appKey = APP_KEY, scheme = SCHEME))

        statusView = TextView(this)
        nicknameView = TextView(this)
        val layout = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(48, 96, 48, 48)
            addView(statusView)
            addView(nicknameView)
            addView(button("OAuth2 + PKCE 登录（推荐）") { startOAuth2() })
            addView(button("REST 签名登录（兼容模式）") { startREST() })
            addView(button("设备码登录") { startDevice() })
        }
        setContentView(layout)
        statusView.text = "未登录"

        // 冷启动即由 scheme 唤起时
        intent?.data?.let { onCallback(it) }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        intent.data?.let { onCallback(it) }
    }

    private fun onCallback(data: android.net.Uri) {
        val pending = pendingRequest
        scope.launch {
            runCatching {
                if (data.getQueryParameter("type") != null && pending == null) {
                    client.handleRESTCallback(data) // REST 模式回跳
                } else {
                    client.handleOAuth2Callback(data, pending!!)
                }
            }.onSuccess { session ->
                statusView.text = "登录成功（${session.provider}）"
                nicknameView.text = "欢迎，${session.userinfo?.nickname ?: session.restUser?.nickname ?: ""}"
            }.onFailure { statusView.text = "失败：${it.message}" }
            pendingRequest = null
        }
    }

    private fun startOAuth2() {
        statusView.text = "登录中…"
        pendingRequest = client.startOAuth2Login(listOf("openid", "profile"))
    }

    private fun startREST() {
        statusView.text = "登录中…"
        scope.launch { runCatching { client.startRESTLogin("gitee") }.onFailure { statusView.text = "失败：${it.message}" } }
    }

    private fun startDevice() {
        statusView.text = "登录中…"
        scope.launch {
            runCatching {
                client.deviceLogin(onUserCode = { code ->
                    statusView.text = "请在浏览器输入设备码：$code"
                })
            }.onSuccess { session ->
                statusView.text = "设备码登录成功"
                nicknameView.text = "欢迎，${session.userinfo?.nickname ?: ""}"
            }.onFailure { statusView.text = "失败：${it.message}" }
        }
    }

    private fun button(text: String, onClick: () -> Unit): Button =
        Button(this).apply { this.text = text; setOnClickListener { onClick() } }
}
