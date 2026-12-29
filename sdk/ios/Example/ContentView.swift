import SwiftUI
import OauthGoSDK

/// OauthGo iOS 最小接入示例
struct ContentView: View {
    @State private var status = "未登录"
    @State private var nickname = ""

    // 配置与应用后台登记的 App 一致
    private let client = OauthGoClient(config: .init(
        host: "https://sso.example.com",
        appID: "YOUR_APPID",
        appKey: "",            // OAuth2+PKCE 公共客户端无需内嵌 AppKey；REST/设备码模式填入
        scheme: "myapp"
    ))

    var body: some View {
        VStack(spacing: 20) {
            Text(status).font(.headline)
            if !nickname.isEmpty { Text("欢迎，\(nickname)") }

            Button("OAuth2 + PKCE 登录（推荐）") {
                status = "登录中…"
                Task {
                    do {
                        let session = try await client.presentOAuth2Login(scopes: ["openid", "profile"])
                        nickname = session.userinfo?.nickname ?? session.userinfo?.preferredUsername ?? session.userinfo?.sub ?? ""
                        status = "OAuth2 登录成功"
                    } catch {
                        status = "失败：\(error.localizedDescription)"
                    }
                }
            }

            Button("REST 签名登录（兼容模式）") {
                status = "登录中…"
                Task {
                    do {
                        let url = try await client.restLoginURL(type: "gitee")
                        let callback = try await client.presentWebAuth(url: url, scheme: client.config.scheme, prefersEphemeral: false)
                        let session = try await client.handleRESTCallback(callback)
                        nickname = session.userinfo?.nickname ?? ""
                        status = "REST 登录成功（\(session.provider)）"
                    } catch {
                        status = "失败：\(error.localizedDescription)"
                    }
                }
            }

            Button("设备码登录") {
                status = "登录中…"
                Task {
                    do {
                        let session = try await client.deviceLogin()
                        nickname = session.userinfo?.nickname ?? ""
                        status = "设备码登录成功"
                    } catch {
                        status = "失败：\(error.localizedDescription)"
                    }
                }
            }
        }
        .padding()
    }
}

#Preview { ContentView() }
