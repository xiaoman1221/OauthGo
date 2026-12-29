import Foundation
import OauthGoCore

/// 平台 HTTP 传输实现（URLSession），交付给共享核心调用。
/// 核心为同步阻塞式 API；壳层把网络调用放进 Task/后台线程执行。
final class URLSessionTransport: HttpTransport {

    private let session: URLSession

    init(session: URLSession? = nil) {
        let cfg = URLSessionConfiguration.default
        cfg.timeoutIntervalForRequest = 30
        cfg.timeoutIntervalForResource = 60
        self.session = session ?? URLSession(configuration: cfg)
    }

    func execute(request: HttpRequest) throws -> HttpResponse {
        var urlRequest = URLRequest(url: URL(string: request.url)!)
        urlRequest.httpMethod = request.method
        if let headers = request.headers as? [String: String] {
            for (k, v) in headers { urlRequest.setValue(v, forHTTPHeaderField: k) }
        }
        if let body = request.body { urlRequest.httpBody = body.data(using: .utf8) }

        let semaphore = DispatchSemaphore(value: 0)
        var resultData: Data?
        var resultResponse: URLResponse?
        var resultError: Error?
        session.dataTask(with: urlRequest) { data, resp, error in
            resultData = data
            resultResponse = resp
            resultError = error
            semaphore.signal()
        }.resume()
        semaphore.wait()

        if let error { throw error }
        let status = (resultResponse as? HTTPURLResponse)?.statusCode ?? 0
        let body = String(data: resultData ?? Data(), encoding: .utf8) ?? ""
        return HttpResponse(statusCode: Int32(status), body: body)
    }
}
