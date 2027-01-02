import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'
import { Plus } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { StatusBadge } from '@/components/status-badge'
import { Checkbox } from '@/components/ui/checkbox'
import { Switch } from '@/components/ui/switch'
import { Separator } from '@/components/ui/separator'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow
} from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ConfirmDialog } from '@/components/ui/confirm'
import { CodeBlock } from '@/components/code-block'
import { appsApi, providersApi, sdkApi, type App, type Provider, type SdkInfo } from '@/lib/api'
import { useIsAdmin } from '@/store/user'
import SamlSPs from '@/pages/SamlSPs'
import AuthServers from '@/pages/AuthServers'

const TYPE_LABELS: Record<string, string> = {
  wechat: '微信',
  wechat_miniprogram: '微信小程序',
  qq: 'QQ',
  weibo: '微博',
  gitee: 'Gitee',
  douyin: '抖音',
  baidu: '百度',
  alipay: '支付宝',
  dingtalk: '钉钉',
  wecom: '企业微信',
  lark: '飞书',
  infoflow: '如流',
  google: 'Google',
  github: 'GitHub',
  microsoft: 'Microsoft',
  apple: 'Apple',
  discord: 'Discord',
  facebook: 'Facebook',
  linkedin: 'LinkedIn',
  oauth2: '通用OAuth2/OIDC'
}

const MODE_LABELS: Record<string, { label: string; variant: 'default' | 'secondary' | 'outline' }> = {
  compat: { label: '兼容模式', variant: 'default' },
  rainbow: { label: '仅彩虹协议', variant: 'secondary' },
  rest: { label: '仅REST接口', variant: 'outline' },
  oauth2: { label: '仅OAuth2/OIDC', variant: 'outline' }
}

const PLATFORMS: { value: string; label: string }[] = [
  { value: 'web', label: 'Web' },
  { value: 'ios', label: 'iOS' },
  { value: 'android', label: 'Android' },
  { value: 'harmonyos', label: 'HarmonyOS' },
  { value: 'pc', label: 'PC' }
]

const platformLabel = (p: string) => PLATFORMS.find((x) => x.value === p)?.label || p

interface AppForm {
  id?: number
  name: string
  platforms: string[]
  mode: string
  types: string[]
  appid: string
  app_key: string
  domains: string
  schemes: string
  redirect_uris: string
  sample_params: string
  cas_services: string
  enable_refresh: boolean
  status: number
  regenerate_key: boolean
}

const emptyForm: AppForm = {
  name: '',
  platforms: ['web'],
  mode: 'compat',
  types: [],
  appid: '',
  app_key: '',
  domains: '',
  schemes: '',
  redirect_uris: '',
  sample_params: '',
  cas_services: '',
  enable_refresh: false,
  status: 1,
  regenerate_key: false
}

// parseSampleParams / formatSampleParams 接入示例参数在表单里按「每行 key=value」编辑，存储为 JSON 对象
const parseSampleParams = (text: string): Record<string, string> => {
  const out: Record<string, string> = {}
  text.split(/\n/).forEach((line) => {
    const i = line.indexOf('=')
    if (i <= 0) return
    const k = line.slice(0, i).trim()
    if (k) out[k] = line.slice(i + 1).trim()
  })
  return out
}

const formatSampleParams = (params?: Record<string, string>): string =>
  Object.entries(params || {})
    .map(([k, v]) => `${k}=${v}`)
    .join('\n')

export default function Apps() {
  const isAdmin = useIsAdmin()
  const [searchParams] = useSearchParams()
  // /saml 旧路由重定向到 /apps?tab=saml；默认接入应用
  const [tab, setTab] = useState(searchParams.get('tab') === 'saml' ? 'saml' : 'apps')
  const [apps, setApps] = useState<App[]>([])
  const [providers, setProviders] = useState<Provider[]>([])
  const [dialogOpen, setDialogOpen] = useState(false)
  const [form, setForm] = useState<AppForm>(emptyForm)
  const [saving, setSaving] = useState(false)
  const [regenerating, setRegenerating] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<App | null>(null)
  const [docsApp, setDocsApp] = useState<App | null>(null)
  const [docsTab, setDocsTab] = useState('rainbow')
  const [sdkInfo, setSdkInfo] = useState<SdkInfo | null>(null)
  // 应用审核：后台可禁止普通用户创建应用；普通用户创建/关键修改需管理员审核
  const [canCreate, setCanCreate] = useState(true)
  const [reviewRequired, setReviewRequired] = useState(false)
  const [reviewTarget, setReviewTarget] = useState<App | null>(null)
  const [reviewAction, setReviewAction] = useState<'approve' | 'reject'>('approve')
  const [reviewNote, setReviewNote] = useState('')
  const [reviewSaving, setReviewSaving] = useState(false)

  const loadProviders = useCallback(async () => {
    try {
      const raw = isAdmin ? await providersApi.list() : await providersApi.public()
      const list = Array.isArray(raw)
        ? raw.map((r) => ({
            id: 0,
            ...r,
            enabled: true,
            main_site: true,
            sort: 0,
            client_id: '',
            client_secret: '',
            client_secret_set: false,
            config: '',
            callback_url: ''
          }))
        : (raw as { list: Provider[] }).list
      setProviders(list || [])
    } catch {
      // 忽略
    }
  }, [isAdmin])

  const load = useCallback(async () => {
    try {
      const data = await appsApi.list()
      setApps(data.list)
      setCanCreate(data.can_create !== false)
      setReviewRequired(data.review_required === true)
    } catch (err) {
      toast.error((err as Error).message)
    }
  }, [])

  useEffect(() => {
    load()
    loadProviders()
    // SDK 下载信息来自公开端点，失败不阻塞页面
    sdkApi.info().then(setSdkInfo).catch(() => undefined)
  }, [load, loadProviders])

  const providerOptions = useMemo(() => providers.map((p) => ({ name: p.name, display_name: p.display_name })), [providers])

  // 标签优先取渠道接口返回的 display_name，本地表只作为兜底：
  // 后端新增渠道时前端不会继续显示裸 name。
  const typeLabel = (name: string) => providers.find((p) => p.name === name)?.display_name || TYPE_LABELS[name] || name

  const allTypesSelected = providerOptions.length > 0 && providerOptions.every((p) => form.types.includes(p.name))
  const allTypesIndeterminate = form.types.length > 0 && !allTypesSelected

  const openCreate = () => {
    setForm(emptyForm)
    setDialogOpen(true)
  }

  const openEdit = (row: App) => {
    if (providers.length === 0) loadProviders()
    setForm({
      id: row.id,
      name: row.name,
      platforms: row.platforms && row.platforms.length > 0 ? row.platforms : [row.platform || 'web'],
      mode: row.mode,
      types: row.types || [],
      appid: row.appid,
      app_key: row.app_key,
      domains: row.domains,
      schemes: row.schemes || '',
      redirect_uris: (row.redirect_uris || []).join('\n'),
      sample_params: formatSampleParams(row.sample_params),
      cas_services: (row.cas_services || []).join('\n'),
      enable_refresh: !!row.enable_refresh,
      status: row.status,
      regenerate_key: false
    })
    setDialogOpen(true)
  }

  // 请求体：多平台 platforms 数组；platform 取首个兼容旧字段
  const buildPayload = (regenerateKey = false) => ({
    name: form.name.trim(),
    platforms: form.platforms,
    platform: form.platforms[0] || 'web',
    mode: form.mode,
    types: form.types,
    domains: form.domains,
    schemes: form.schemes,
    redirect_uris: form.redirect_uris
      .split(/\n/)
      .map((s) => s.trim())
      .filter(Boolean),
    sample_params: parseSampleParams(form.sample_params),
    cas_services: form.cas_services
      .split(/\n/)
      .map((s) => s.trim())
      .filter(Boolean),
    enable_refresh: form.enable_refresh,
    status: form.status,
    regenerate_key: regenerateKey
  })

  const onSave = async () => {
    if (!form.name.trim()) return toast.warning('请输入应用名称')
    if (form.platforms.length === 0) return toast.warning('请至少选择一个平台')
    setSaving(true)
    try {
      if (form.id) {
        const res = await appsApi.update(form.id, buildPayload())
        setForm((f) => ({ ...f, app_key: res.app_key, regenerate_key: false }))
        if ((res as { re_review?: boolean }).re_review) {
          toast.warning('涉及安全配置的修改已重新提交审核，审核通过前应用暂不可用')
        } else {
          toast.success('保存成功')
        }
      } else {
        const created = await appsApi.create(buildPayload())
        if (created.review_status === 'pending') {
          toast.warning('应用已创建，等待管理员审核通过后生效')
        } else {
          toast.success('创建成功')
        }
      }
      setDialogOpen(false)
      load()
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  // ---------- 应用审核（管理员） ----------
  const openReview = (row: App) => {
    setReviewTarget(row)
    setReviewAction(row.review_status === 'pending' ? 'approve' : 'reject')
    setReviewNote('')
    setReviewSaving(false)
  }

  const submitReview = async () => {
    if (!reviewTarget) return
    if (reviewAction === 'reject' && !reviewNote.trim()) {
      return toast.warning('驳回时请填写原因，便于申请者修改后重新提交')
    }
    setReviewSaving(true)
    try {
      await appsApi.review(reviewTarget.id, reviewAction, reviewNote.trim())
      toast.success(reviewAction === 'approve' ? '已通过审核并启用应用' : '已驳回，申请者会收到驳回原因')
      setReviewTarget(null)
      load()
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setReviewSaving(false)
    }
  }

  const onRegenerate = async () => {
    if (!form.id) return
    setRegenerating(true)
    try {
      const res = await appsApi.update(form.id, buildPayload(true))
      setForm((f) => ({ ...f, app_key: res.app_key, regenerate_key: false }))
      toast.success('AppKey 已重新生成')
      load()
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setRegenerating(false)
    }
  }

  const onDelete = async () => {
    if (!deleteTarget) return
    try {
      await appsApi.remove(deleteTarget.id)
      toast.success('删除成功')
      setDeleteTarget(null)
      load()
    } catch (err) {
      toast.error((err as Error).message)
    }
  }

  const rowById = (id?: number) => apps.find((a) => a.id === id)

  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      toast.success('已复制')
    } catch {
      toast.warning('复制失败，请手动复制')
    }
  }

  const openDocs = (row: App) => {
    setDocsApp(row)
    setDocsTab(row.mode === 'rest' ? 'rest' : row.mode === 'oauth2' ? 'oauth2' : 'rainbow')
  }

  const baseUrl = window.location.origin
  const docs = useMemo(() => {
    if (!docsApp) return null
    const type = (docsApp.types && docsApp.types[0]) || 'qq'
    const domain = (docsApp.domains || '').split(/\n/).map((s) => s.trim()).filter(Boolean)[0] || 'example.com'
    const callback = `https://${domain}/oauth/callback`
    const oauth2Callback = ((docsApp.redirect_uris || [])[0]) || callback
    // 示例地址里的接入方参数取自「接入示例参数」（应用管理中配置），未配置时回落到 defaults
    const withSamples = (defaults: Record<string, string>) =>
      Object.entries({ ...defaults, ...(docsApp.sample_params || {}) })
        .map(([k, v]) => `${k}=${encodeURIComponent(v)}`)
        .join('&')
    const scheme = (docsApp.schemes || '').split(/\n/).map((s) => s.trim()).filter(Boolean)[0] || 'myapp'
    const mobileCallbackUrl = `${scheme}://oauth/callback`
    const d: Record<string, string> = {
      type,
      callback,
      rainbowLogin: `${baseUrl}/api/connect.php?act=login&appid=${docsApp.appid}&appkey=${docsApp.app_key}&type=${type}&redirect_uri=${encodeURIComponent(callback)}`,
      rainbowReturn: `${callback}?type=${type}&code=520DD95263C1CFEA0870FBB66E******&sign=xxxxxxxx`,
      rainbowCallback: `${baseUrl}/api/connect.php?act=callback&appid=${docsApp.appid}&appkey=${docsApp.app_key}&type=${type}&code=520DD95263C1CFEA0870FBB66E******`,
      rainbowQuery: `${baseUrl}/api/connect.php?act=query&appid=${docsApp.appid}&appkey=${docsApp.app_key}&type=${type}&social_uid=AD3F5033279C8187CBCBB29235D5F827`,
      restLogin: JSON.stringify(
        { appid: docsApp.appid, appkey: docsApp.app_key, type, redirect_uri: callback },
        null,
        2
      ),
      restReturn: `${callback}?type=${type}&code=520DD95263C1CFEA0870FBB66E******&sign=xxxxxxxx`,
      restUserinfo: JSON.stringify(
        { appid: docsApp.appid, code: '520DD95263C1CFEA0870FBB66E******', type, sign: 'md5(appid&code&type&key)' },
        null,
        2
      ),
      restQuery: JSON.stringify(
        { appid: docsApp.appid, type, social_uid: 'AD3F5033279C8187CBCBB29235D5F827', sign: 'md5(...)' },
        null,
        2
      ),
      oauth2Callback,
      oauth2Authorize: `${baseUrl}/authorize?response_type=code&client_id=${docsApp.appid}&redirect_uri=${encodeURIComponent(oauth2Callback)}&scope=openid%20profile&${withSamples({ state: 'YOUR_STATE' })}`,
      oauth2Return: `${oauth2Callback}?code=520DD95263C1CFEA0870FBB66E******&${withSamples({ state: 'YOUR_STATE' })}`,
      oauth2Token: `curl -X POST ${baseUrl}/token \\
  -d "grant_type=authorization_code" \\
  -d "code=520DD95263C1CFEA0870FBB66E******" \\
  -d "client_id=${docsApp.appid}" \\
  -d "client_secret=${docsApp.app_key}" \\
  -d "redirect_uri=${encodeURIComponent(oauth2Callback)}"`,
      oauth2Userinfo: `curl ${baseUrl}/userinfo \\
  -H "Authorization: Bearer ACCESS_TOKEN"`,
      oauth2Discovery: docsApp.oidc_discovery_url || `${baseUrl}/.well-known/openid-configuration`,
      // 移动端 / PC：scheme 白名单第一项
      scheme,
      mobileCallback: `${mobileCallbackUrl}?type=${type}&code=520DD95263C1CFEA0870FBB66E******&sign=xxxxxxxx`,
      mobileRestLogin: JSON.stringify(
        { appid: docsApp.appid, appkey: docsApp.app_key, type, redirect_uri: mobileCallbackUrl },
        null,
        2
      ),
      mobileRestUserinfo: JSON.stringify(
        { appid: docsApp.appid, code: '520DD95263C1CFEA0870FBB66E******', type, sign: 'md5(appid&code&type&key)' },
        null,
        2
      ),
      deviceAuthorize: `POST ${baseUrl}/device/authorize
Content-Type: application/x-www-form-urlencoded

client_id=${docsApp.appid}&client_secret=${docsApp.app_key}&scope=openid%20profile

# 响应：
# { "device_code": "...", "user_code": "ABCD-1234",
#   "verification_uri": "${baseUrl}/device",
#   "verification_uri_complete": "${baseUrl}/device?user_code=ABCD-1234",
#   "expires_in": 900, "interval": 5 }`,
      devicePoll: `POST ${baseUrl}/token
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Adevice_code
&device_code=...&client_id=${docsApp.appid}&client_secret=${docsApp.app_key}

# 未批准: { "error": "authorization_pending" }
# 轮询过快: { "error": "slow_down" }
# 已批准: 200 { "access_token": "...", "id_token": "...", ... }`,
      deviceToken: `REST 风格端点（与标准端点共用同一套状态机）：

POST ${baseUrl}/api/v1/device/authorize   {"appid": "...", "appkey": "..."}
POST ${baseUrl}/api/v1/device/poll        {"appid": "...", "appkey": "...", "device_code": "..."}
# ok 响应携带一次性 code，用 /api/v1/oauth/userinfo 签名换取用户信息`
    }
    return d
  }, [docsApp, baseUrl])

  return (
    <div>
      <Tabs value={tab} onValueChange={setTab} className="space-y-4">
        <TabsList className="flex flex-wrap">
          <TabsTrigger value="apps">接入应用</TabsTrigger>
          <TabsTrigger value="saml">SAML 服务提供方</TabsTrigger>
          <TabsTrigger value="auth-servers">认证服务端</TabsTrigger>
        </TabsList>

        <TabsContent value="apps" className="space-y-6">
          <PageHeader
            title="应用管理"
            description="应用即接入本站点的目标站点。创建后生成 AppID 与 AppKey，供彩虹协议与 REST 接口调用。"
            actions={
              <Button onClick={openCreate} disabled={!canCreate}
                title={canCreate ? undefined : '管理员已关闭普通用户自主创建应用，请联系管理员开通'}>
                <Plus className="h-4 w-4" /> 新建应用
              </Button>
            }
          />
          {!canCreate && (
            <p className="rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
              管理员已关闭普通用户自主创建应用。如需接入，请联系管理员由其创建并分配应用。
            </p>
          )}
          {canCreate && reviewRequired && !isAdmin && (
            <p className="rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
              普通用户创建的应用需管理员审核通过后才会生效；审核结果将以邮件通知（若站点已配置 SMTP）。
            </p>
          )}

          <div className="overflow-hidden rounded-md border border-border bg-card">
        <Table className="min-w-[900px]">
          <TableHeader>
            <TableRow>
              <TableHead className="w-14">ID</TableHead>
              <TableHead>名称</TableHead>
              {isAdmin && <TableHead className="w-28">创建人</TableHead>}
              <TableHead className="w-32">平台</TableHead>
              <TableHead className="w-28">模式</TableHead>
              <TableHead>AppID</TableHead>
              <TableHead>AppKey</TableHead>
              <TableHead>登录类型</TableHead>
              <TableHead className="w-16">状态</TableHead>
              <TableHead className="w-24">审核</TableHead>
              <TableHead className="w-44 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {apps.length === 0 && (
              <TableRow>
                <TableCell colSpan={isAdmin ? 11 : 10} className="h-24 text-center text-sm text-muted-foreground">
                  暂无应用，点击右上角「新建应用」开始接入。
                </TableCell>
              </TableRow>
            )}
            {apps.map((app) => (
              <TableRow key={app.id}>
                <TableCell className="text-muted-foreground">{app.id}</TableCell>
                <TableCell className="font-medium">{app.name}</TableCell>
                {isAdmin && (
                  <TableCell className="text-muted-foreground">
                    <span title={app.owner_id ? `#${app.owner_id}` : undefined}>
                      {app.owner_name || (app.owner_id ? `#${app.owner_id}` : '-')}
                    </span>
                  </TableCell>
                )}
                <TableCell>
                  <div className="flex flex-wrap gap-1">
                    {(app.platforms && app.platforms.length > 0 ? app.platforms : [app.platform].filter(Boolean)).map((p) => (
                      <Badge key={p} variant="outline" className="font-normal">
                        {platformLabel(p)}
                      </Badge>
                    ))}
                  </div>
                </TableCell>
                <TableCell>
                  <Badge variant={MODE_LABELS[app.mode]?.variant || 'outline'}>{MODE_LABELS[app.mode]?.label || app.mode}</Badge>
                </TableCell>
                <TableCell>
                  <button onClick={() => copy(app.appid)} className="font-mono text-xs text-muted-foreground transition-colors duration-150 hover:text-foreground" title="点击复制">
                    {app.appid}
                  </button>
                </TableCell>
                <TableCell>
                  <button onClick={() => copy(app.app_key)} className="font-mono text-xs text-muted-foreground transition-colors duration-150 hover:text-foreground" title="点击复制">
                    {app.app_key.slice(0, 12)}…
                  </button>
                </TableCell>
                <TableCell>
                  <div className="flex flex-wrap gap-1">
                    {(app.types || []).slice(0, 4).map((t) => (
                      <Badge key={t} variant="secondary" className="font-normal">
                        {typeLabel(t)}
                      </Badge>
                    ))}
                    {(app.types || []).length > 4 && (
                      <Badge variant="outline" className="font-normal">
                        +{(app.types || []).length - 4}
                      </Badge>
                    )}
                    {(app.types || []).length === 0 && <span className="text-xs text-muted-foreground">未选择</span>}
                  </div>
                </TableCell>
                <TableCell>
                  <StatusBadge status={app.status === 1 ? 'success' : 'muted'}>{app.status === 1 ? '启用' : '禁用'}</StatusBadge>
                </TableCell>
                <TableCell>
                  {app.review_status === 'pending' && (
                    <StatusBadge status="warning">待审核</StatusBadge>
                  )}
                  {app.review_status === 'rejected' && (
                    <span title={app.review_note ? `驳回原因：${app.review_note}` : undefined}>
                      <StatusBadge status="danger">已驳回</StatusBadge>
                    </span>
                  )}
                  {(app.review_status === 'approved' || !app.review_status) && (
                    <span className="text-xs text-muted-foreground">已通过</span>
                  )}
                </TableCell>
                <TableCell className="text-right">
                  <div className="flex justify-end gap-1">
                    {isAdmin && app.review_status === 'pending' && (
                      <Button variant="ghost" size="sm" className="text-amber-600 hover:text-amber-700" onClick={() => openReview(app)}>
                        审核
                      </Button>
                    )}
                    {isAdmin && app.review_status === 'rejected' && (
                      <Button variant="ghost" size="sm" onClick={() => openReview(app)}>
                        复审
                      </Button>
                    )}
                    <Button variant="ghost" size="sm" onClick={() => openDocs(app)}>
                      接入文档
                    </Button>
                    <Button variant="ghost" size="sm" onClick={() => openEdit(app)}>
                      编辑
                    </Button>
                    <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={() => setDeleteTarget(app)}>
                      删除
                    </Button>
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>

      {/* 多端 SDK 下载（数据源：/api/v1/sdk/info） */}
      {sdkInfo && (
        <div className="mt-6 overflow-hidden rounded-md border border-border bg-card">
          <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
            <h3 className="text-sm font-medium">多端接入 SDK</h3>
            <Badge variant="secondary" className="font-mono">v{sdkInfo.version}</Badge>
            <span className="text-xs text-muted-foreground">
              Kotlin Multiplatform 共享核心，iOS / Android / HarmonyOS 三端同源
            </span>
          </div>
          <div className="grid gap-px bg-border sm:grid-cols-3">
            {(
              [
                ['android', sdkInfo.platforms.android],
                ['ios', sdkInfo.platforms.ios],
                ['harmonyos', sdkInfo.platforms.harmonyos]
              ] as const
            ).map(([key, p]) => (
              <div key={key} className="space-y-2 bg-card p-4">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-sm font-medium">{p.label.split('，')[0]}</span>
                  {p.download_url && (
                    <Button variant="outline" size="sm" asChild>
                      <a href={p.download_url} download>
                        下载 AAR
                      </a>
                    </Button>
                  )}
                </div>
                <p className="font-mono text-xs text-muted-foreground">{p.package_name}</p>
                {p.gradle_line && (
                  <CodeBlock code={p.gradle_line} />
                )}
                {p.ohpm_line && (
                  <CodeBlock code={p.ohpm_line} />
                )}
                {p.spm_url && (
                  <p className="break-all text-xs text-muted-foreground">
                    SPM：<button onClick={() => copy(p.spm_url!)} className="font-mono underline-offset-2 hover:underline" title="点击复制">{p.spm_url}</button>（path: {p.spm_path}）
                  </p>
                )}
                <p className="text-xs text-muted-foreground">
                  平台便利层与 Demo：{p.source}
                </p>
              </div>
            ))}
          </div>
          <div className="border-t border-border px-4 py-2 text-xs text-muted-foreground">
            接入文档见「服务文档 → SDK 接入」，协议规范见仓库 sdk/README.md；Maven 仓库：{sdkInfo.repo}
          </div>
        </div>
      )}

        </TabsContent>

        <TabsContent value="saml">
          <SamlSPs embedded />
        </TabsContent>

        <TabsContent value="auth-servers">
          <AuthServers />
        </TabsContent>
      </Tabs>

      {/* 创建/编辑弹窗：宽度分档（手机近全宽 / 平板 3xl / 桌面 4xl），基础配置常显，回调白名单 / scheme / 示例参数收进「高级参数」折叠区（内部大屏两栏） */}
      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="max-h-[92dvh] w-[calc(100%-1.5rem)] max-w-3xl overflow-y-auto sm:max-w-3xl lg:max-w-4xl">
          <DialogHeader>
            <DialogTitle>{form.id ? '编辑应用' : '新建应用'}</DialogTitle>
            <DialogDescription>基础信息与登录配置。回调白名单、Scheme 等进阶配置在「高级参数」中。</DialogDescription>
          </DialogHeader>

          <div className="grid gap-4">
            <div className="grid items-end gap-3 sm:grid-cols-[1fr_auto]">
              <div className="space-y-1.5">
                <Label>名称 *</Label>
                <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="目标站点名称" />
              </div>
              <div className="flex items-center gap-2 pb-0.5">
                <Label>状态</Label>
                <span className="text-sm text-muted-foreground">{form.status === 1 ? '启用' : '禁用'}</span>
                <Switch checked={form.status === 1} onCheckedChange={(v) => setForm({ ...form, status: v ? 1 : 0 })} />
              </div>
            </div>

            <div className="grid gap-x-4 gap-y-4 sm:grid-cols-2">
              <div className="space-y-2">
                <Label>服务平台（可多选）</Label>
                <div className="flex flex-wrap gap-x-4 gap-y-2 rounded-md border border-border px-3 py-2.5">
                  {PLATFORMS.map((p) => (
                    <label key={p.value} className="flex cursor-pointer items-center gap-2 text-sm">
                      <Checkbox
                        checked={form.platforms.includes(p.value)}
                        onCheckedChange={(checked) =>
                          setForm({
                            ...form,
                            platforms: checked
                              ? [...form.platforms, p.value]
                              : form.platforms.filter((x) => x !== p.value)
                          })
                        }
                      />
                      {p.label}
                    </label>
                  ))}
                </div>
              </div>
              <div className="space-y-2">
                <Label>接入模式</Label>
                <div className="flex flex-wrap gap-2">
                  {(['compat', 'rainbow', 'rest', 'oauth2'] as const).map((m) => (
                    <button
                      key={m}
                      type="button"
                      onClick={() => setForm({ ...form, mode: m })}
                      className={`rounded-md border px-3 py-1.5 text-sm transition-colors duration-150 ${
                        form.mode === m
                          ? 'border-foreground bg-foreground text-background'
                          : 'border-border text-muted-foreground hover:border-foreground/40 hover:text-foreground'
                      }`}
                    >
                      {MODE_LABELS[m].label}
                    </button>
                  ))}
                </div>
                {form.mode === 'rainbow' && !form.platforms.includes('web') && (
                  <p className="text-xs text-destructive">彩虹协议仅支持 Web，移动端 / PC 请选 rest 或 oauth2。</p>
                )}
              </div>
            </div>
            <p className="-mt-2 text-xs text-muted-foreground">
              一个应用可服务多个平台（彩虹协议仅限 Web）；兼容模式同时开放彩虹、REST 与 OAuth2/OIDC 协议。
            </p>

            <div className="space-y-2">
              <Label>登录类型</Label>
              <div className="flex flex-wrap gap-x-5 gap-y-2 rounded-md border border-border px-3 py-2.5">
                <label className="flex items-center gap-2 text-sm text-muted-foreground">
                  <input
                    type="checkbox"
                    className="h-4 w-4 accent-foreground"
                    checked={allTypesSelected}
                    ref={(el) => {
                      if (el) el.indeterminate = allTypesIndeterminate
                    }}
                    onChange={(e) =>
                      setForm({ ...form, types: e.target.checked ? providerOptions.map((p) => p.name) : [] })
                    }
                  />
                  全选
                </label>
                {providerOptions.length === 0 && <span className="text-sm text-muted-foreground">暂无可选登录渠道</span>}
                {providerOptions.map((p) => (
                  <label key={p.name} className="flex cursor-pointer items-center gap-2 text-sm">
                    <Checkbox
                      checked={form.types.includes(p.name)}
                      onCheckedChange={(checked) =>
                        setForm({
                          ...form,
                          types: checked
                            ? [...form.types, p.name]
                            : form.types.filter((t) => t !== p.name)
                        })
                      }
                    />
                    {p.display_name}
                  </label>
                ))}
              </div>
            </div>

            {form.id ? (
              <div className="space-y-2">
                <Separator />
                <div className="grid gap-3 sm:grid-cols-2">
                  <div className="space-y-1.5">
                    <Label>AppID</Label>
                    <div className="flex gap-2">
                      <Input value={form.appid} readOnly className="font-mono text-xs" />
                      <Button variant="outline" onClick={() => copy(form.appid)}>
                        复制
                      </Button>
                    </div>
                  </div>
                  <div className="space-y-1.5">
                    <Label>AppKey</Label>
                    <div className="flex gap-2">
                      <Input value={form.app_key} readOnly className="font-mono text-xs" />
                      <Button variant="outline" onClick={() => copy(form.app_key)}>
                        复制
                      </Button>
                      <Button variant="outline" onClick={onRegenerate} disabled={regenerating}>
                        {regenerating ? '生成中…' : '重新生成'}
                      </Button>
                    </div>
                  </div>
                </div>
                <p className="text-xs text-muted-foreground">重新生成后旧 AppKey 立即失效，请同步更新目标站点配置。</p>
              </div>
            ) : (
              <Alert variant="info">
                <AlertTitle>凭证信息</AlertTitle>
                <AlertDescription>保存后系统将自动生成 AppID 与 AppKey，自动生成且不可自定义。</AlertDescription>
              </Alert>
            )}

            {/* 高级参数：进阶回调 / 文档示例配置，默认收起 */}
            <details className="group rounded-md border border-border" open={false}>
              <summary className="flex cursor-pointer select-none items-center justify-between px-3 py-2.5 text-sm font-medium [&::-webkit-details-marker]:hidden">
                <span>高级参数</span>
                <span className="text-xs font-normal text-muted-foreground group-open:hidden">回调白名单 / Scheme / 示例参数</span>
              </summary>
              <div className="grid gap-x-4 gap-y-3 border-t border-border px-3 pb-3 pt-3 lg:grid-cols-2">
                <div className="space-y-1.5 lg:col-span-2">
                  <Label>回调白名单域名</Label>
                  <Textarea
                    value={form.domains}
                    onChange={(e) => setForm({ ...form, domains: e.target.value })}
                    rows={3}
                    placeholder={'example.com\nwww.example.com'}
                  />
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    每个域名一行（可含子域名）。redirect_uri 的域名等于白名单域名或其子域名时允许回跳，区分子域名（彩虹/REST 协议使用）。
                  </p>
                </div>

                {form.platforms.some((p) => p !== 'web') && (
                  <div className="space-y-1.5">
                    <Label>自定义 Scheme</Label>
                    <Textarea
                      value={form.schemes}
                      onChange={(e) => setForm({ ...form, schemes: e.target.value })}
                      rows={2}
                      placeholder={'myapp\ncom.example.app'}
                    />
                    <p className="text-xs leading-relaxed text-muted-foreground">
                      每行一个 scheme（不含 ://，字母开头）。登录完成后服务端 302 到
                      <code className="mx-1">{`scheme://oauth/callback?type=...&code=...`}</code>
                      唤起 App，App 从回跳 URL 中取 code 换取用户信息。iOS / Android / HarmonyOS / PC 必填，PC 设备码登录可留空。
                    </p>
                  </div>
                )}

                <div className="space-y-1.5">
                  <Label>CAS service 白名单</Label>
                  <Textarea
                    value={form.cas_services}
                    onChange={(e) => setForm({ ...form, cas_services: e.target.value })}
                    rows={2}
                    placeholder={'https://app.example.com/cas/callback'}
                  />
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    每行一个完整 service 地址（逐字节精确匹配）。配置后该应用可作为 CAS 客户端接入：
                    <code className="mx-1">/cas/login?service=…</code>签发 ST（30 秒一次性），支持 CAS 1.0 / 2.0 / 3.0 校验与 Single Sign-Out；留空则该应用不参与 CAS 协议。
                  </p>
                </div>

                <div className="space-y-1.5 lg:col-span-2">
                  <Label>OAuth2/OIDC 回调地址</Label>
                  <Textarea
                    value={form.redirect_uris}
                    onChange={(e) => setForm({ ...form, redirect_uris: e.target.value })}
                    rows={3}
                    placeholder={form.platforms.some((p) => p !== 'web') ? 'https://example.com/oauth/callback\nmyapp://oauth/callback' : 'https://example.com/oauth/callback'}
                  />
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    每行一个完整回调地址（按 scheme+host+path 匹配，忽略 query，故接入方在回跳地址上追加动态参数也能通过）。接入标准 OAuth2 / OIDC（authorization code flow）时必填；移动端 / PC 可填已登记 scheme 的
                    <code className="mx-1">scheme://</code>地址（此时必须使用 PKCE）。
                  </p>
                </div>

                <div className="space-y-1.5">
                  <Label>接入示例参数</Label>
                  <Textarea
                    value={form.sample_params}
                    onChange={(e) => setForm({ ...form, sample_params: e.target.value })}
                    rows={2}
                    placeholder={'state=YOUR_STATE\napp_id=FT20260923XWAIGM'}
                  />
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    每行一个 <code>key=value</code>。接入方自带的参数样例（如 WPS SSO 的 app_id / oauth_state / state），仅用于生成接入文档中的示例地址，不参与任何校验。留空则用默认示例值。
                  </p>
                </div>

                <div className="space-y-1.5">
                  <Label>OIDC Discovery URL（自动发现）</Label>
                  <div className="flex gap-2">
                    <Input
                      value={form.id ? (rowById(form.id)?.oidc_discovery_url || '') : ''}
                      readOnly
                      className="font-mono text-xs"
                      placeholder="保存后自动生成"
                    />
                    <Button
                      variant="outline"
                      onClick={() => rowById(form.id)?.oidc_discovery_url && copy(rowById(form.id)!.oidc_discovery_url)}
                    >
                      复制
                    </Button>
                  </div>
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    供 oidc-client / Keycloak 等 SDK 配置（issuer 地址即本站 HOST）。
                  </p>
                </div>

                <div className="flex items-center justify-between lg:col-span-2">
                  <Label>签发刷新令牌</Label>
                  <div className="flex items-center gap-2">
                    <span className="text-sm text-muted-foreground">
                      {form.enable_refresh ? '允许 refresh_token 轮换' : '不签发 refresh_token'}
                    </span>
                    <Switch
                      checked={form.enable_refresh}
                      onCheckedChange={(v) => setForm({ ...form, enable_refresh: v })}
                    />
                  </div>
                </div>
              </div>
            </details>
          </div>

          <DialogFooter>
            <Button variant="outline" onClick={() => setDialogOpen(false)}>
              取消
            </Button>
            <Button onClick={onSave} disabled={saving}>
              {saving ? '保存中…' : '保存'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 接入文档弹窗 */}
      <Dialog open={!!docsApp} onOpenChange={(open) => !open && setDocsApp(null)}>
        <DialogContent className="max-h-[92dvh] w-[calc(100%-1.5rem)] max-w-3xl overflow-y-auto sm:max-w-3xl lg:max-w-4xl">
          <DialogHeader>
            <DialogTitle>接入文档 · {docsApp?.name}</DialogTitle>
            <DialogDescription>以下示例中的 appid / appkey 请在应用中复制替换，签名规则见「签名规则」。</DialogDescription>
          </DialogHeader>
          {docs && (
            <div className="mb-3 flex flex-wrap items-center gap-2">
              <span className="text-sm text-muted-foreground">已开通登录方式：</span>
              {(docsApp?.types || []).map((t) => (
                <Badge key={t} variant="secondary" className="font-normal">
                  {TYPE_LABELS[t] || t}
                </Badge>
              ))}
              {(docsApp?.types || []).length === 0 && <span className="text-sm text-muted-foreground">未选择或未配置</span>}
            </div>
          )}
          <Tabs value={docsTab} onValueChange={setDocsTab}>
            <TabsList>
              <TabsTrigger value="rainbow">彩虹聚合协议</TabsTrigger>
              <TabsTrigger value="rest">REST 接口</TabsTrigger>
              <TabsTrigger value="oauth2">OAuth2/OIDC</TabsTrigger>
              <TabsTrigger value="mobile">移动端 / PC SDK</TabsTrigger>
              <TabsTrigger value="sign">签名规则</TabsTrigger>
            </TabsList>
            {docs && (
              <>
                <TabsContent value="rainbow" className="space-y-4">
                  <div className="space-y-1">
                    <p className="text-sm font-medium">1. 获取跳转登录地址</p>
                    <CodeBlock code={docs.rainbowLogin} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">2. 用户登录后回跳（GET）</p>
                    <CodeBlock code={docs.rainbowReturn} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">3. 用 code 换取用户信息</p>
                    <CodeBlock code={docs.rainbowCallback} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">4. 按第三方 UID 查询用户（可选）</p>
                    <CodeBlock code={docs.rainbowQuery} />
                  </div>
                </TabsContent>
                <TabsContent value="rest" className="space-y-4">
                  <div className="space-y-1">
                    <p className="text-sm font-medium">1. 获取跳转登录地址</p>
                    <CodeBlock code={`POST ${baseUrl}/api/v1/oauth/login
Content-Type: application/json

${docs.restLogin}`} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">2. 用户登录后回跳（GET）</p>
                    <CodeBlock code={docs.restReturn} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">3. 用 code 换取用户信息（服务端签名）</p>
                    <CodeBlock code={`POST ${baseUrl}/api/v1/oauth/userinfo
Content-Type: application/json

${docs.restUserinfo}`} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">4. 按第三方 UID 查询用户（可选）</p>
                    <CodeBlock code={`POST ${baseUrl}/api/v1/oauth/query
Content-Type: application/json

${docs.restQuery}`} />
                  </div>
                </TabsContent>
                <TabsContent value="oauth2" className="space-y-4">
                  <div className="space-y-1">
                    <p className="text-sm font-medium">0. OIDC Discovery（可选，主流 SDK 自动发现）</p>
                    <CodeBlock code={docs.oauth2Discovery} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">1. 发起授权（浏览器跳转，appid 即 client_id、appkey 即 client_secret）</p>
                    <CodeBlock code={docs.oauth2Authorize} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">2. 用户授权后 302 回跳（GET）</p>
                    <CodeBlock code={docs.oauth2Return} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">3. 用 code 换取令牌（access_token / refresh_token / id_token）</p>
                    <CodeBlock code={docs.oauth2Token} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">4. 获取用户信息（Bearer access_token）</p>
                    <CodeBlock code={docs.oauth2Userinfo} />
                  </div>
                  <p className="text-sm text-muted-foreground">
                    支持 PKCE（code_challenge + code_challenge_method=S256）、refresh_token 轮换与 RS256 签名的 id_token（公钥见 /jwks）。兼容旧前缀 /api/oauth2/* 别名。
                  </p>
                </TabsContent>
                <TabsContent value="mobile" className="space-y-4">
                  {sdkInfo && (
                    <div className="rounded-md border border-border bg-muted/30 p-3 text-xs leading-relaxed text-muted-foreground">
                      官方 SDK v{sdkInfo.version}（KMP 共享核心三端同源）：Android
                      <code className="mx-1 font-mono text-foreground">{sdkInfo.platforms.android.gradle_line || ''}</code>
                      ｜iOS SPM：{sdkInfo.platforms.ios.spm_url}（path: {sdkInfo.platforms.ios.spm_path}）｜HarmonyOS
                      <code className="mx-1 font-mono text-foreground">{sdkInfo.platforms.harmonyos.ohpm_line || ''}</code>
                      ；下载与应用管理页「多端接入 SDK」卡片见 {sdkInfo.repo}
                    </div>
                  )}
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    iOS / Android / HarmonyOS / PC 接入请配合官方 SDK（仓库
                    <code className="mx-1">sdk/</code>
                    目录提供三平台原生 SDK 与 Demo）。移动端推荐 OAuth2 + PKCE（无需在客户端内嵌 AppKey）；REST 签名模式作为兼容路径；PC 端使用设备码登录。
                  </p>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">方式一 · OAuth2 + PKCE（推荐，公共客户端免密）</p>
                    <CodeBlock code={`1. SDK 生成 code_verifier 与 S256 code_challenge
2. 打开系统浏览器授权：
${baseUrl}/authorize?response_type=code&client_id=${docsApp?.appid || 'YOUR_APPID'}&redirect_uri=${encodeURIComponent(docs.scheme + '://oauth/callback')}&scope=openid%20profile&code_challenge=...&code_challenge_method=S256&state=...
3. 登录完成后服务端 302 到 scheme，App 捕获回跳取 code：
${docs.scheme}://oauth/callback?code=520DD95263C1CFEA0870FBB66E******&state=...
4. 免 client_secret 兑换令牌（携带 code_verifier）：
POST ${baseUrl}/token  grant_type=authorization_code&code=...&code_verifier=...&client_id=${docsApp?.appid || 'YOUR_APPID'}&redirect_uri=${encodeURIComponent(docs.scheme + '://oauth/callback')}
5. GET ${baseUrl}/userinfo  Authorization: Bearer ACCESS_TOKEN`} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">方式二 · REST 签名（兼容彩虹生态，AppKey 内嵌）</p>
                    <CodeBlock code={`1. 获取跳转登录地址：
POST ${baseUrl}/api/v1/oauth/login

${docs.mobileRestLogin}
2. 打开登录地址 → 用户完成登录 → 302 回 scheme，取 type / code：
${docs.mobileCallback}
3. 用 code 签名换取用户信息：
POST ${baseUrl}/api/v1/oauth/userinfo

${docs.mobileRestUserinfo}`} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">方式三 · PC 设备码登录（RFC 8628）</p>
                    <CodeBlock code={docs.deviceAuthorize} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">设备轮询令牌</p>
                    <CodeBlock code={docs.devicePoll} />
                  </div>
                  <div className="space-y-1">
                    <p className="text-sm font-medium">REST 风格设备码端点（可选）</p>
                    <CodeBlock code={docs.deviceToken} />
                  </div>
                </TabsContent>
                <TabsContent value="sign" className="space-y-3">
                  <p className="text-sm text-muted-foreground">REST 接口的 userinfo / query 使用服务端签名校验：</p>
                  <CodeBlock
                    code={`1. 除 sign 外的所有参数按 key 升序排列
2. 拼接为 k1=v1&k2=v2
3. 末尾拼接 &key=AppKey
4. sign = md5(上述字符串)

示例（AppKey 为 abc123）：
sign = md5("appid=xxxx&code=yyyy&type=qq&key=abc123")`}
                  />
                  <p className="text-sm text-muted-foreground">彩虹协议则直接传 appid + appkey 参数鉴权。</p>
                </TabsContent>
              </>
            )}
          </Tabs>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={`确定删除应用「${deleteTarget?.name}」吗？`}
        description="删除后该应用的 AppID / AppKey 将立即失效，目标站点将无法继续使用本平台登录。"
        confirmText="删除"
        destructive
        onConfirm={onDelete}
      />

      {/* 管理员审核弹窗：通过 / 驳回（驳回必须填写原因） */}
      <Dialog open={!!reviewTarget} onOpenChange={(open) => !open && setReviewTarget(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>应用审核</DialogTitle>
            <DialogDescription>
              {reviewTarget?.name}（AppID {reviewTarget?.appid}）
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="flex gap-2">
              <Button
                variant={reviewAction === 'approve' ? 'default' : 'outline'}
                size="sm"
                className="flex-1"
                onClick={() => setReviewAction('approve')}
              >
                通过审核
              </Button>
              <Button
                variant={reviewAction === 'reject' ? 'default' : 'outline'}
                size="sm"
                className="flex-1"
                onClick={() => setReviewAction('reject')}
              >
                驳回
              </Button>
            </div>
            <div className="space-y-1.5">
              <label className="text-sm font-medium">
                {reviewAction === 'approve' ? '备注（可选）' : '驳回原因（必填）'}
              </label>
              <Textarea
                value={reviewNote}
                onChange={(e) => setReviewNote(e.target.value)}
                rows={3}
                placeholder={
                  reviewAction === 'approve'
                    ? '可留空，仅作审核备注'
                    : '例如：回调域名与备案信息不符，请修正后重新提交'
                }
              />
            </div>
            <p className="text-xs text-muted-foreground">
              {reviewAction === 'approve'
                ? '通过后应用立即启用，申请者将收到审核结果通知。'
                : '驳回后应用保持禁用，申请者修改后重新提交将再次进入待审核。'}
            </p>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setReviewTarget(null)}>
              取消
            </Button>
            <Button onClick={submitReview} disabled={reviewSaving}>
              {reviewSaving ? '提交中…' : reviewAction === 'approve' ? '确认通过' : '确认驳回'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
