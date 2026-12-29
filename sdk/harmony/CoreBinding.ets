/**
 * 共享核心绑定层（唯一的互操作适配点）。
 *
 * 协议编排全部在共享核心 com.manjiuqi.oauthgo:core（KMP，iOS/Android/HarmonyOS 同源）。
 * 鸿蒙产物由 CPF-KMP-CMP 工具链编译（见 README 与 sdk-core 鸿蒙工作流），
 * 经 OHPM 引入后在本文件统一 import / re-export。
 *
 * 若你的 CPF 产物模块名不同，只需修改本文件的 import 语句。
 */
import {
  HttpRequest,
  HttpResponse,
  HttpTransport,
  Pkce,
  Callbacks,
  TokenResponse,
  OidcUserinfo,
  OauthUserInfo,
  RestLoginResult,
  DeviceAuthResult,
  DevicePollResult,
  DeviceTokenResult
} from '@manjiuqi/oauthgo-core';

export {
  HttpRequest,
  HttpResponse,
  HttpTransport,
  Pkce,
  Callbacks,
  TokenResponse,
  OidcUserinfo,
  OauthUserInfo,
  RestLoginResult,
  DeviceAuthResult,
  DevicePollResult,
  DeviceTokenResult
};
