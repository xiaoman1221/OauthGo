/**
 * 平台 HTTP 传输实现（@ohos.http），交付给共享核心调用。
 * 核心为同步阻塞式 API；ArkTS 侧以 Promise 包装异步实现。
 */
import { http } from '@kit.NetworkKit';
import { HttpRequest, HttpResponse, HttpTransport } from './CoreBinding';
import { OauthGoException } from './Models';

export class ArkHttpTransport implements HttpTransport {
  async execute(request: HttpRequest): Promise<HttpResponse> {
    return new Promise<HttpResponse>((resolve, reject) => {
      const req = http.createHttp();
      const options: http.HttpRequestOptions = {
        method: request.method as http.HttpRequestMethod,
        header: request.headers,
        connectTimeout: 15000,
        readTimeout: 30000,
        expectDataType: http.HttpDataType.STRING
      };
      if (request.body !== undefined && request.body !== null) {
        options.extraData = request.body;
      }
      req.request(request.url, options, (err, data) => {
        if (err) {
          reject(new OauthGoException(`网络请求失败: ${err.message}`));
        } else {
          const resp = new HttpResponse();
          resp.statusCode = data.responseCode;
          resp.body = data.result as string;
          resolve(resp);
        }
        req.destroy();
      });
    });
  }
}
