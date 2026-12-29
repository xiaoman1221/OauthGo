import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { util } from '@kit.ArkTS';

/** Uint8Array → number[] */
function u8ToArray(data: Uint8Array): number[] {
  const out: number[] = [];
  data.forEach((b: number) => out.push(b));
  return out;
}

function bytesToHex(bytes: number[]): string {
  return bytes.map((b: number) => b.toString(16).padStart(2, '0')).join('');
}

function base64URL(bytes: number[]): string {
  const b64 = util.base64Helper.encodeToStringSync(new Uint8Array(bytes));
  return b64.replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function textToUint8(s: string): Uint8Array {
  const coder = new util.TextEncoder();
  return coder.encodeInto(s);
}

/** 加密工具：MD5（仅用于 OauthGo REST 协议签名——协议规范固定 MD5）、PKCE、随机 state */
export class Crypto {

  /** MD5 摘要（hex 小写） */
  static async md5Hex(input: string): Promise<string> {
    const md = cryptoFramework.createMd('MD5');
    await md.update({ data: textToUint8(input) });
    const digest = await md.digest();
    return bytesToHex(u8ToArray(digest.data));
  }

  /** REST 签名：参数按 key 升序拼接 k=v&...，末尾拼 &key=AppKey，取 MD5 小写 */
  static async restSign(params: Record<string, string>, appKey: string): Promise<string> {
    const keys = Object.keys(params).filter((k: string) => k !== 'sign').sort();
    const sorted = keys.map((k: string) => `${k}=${params[k]}`).join('&');
    return Crypto.md5Hex(`${sorted}&key=${appKey}`);
  }

  /** 密码学随机字节（cryptoFramework random） */
  static async randomBytes(n: number): Promise<number[]> {
    const rand = cryptoFramework.createRandom();
    const blob = await rand.generateBytes(n);
    return u8ToArray(blob.data);
  }

  /** PKCE code_verifier：43~128 位 URL 安全随机串 */
  static async pkceVerifier(): Promise<string> {
    return base64URL(await Crypto.randomBytes(48));
  }

  /** PKCE code_challenge（S256） */
  static async pkceChallengeS256(verifier: string): Promise<string> {
    const md = cryptoFramework.createMd('SHA256');
    await md.update({ data: textToUint8(verifier) });
    const digest = await md.digest();
    return base64URL(u8ToArray(digest.data));
  }

  /** 随机 state（防 CSRF） */
  static async randomState(): Promise<string> {
    return bytesToHex(await Crypto.randomBytes(16));
  }
}
