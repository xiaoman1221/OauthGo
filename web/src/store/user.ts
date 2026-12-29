import { create } from 'zustand'
import { authApi, http } from '@/lib/api'
import type { User } from '@/lib/api'

interface UserState {
  token: string
  userInfo: User | null
  /** 是否已完成一次 /auth/me 尝试（无论成功失败），用于区分「加载中」与「未登录」 */
  initialized: boolean
  login: (username: string, password: string) => Promise<User>
  setToken: (token: string) => void
  fetchUser: () => Promise<void>
  setUserInfo: (user: User) => void
  logout: () => void
  /** 仅清除本地登录态（不吊销服务端会话）——「添加账户」跳登录页前使用，当前账户的会话保留在多账户列表中 */
  clearLocalSession: () => void
}

export const useUserStore = create<UserState>((set) => ({
  token: localStorage.getItem('token') || '',
  userInfo: null,
  initialized: false,
  login: async (username, password) => {
    const data = await authApi.login({ username, password })
    localStorage.setItem('token', data.token)
    set({ token: data.token, userInfo: data.user, initialized: true })
    return data.user
  },
  setToken: (token) => {
    localStorage.setItem('token', token)
    set({ token })
  },
  fetchUser: async () => {
    const token = localStorage.getItem('token')
    if (!token) {
      set({ initialized: true })
      return
    }
    try {
      const user = await authApi.me()
      set({ userInfo: user, initialized: true })
    } catch {
      // 401 已由响应拦截器统一清 token 并跳登录；其它错误同样标记为「已尝试」，
      // 避免需要登录态校验的页面（如上 RequireAdmin）永远停在加载骨架屏。
      set({ initialized: true })
    }
  },
  // 直接写入用户信息（如回调页用一次性 code 兑换后返回的 user）同样视为已完成认证状态查询
  setUserInfo: (user) => set({ userInfo: user, initialized: true }),
  logout: () => {
    // 同步吊销服务端 OIDC 登录会话（尽力而为，失败不影响本地退出）
    http.post('/auth/logout').catch(() => {})
    localStorage.removeItem('token')
    set({ token: '', userInfo: null, initialized: true })
  },
  clearLocalSession: () => {
    localStorage.removeItem('token')
    set({ token: '', userInfo: null, initialized: true })
  }
}))

// 派生选择器
export const useIsLogin = () => useUserStore((s) => !!s.token)
export const useIsAdmin = () => useUserStore((s) => s.userInfo?.role === 'admin')
