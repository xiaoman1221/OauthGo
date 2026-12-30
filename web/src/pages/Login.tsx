import { useEffect, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'
import { ArrowRight } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Separator } from '@/components/ui/separator'
import { UserAvatar } from '@/components/user-avatar'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@/components/ui/dialog'
import { ThemeToggle } from '@/components/theme-toggle'
import { authApi, providersApi, type AccountInfo } from '@/lib/api'
import { isWebAuthnSupported, passkeyLogin } from '@/lib/passkey'
import { useUserStore } from '@/store/user'

interface PublicProvider {
  name: string
  display_name: string
  category: string
}

interface LoginBackground {
  style: React.CSSProperties
  /** 背景偏暗时需要把前景文字切成白色 */
  onDark: boolean
  /** 图片类背景对比度不可控，需要额外压一层暗色蒙层 */
  scrim: boolean
}

/** 判断十六进制背景色是否为深色（用于自适应前景文字） */
function isDarkColor(hex: string): boolean {
  const raw = hex.replace('#', '').trim()
  const full = raw.length === 3 ? raw.split('').map((c) => c + c).join('') : raw
  if (!/^[0-9a-fA-F]{6}$/.test(full)) {
    return true
  }
  const r = parseInt(full.slice(0, 2), 16)
  const g = parseInt(full.slice(2, 4), 16)
  const b = parseInt(full.slice(4, 6), 16)
  return (0.299 * r + 0.587 * g + 0.114 * b) / 255 < 0.55
}

export default function Login() {
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const errorMessage = searchParams.get('error')
  const token = useUserStore((s) => s.token)
  const login = useUserStore((s) => s.login)
  const setToken = useUserStore((s) => s.setToken)
  const setUserInfo = useUserStore((s) => s.setUserInfo)

  const [open, setOpen] = useState(false)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [providers, setProviders] = useState<PublicProvider[]>([])
  const [loading, setLoading] = useState(false)
  const [passkeyLoading, setPasskeyLoading] = useState(false)
  // 多账户切换（issue #1）：登录弹窗展示本浏览器已登录的账户，点击一键继续
  const [accounts, setAccounts] = useState<AccountInfo[]>([])
  const [switching, setSwitching] = useState(false)
  const [bg, setBg] = useState<LoginBackground>({ style: {}, onDark: false, scrim: false })
  const hasBackground = bg.style.backgroundImage !== undefined || bg.style.backgroundColor !== undefined

  // 已登录用户直接进入控制台（带错误信息时先展示错误，避免被自动跳转吞掉）
  useEffect(() => {
    if (token && !errorMessage) {
      navigate('/dashboard', { replace: true })
    }
  }, [token, errorMessage, navigate])

  // 第三方登录失败会回到 /login?error=xxx，这里提示并清理地址栏
  useEffect(() => {
    if (!errorMessage) return
    toast.error(errorMessage)
    navigate('/login', { replace: true })
  }, [errorMessage, navigate])

  useEffect(() => {
    providersApi
      .public()
      .then((list) => setProviders(list || []))
      .catch(() => {})
  }, [])

  // 登录页背景来自系统设置（login_bg_mode / login_bg_color / login_bg_image_url）。
  // 此前这三个设置项、/api/auth/config 的字段与 /api/site/bing-daily 接口都已就绪，
  // 但登录页从未读取，等于配置了也没有效果。
  useEffect(() => {
    authApi
      .config()
      .then((cfg) => {
        const mode = String(cfg.login_bg_mode || 'color')
        const rawColor = String(cfg.login_bg_color || '').trim()
        // 颜色为空或非法时回退默认深色，避免出现「白字白底」
        const color = /^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(rawColor) ? rawColor : '#1f4037'
        const image = String(cfg.login_bg_image_url || '').trim()
        if (mode === 'image' && image) {
          setBg({
            style: {
              backgroundImage: 'url("' + image + '")',
              backgroundSize: 'cover',
              backgroundPosition: 'center'
            },
            onDark: true,
            scrim: true
          })
        } else if (mode === 'bing') {
          setBg({
            style: {
              backgroundImage: 'url("/api/site/bing-daily")',
              backgroundSize: 'cover',
              backgroundPosition: 'center'
            },
            onDark: true,
            scrim: true
          })
        } else {
          setBg({ style: { backgroundColor: color }, onDark: isDarkColor(color), scrim: false })
        }
      })
      .catch(() => {})
  }, [])

  const openLogin = () => {
    setUsername('')
    setPassword('')
    setOpen(true)
    // 受控 Dialog 从外部 setState 打开不会触发 onOpenChange，必须在此显式拉取
    loadAccounts()
  }

  // 弹窗打开时拉取本浏览器已登录账户（多账户切换）
  const loadAccounts = () => {
    authApi
      .accounts()
      .then((d) => setAccounts(d.list || []))
      .catch(() => setAccounts([]))
  }

  const onSwitchAccount = async (a: AccountInfo) => {
    if (switching) return
    setSwitching(true)
    try {
      const d = await authApi.switchAccount(a.session_id)
      setToken(d.token)
      setUserInfo(d.user)
      toast.success('已切换到 ' + (d.user.nickname || d.user.username))
      setOpen(false)
      navigate('/dashboard')
    } catch (err) {
      toast.error((err as Error).message || '切换失败')
      // 失效会话已由服务端剔除，刷新列表
      loadAccounts()
    } finally {
      setSwitching(false)
    }
  }

  const onSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!username.trim() || !password) {
      toast.warning('请输入账号与密码')
      return
    }
    setLoading(true)
    try {
      await login(username.trim(), password)
      toast.success('登录成功')
      setOpen(false)
      navigate('/dashboard')
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setLoading(false)
    }
  }

  const onProvider = (p: PublicProvider) => {
    window.location.href = `/api/oauth/${p.name}/login`
  }

  const onPasskey = async () => {
    if (!username.trim()) {
      toast.warning('请先输入用户名 / 邮箱 / 手机号')
      return
    }
    if (!isWebAuthnSupported()) {
      toast.error('当前浏览器不支持 WebAuthn / Passkey')
      return
    }
    setPasskeyLoading(true)
    try {
      await passkeyLogin(username.trim())
      // passkeyLogin 内部落 token 后跳 /oauth-callback，此处无需再处理
    } catch (err) {
      toast.error((err as Error).message || 'Passkey 登录失败')
      setPasskeyLoading(false)
    }
  }

  return (
    <div
      className={'relative flex min-h-screen flex-col' + (hasBackground ? '' : ' bg-background')}
      style={bg.style}
    >
      {/* 图片类背景对比度不可控，压一层暗色蒙层；内容区均声明 relative 以盖在蒙层之上 */}
      {bg.scrim && <div className="absolute inset-0 bg-black/35" aria-hidden />}

      <header className="relative flex items-center justify-between px-6 py-6 md:px-10">
        <div className="flex items-center gap-2.5">
          <span
            className={
              'flex h-7 w-7 items-center justify-center rounded text-xs font-semibold ' +
              (bg.onDark ? 'bg-white text-black' : 'bg-foreground text-background')
            }
          >
            O
          </span>
          <span className={'text-base font-medium tracking-tight ' + (bg.onDark ? 'text-white' : 'text-foreground')}>
            OauthGo
          </span>
        </div>
        <ThemeToggle className={bg.onDark ? 'text-white hover:bg-white/15' : undefined} />
      </header>

      <main className="relative flex flex-1 flex-col items-center justify-center px-6 pb-28 text-center">
        <div className="max-w-2xl animate-fade-in">
          <h1
            className={
              'text-5xl font-light leading-[1.05] tracking-tighter sm:text-6xl ' +
              (bg.onDark ? 'text-white' : 'text-foreground')
            }
          >
            统一授权，<br className="sm:hidden" />一行接入。
          </h1>
          <p
            className={
              'mx-auto mt-6 max-w-md text-[15px] leading-relaxed ' +
              (bg.onDark ? 'text-white/80' : 'text-muted-foreground')
            }
          >
            聚合微信、QQ、GitHub、Google 等二十余个第三方登录渠道，为你的目标站点提供彩虹协议与 REST 两种接入方式。
          </p>
          <div className="mt-10">
            <Button
              type="button"
              size="lg"
              className={
                'h-11 px-8' + (bg.onDark ? ' bg-white text-black hover:bg-white/90' : '')
              }
              onClick={openLogin}
            >
              进入控制台
              <ArrowRight className="h-4 w-4" />
            </Button>
          </div>
        </div>
      </main>

      <footer className={'relative pb-6 text-center text-xs ' + (bg.onDark ? 'text-white/70' : 'text-muted-foreground')}>
        <Link
          to="/docs"
          target="_blank"
          className={'transition-colors duration-150 ' + (bg.onDark ? 'hover:text-white' : 'hover:text-foreground')}
        >
          接口文档
        </Link>
      </footer>

      {/* 登录弹窗：中心渐变出现 */}
      <Dialog
        open={open}
        onOpenChange={(o) => {
          setOpen(o)
          if (o) loadAccounts()
        }}
      >
        <DialogContent className="max-w-sm gap-5">
          <DialogHeader>
            <DialogTitle>登录控制台</DialogTitle>
            <DialogDescription>使用用户名、邮箱或手机号登录</DialogDescription>
          </DialogHeader>

          {accounts.length > 0 && (
            <div className="space-y-2">
              <div className="flex items-center gap-4">
                <Separator className="flex-1" />
                <span className="text-xs text-muted-foreground">已登录的账户</span>
                <Separator className="flex-1" />
              </div>
              <div className="grid gap-2">
                {accounts.map((a) => (
                  <button
                    key={a.session_id}
                    type="button"
                    disabled={switching}
                    onClick={() => onSwitchAccount(a)}
                    className="flex w-full items-center gap-3 rounded-lg border border-border px-3 py-2.5 text-left text-sm transition-colors hover:bg-accent disabled:opacity-50"
                  >
                    <UserAvatar avatar={a.avatar} email={a.username} username={a.nickname || a.username} size="sm" />
                    <span className="min-w-0 flex-1 truncate font-medium">{a.nickname || a.username}</span>
                    {a.current && (
                      <span className="rounded bg-secondary px-1.5 py-0.5 text-xs text-muted-foreground">当前</span>
                    )}
                    <ArrowRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  </button>
                ))}
              </div>
            </div>
          )}

          <form onSubmit={onSubmit} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="login-username">账号</Label>
              <Input
                id="login-username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="用户名 / 邮箱 / 手机号"
                autoComplete="username"
                autoFocus
              />
            </div>
            <div className="space-y-1.5">
              <div className="flex items-center justify-between">
                <Label htmlFor="login-password">密码</Label>
                <Link
                  to="/forgot-password"
                  className="text-xs text-muted-foreground transition-colors duration-150 hover:text-foreground"
                >
                  忘记密码？
                </Link>
              </div>
              <Input
                id="login-password"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="请输入密码"
                autoComplete="current-password"
              />
            </div>
            <Button type="submit" size="lg" className="w-full" disabled={loading}>
              {loading ? '登录中…' : '登录'}
              {!loading && <ArrowRight className="h-4 w-4" />}
            </Button>
          </form>

          <div className="flex items-center gap-4">
            <Separator className="flex-1" />
            <span className="text-xs text-muted-foreground">无密码登录</span>
            <Separator className="flex-1" />
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="w-full"
            disabled={passkeyLoading}
            onClick={onPasskey}
          >
            {passkeyLoading ? '等待安全密钥…' : '使用 Passkey / 安全密钥登录'}
          </Button>

          {providers.length > 0 && (
            <>
              <div className="flex items-center gap-4">
                <Separator className="flex-1" />
                <span className="text-xs text-muted-foreground">其他登录方式</span>
                <Separator className="flex-1" />
              </div>
              <div className="flex flex-wrap gap-2">
                {providers.map((p) => (
                  <Button key={p.name} type="button" variant="outline" size="sm" onClick={() => onProvider(p)}>
                    {p.display_name}
                  </Button>
                ))}
              </div>
            </>
          )}

          <DialogFooter className="sm:justify-center">
            <p className="text-sm text-muted-foreground">
              还没有账号？{' '}
              <Link to="/register" className="font-medium text-foreground transition-colors duration-150 hover:text-muted-foreground">
                注册
              </Link>
            </p>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
