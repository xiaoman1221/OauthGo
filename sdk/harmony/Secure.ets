/**
 * 安全随机数（壳层职责：平台 CSPRNG；核心只做派生与校验）。
 * 原 Crypto.ets 的 MD5 / SHA-256 已下沉至共享核心（KMP 三端同源，RFC 向量回归）。
 */
import { cryptoFramework } from '@kit.CryptoArchitectureKit';

const ALPHABET: string = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~';

export class Secure {
  /** PKCE code_verifier（RFC 7636：43~128 位 URL 安全字符） */
  static async pkceVerifier(length: number = 64): Promise<string> {
    return Secure.randomString(length);
  }

  /** OAuth2 state */
  static async randomState(length: number = 24): Promise<string> {
    return Secure.randomString(length);
  }

  /** cryptoFramework.createRandom + 拒绝采样（91×2=182 内均匀映射，消除模偏差） */
  private static async randomString(length: number): Promise<string> {
    const rand = cryptoFramework.createRandom();
    const sb: string[] = [];
    while (sb.length < length) {
      const data = await rand.generateBytes(16);
      const bytes = new Uint8Array(data.data.buffer);
      for (const b of bytes) {
        if (sb.length >= length) {
          break;
        }
        if (b < ALPHABET.length * 2) {
          sb.push(ALPHABET[b % ALPHABET.length]);
        }
      }
    }
    return sb.join('');
  }
}
