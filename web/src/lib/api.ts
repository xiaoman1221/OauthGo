import axios from 'axios'
import type { AxiosRequestConfig } from 'axios'

const http = axios.create({
  baseURL: '/api',
  timeout: 20000
})

http.interceptors.request.use((config) => {
  const token = localStorage.getItem('token')
  if (token) {
    config.headers.Authorization = `Bearer ${token}`
  }
  return config
})

http.interceptors.response.use(
  (response) => {
    const res = response.data
    if (res && typeof res === 'object' && 'code' in res && res.code !== 0) {
      return Promise.reject(new Error(res.message || '请求失败'))
    }
    return res
  },
  (error) => {
    if (error.response && error.response.status === 401) {
      localStorage.removeItem('token')
      if (window.location.pathname !== '/login') {
        window.location.href = '/login'
      }
    }
    const message = error.response?.data?.message || error.message || '网络错误'
    return Promise.reject(new Error(message))
  }
)

// 类型定义
export interface User {
  id: number
  username: string
  nickname: string
  avatar: string
  email: string
  phone: string
  role: string
  password_set: boolean
  created_at: string
  updated_at: string
}

export interface App {
  id: number
  owner_id: number
  owner_name?: string
  name: string
  platforms: string[]
  platform: string
  appid: string
  app_key: string
  mode: string
  types: string[]
  domains: string
  schemes: string
  redirect_uris: string[]
  sample_params: Record<string, string>
  cas_services: string[]
  enable_refresh: boolean
  oidc_discovery_url: string
  status: number
  /** 审核状态：approved（含免审的存量与管理员创建）| pending 待审核 | rejected 已驳回 */
  review_status: 'approved' | 'pending' | 'rejected' | string
  review_note: string
  reviewed_at: string | null
  created_at: string
  updated_at: string
}

export interface LoginRecord {
  id: number
  app_id: number
  app_name: string
  open_id: string
  union_id: string
  username: string
  nickname: string
  avatar: string
  platform: string
  ip: string
  location: string
  user_agent: string
  status: number
  login_time: string
  uid_label: string
  uid_value: string
}

export interface Provider {
  id: number
  name: string
  display_name: string
  category: string
  client_id: string
  /** 已配置时为 ******** 占位符，不再回传明文 */
  client_secret: string
  client_secret_set: boolean
  config: string
  enabled: boolean
  main_site: boolean
  sort: number
  callback_url: string
}

export interface SettingDef {
  key: string
  value: string
  description: string
  group: string
  sensitive: boolean
}

/** 多账户切换列表项（GET /api/auth/accounts） */
export interface AccountInfo {
  session_id: string
  user_id: number
  username: string
  nickname: string
  avatar: string
  role: string
  current: boolean
}

export interface PasskeyCredential {
  id: number
  user_id: number
  name: string
  credential_id: string
  created_at: string
  last_used_at: string | null
}

export interface Binding {
  name: string
  display_name: string
  category: string
  bound: boolean
  nickname?: string
  avatar?: string
}

export interface AuditLog {
  id: number
  user_id: number
  username: string
  action: string
  result: 'success' | 'failed' | 'denied' | 'rate_limited' | string
  security: boolean
  level: string
  method: string
  path: string
  resource: string
  resource_id: string
  ip: string
  user_agent: string
  params: string
  status: number
  message: string
  created_at: string
}

export interface Ban {
  id: number
  kind: 'ip' | 'user' | string
  target: string
  reason: string
  created_by: number
  expires_at: string | null
  created_at: string
}

export interface WatchedUser {
  id: number
  username: string
  nickname: string
  role: string
  watched: boolean
  watch_reason: string
  last_denied_at: string | null
  updated_at: string
}

export interface UserSessionInfo {
  id: string
  ip: string
  user_agent: string
  created_at: string
  last_used_at: string
  expires_at: string
  current: boolean
}

async function get<T>(url: string, config?: AxiosRequestConfig): Promise<T> {
  const res = await http.get(url, config)
  return (res as unknown as { data: T }).data
}

async function post<T>(url: string, data?: unknown): Promise<T> {
  const res = await http.post(url, data)
  return (res as unknown as { data: T }).data
}

async function put<T>(url: string, data?: unknown): Promise<T> {
  const res = await http.put(url, data)
  return (res as unknown as { data: T }).data
}

async function del<T>(url: string): Promise<T> {
  const res = await http.delete(url)
  return (res as unknown as { data: T }).data
}

// ---------- 认证 ----------
export const authApi = {
  config: () => get<Record<string, unknown>>('/auth/config'),
  login: (data: { username: string; password: string }) =>
    post<{ token: string; user: User }>('/auth/login', data),
  register: (data: Record<string, unknown>) => post<unknown>('/auth/register', data),
  sendCode: (data: { scope: string; account: string }) => post<unknown>('/auth/send-code', data),
  forgot: (data: { account: string; code: string; password: string }) =>
    post<unknown>('/auth/forgot', data),
  // 一次性登录码兑换 JWT（/oauth-callback?code= 回跳后调用）
  exchangeLoginCode: (code: string) =>
    post<{ token: string; user: User }>('/auth/code-exchange', { code }),
  // OIDC 登录会话：退出与在线会话管理
  logout: () => post<unknown>('/auth/logout'),
  sessions: () => get<{ list: UserSessionInfo[] }>('/auth/sessions'),
  revokeSession: (id: string) => del<unknown>(`/auth/sessions/${id}`),
  me: () => get<User>('/auth/me'),
  updateProfile: (data: Record<string, unknown>) => put<User>('/auth/me', data),
  changePassword: (data: { old_password?: string; new_password: string }) =>
    put<unknown>('/auth/password', data),
  // 一键吊销本账号全部登录凭证（在线会话 + 已签发 JWT）
  revokeAll: () => post<unknown>('/auth/revoke-all'),
  // 多账户切换（同一浏览器保留多个已登录账户）
  accounts: () => get<{ list: AccountInfo[] }>('/auth/accounts'),
  switchAccount: (sessionId: string) =>
    post<{ token: string; user: User }>('/auth/accounts/switch', { session_id: sessionId }),
  removeAccount: (sessionId: string) => post<unknown>('/auth/accounts/remove', { session_id: sessionId }),
  clearAllAccounts: () => post<unknown>('/auth/accounts/clear-all'),
  bindings: () => get<Binding[]>('/auth/bindings'),
  passkeys: () => get<{ list: PasskeyCredential[] }>('/auth/passkey'),
  removePasskey: (id: number) => del<unknown>(`/auth/passkey/${id}`),
  bindLogin: (provider: string) => get<{ url: string }>(`/auth/bind/${provider}`),
  unbindLogin: (provider: string) => del<unknown>(`/auth/bind/${provider}`)
}

// ---------- 应用 ----------
export interface AppsListData {
  list: App[]
  owners: Record<string, { id: number; name: string; username: string }>
  /** 普通用户可能被后台禁止创建应用（管理员恒为 true） */
  can_create: boolean
  /** 普通用户创建的应用是否需要管理员审核 */
  review_required: boolean
}

export const appsApi = {
  list: () => get<AppsListData>('/apps'),
  create: (data: Record<string, unknown>) => post<App>('/apps', data),
  update: (id: number, data: Record<string, unknown>) => put<App>(`/apps/${id}`, data),
  remove: (id: number) => del<unknown>(`/apps/${id}`),
  /** 管理员审核：action=approve 通过并启用 / reject 驳回（note 为必填原因） */
  review: (id: number, action: 'approve' | 'reject', note?: string) =>
    post<App>(`/apps/${id}/review`, { action, note: note || '' })
}

// ---------- SDK 发行信息（公开端点，应用管理处「SDK 下载」卡片数据源） ----------
export interface SdkPlatformInfo {
  label: string
  package_name: string
  maven?: string
  gradle_line?: string
  download_url?: string
  spm_url?: string
  spm_path?: string
  ohpm_line?: string
  source: string
  min_sdk?: number
  min_ios?: string
  min_api?: number
}

export interface SdkInfo {
  version: string
  group: string
  repo: string
  platforms: Record<string, SdkPlatformInfo>
  docs: Record<string, string>
}

export const sdkApi = {
  info: () => get<SdkInfo>('/sdk/info')
}

// ---------- 登录记录 ----------
export const loginsApi = {
  list: (params: Record<string, unknown>) =>
    get<{ list: LoginRecord[]; total: number }>('/logins', { params }),
  remove: (id: number) => del<unknown>(`/logins/${id}`),
  batchRemove: (ids: number[]) => post<unknown>('/logins/batch-delete', { ids }),
  export: (params: Record<string, unknown>) =>
    http.get('/logins/export', { params, responseType: 'blob' })
}

// ---------- 设置 ----------
export const settingsApi = {
  list: () => get<{ groups: Record<string, SettingDef[]> }>('/settings'),
  update: (items: { key: string; value: string }[]) => put<unknown>('/settings', { items }),
  testSMTP: (to: string) => post<unknown>('/settings/test/smtp', { to }),
  testSMS: (phone: string) => post<unknown>('/settings/test/sms', { phone }),
  /** SAML IdP 签名证书信息（含 PEM） */
  samlCert: () => get<SAMLCertInfo>('/saml/cert'),
  /** 轮换 SAML 签名证书（重新生成密钥对，SP 需同步新证书） */
  samlCertRotate: () => post<SAMLCertInfo>('/saml/cert/regenerate', {})
}

export interface SAMLCertInfo {
  subject: string
  serial_number: string
  not_before: string
  not_after: string
  issuer: string
  certificate: string
}

// ---------- 用户管理 ----------
export const usersApi = {
  list: (params: Record<string, unknown>) =>
    get<{ list: User[]; total: number }>('/users', { params }),
  create: (data: Record<string, unknown>) => post<User>('/users', data),
  update: (id: number, data: Record<string, unknown>) => put<User>(`/users/${id}`, data),
  remove: (id: number) => del<unknown>(`/users/${id}`)
}

// ---------- 安全中心（管理员） ----------
export const auditApi = {
  list: (params: Record<string, unknown>) =>
    get<{ list: AuditLog[]; total: number }>('/audit-logs', { params })
}

export const securityApi = {
  bans: () => get<{ list: Ban[] }>('/security/bans'),
  createBan: (data: Record<string, unknown>) => post<Ban>('/security/bans', data),
  deleteBan: (id: number) => del<unknown>(`/security/bans/${id}`),
  watchedUsers: () => get<{ list: WatchedUser[] }>('/security/watched-users'),
  updateWatch: (id: number, data: Record<string, unknown>) =>
    put<unknown>(`/security/watched-users/${id}`, data)
}

// ---------- 登录渠道 ----------
export const providersApi = {
  public: () => get<{ name: string; display_name: string; category: string }[]>('/oauth/providers'),
  list: () => get<{ list: Provider[] }>('/providers'),
  update: (name: string, data: Record<string, unknown>) => put<unknown>(`/providers/${name}`, data),
  test: (name: string, data: Record<string, unknown>) =>
    post<{ message: string; auth_url?: string }>(`/providers/${name}/test`, data)
}

// ---------- SAML 服务提供方（IdP） ----------
export interface SamlSP {
  id: number
  owner_id: number
  name: string
  entity_id: string
  acs_url: string
  slo_url: string
  name_id_format: string
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface SamlCertInfo {
  subject: string
  serial_number: string
  not_before: string
  not_after: string
  issuer: string
  certificate?: string
}

export const samlApi = {
  list: () =>
    get<{
      list: SamlSP[]
      owners: Record<string, { id: number; name: string; username: string }>
      endpoints: { metadata_url: string; sso_url: string; slo_url: string; entity_id: string }
    }>('/saml/sps'),
  create: (data: Record<string, unknown>) => post<SamlSP>('/saml/sps', data),
  update: (id: number, data: Record<string, unknown>) => put<SamlSP>(`/saml/sps/${id}`, data),
  remove: (id: number) => del<unknown>(`/saml/sps/${id}`),
  testLogin: (id: number) => post<unknown>(`/saml/sps/${id}/test`, {}),
  cert: () => get<SamlCertInfo>('/saml/cert'),
  regenerateCert: () => post<SamlCertInfo>('/saml/cert/regenerate', {})
}

// ---------- CAS 服务端 / LDAP 目录服务（认证服务端页，管理员） ----------
export interface CasClientInfo {
  base_url: string
  endpoints: Record<string, string>
  note: string
}

export interface LdapServerStatus {
  enabled: boolean
  running: boolean
  port: number
  base_dn: string
}

export const casInfoApi = {
  info: () => get<CasClientInfo>('/cas/info')
}

export const ldapServerApi = {
  status: () => get<LdapServerStatus>('/ldap-server/status')
}

export { http }
