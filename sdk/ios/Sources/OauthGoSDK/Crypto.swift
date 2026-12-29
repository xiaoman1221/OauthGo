import Foundation
import CommonCrypto
import CryptoKit

enum Crypto {

    /// MD5（仅用于 OauthGo REST 协议签名——协议规范固定 MD5，非新设计的安全用途）
    static func md5Hex(_ s: String) -> String {
        let data = Data(s.utf8)
        var digest = [UInt8](repeating: 0, count: Int(CC_MD5_DIGEST_LENGTH))
        data.withUnsafeBytes { pointer in
            _ = CC_MD5(pointer.baseAddress, CC_LONG(data.count), &digest)
        }
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    /// REST 签名：参数按 key 升序拼接 k=v&...，末尾拼 &key=AppKey，取 MD5 小写
    static func restSign(_ params: [String: String], appKey: String) -> String {
        let sorted = params.filter { $0.key != "sign" }
            .sorted { $0.key < $1.key }
            .map { "\($0.key)=\($0.value)" }
            .joined(separator: "&")
        return md5Hex("\(sorted)&key=\(appKey)")
    }

    /// PKCE code_verifier：43~128 位 URL 安全随机串
    static func pkceVerifier() -> String {
        var bytes = [UInt8](repeating: 0, count: 48)
        _ = SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes)
        return Data(bytes).base64URLEncodedString()
    }

    /// PKCE code_challenge（S256）
    static func pkceChallengeS256(verifier: String) -> String {
        let digest = SHA256.hash(data: Data(verifier.utf8))
        return Data(digest).base64URLEncodedString()
    }

    /// 随机 state（防 CSRF）
    static func randomState() -> String {
        var bytes = [UInt8](repeating: 0, count: 16)
        _ = SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes)
        return Data(bytes).hexString()
    }
}

extension Data {
    func base64URLEncodedString() -> String {
        base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    func hexString() -> String { map { String(format: "%02x", $0) }.joined() }
}
