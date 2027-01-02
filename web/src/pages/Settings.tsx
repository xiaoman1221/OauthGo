import { useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { toast } from 'sonner'
import { Search } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Badge } from '@/components/ui/badge'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@/components/ui/select'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ConfirmDialog } from '@/components/ui/confirm'
import { settingsApi, type SettingDef } from '@/lib/api'
import { useAvatarStore } from '@/store/avatar'

// ---------- 分类规划：前端按 key 归类（后端 group 仅作存储分组），未映射项进「其他」兜底 ----------
interface TabDef {
  id: string
  label: string
  desc?: string
  keys?: string[]
}

const TABS: TabDef[] = [
  {
    id: 'basic',
    label: '基本信息',
    desc: '站点名称、地址与 Logo，展示在登录页、邮件与 OIDC Discovery 中',
    keys: ['site_name', 'site_url', 'site_logo', 'site_desc']
  },
  {
    id: 'account',
    label: '注册与用户',
    desc: '注册策略与普通用户的应用权限',
    keys: [
      'register_enabled',
      'register_email_verify',
      'default_role',
      'user_max_apps',
      'user_app_create_enabled',
      'user_app_review_required'
    ]
  },
  {
    id: 'login',
    label: '登录页',
    desc: '登录页背景样式',
    keys: ['login_bg_mode', 'login_bg_color', 'login_bg_image_url']
  },
  {
    id: 'security',
    label: '安全策略',
    desc: '密码强度、验证码与日志保留',
    keys: ['password_min_length', 'code_length', 'code_expire_minutes', 'audit_log_retention_days']
  },
  {
    id: 'keys',
    label: '密钥与证书',
    desc: '平台签名密钥与证书；留空则首次使用时自动生成',
    keys: ['jwt_secret_key', 'oauth_jwt_private_key', 'saml_cert', 'saml_key']
  },
  {
    id: 'authserver',
    label: '认证服务端',
    desc: '对外 LDAP 目录服务'
  },
  {
    id: 'mail',
    label: '邮件',
    desc: 'SMTP 发信与邮件模板',
    keys: [
      'smtp_enabled',
      'smtp_host',
      'smtp_port',
      'smtp_username',
      'smtp_password',
      'smtp_from',
      'smtp_from_name',
      'smtp_tls',
      'email_template_register',
      'email_template_reset',
      'email_template_bind',
      'email_template_welcome'
    ]
  },
  {
    id: 'sms',
    label: '短信',
    desc: '短信服务商与凭据',
    keys: [
      'sms_provider',
      'sms_access_key_id',
      'sms_access_key_secret',
      'sms_region_id',
      'sms_sign_name',
      'sms_aliyun_template_code',
      'sms_tencent_sdk_app_id',
      'sms_tencent_template_id',
      'smsbao_username',
      'smsbao_password'
    ]
  },
  {
    id: 'avatar',
    label: '头像',
    desc: '头像来源与 Gravatar 镜像',
    keys: ['avatar_source', 'gravatar_mirror_enabled', 'gravatar_mirror']
  },
  {
    id: 'proxy',
    label: '代理',
    desc: '境外渠道（Google / GitHub 等）访问代理，需同时在渠道中开启「使用代理」',
    keys: ['proxy_enabled', 'proxy_addr', 'proxy_username', 'proxy_password']
  }
]

// key → tab 映射
const KEY_TAB: Record<string, string> = {}
TABS.forEach((t) => (t.keys || []).forEach((k) => (KEY_TAB[k] = t.id)))

// LDAP 服务端配置已移至「应用管理 → 认证服务端」页统一管理，设置页仅保留引导；
// 这三个 key 也不参与设置页保存，避免两处修改互相覆盖。
const MANAGED_ELSEWHERE = ['ldap_server_enabled', 'ldap_server_port', 'ldap_server_base_dn']

const BOOL_KEYS = [
  'register_enabled',
  'register_email_verify',
  'smtp_enabled',
  'smtp_tls',
  'proxy_enabled',
  'gravatar_mirror_enabled',
  'user_app_create_enabled',
  'user_app_review_required'
]

const SMS_PROVIDERS = [
  { value: 'none', label: '未启用' },
  { value: 'aliyun', label: '阿里云短信' },
  { value: 'tencent', label: '腾讯云短信' },
  { value: 'smsbao', label: '短信宝' }
]

const SMS_PROVIDER_FIELDS: Record<string, string[]> = {
  none: [],
  aliyun: ['sms_access_key_id', 'sms_access_key_secret', 'sms_region_id', 'sms_sign_name', 'sms_aliyun_template_code'],
  tencent: ['sms_access_key_id', 'sms_access_key_secret', 'sms_region_id', 'sms_sign_name', 'sms_tencent_sdk_app_id', 'sms_tencent_template_id'],
  smsbao: ['smsbao_username', 'smsbao_password', 'sms_sign_name']
}

const MAIL_SERVER_KEYS = ['smtp_enabled', 'smtp_host', 'smtp_port', 'smtp_username', 'smtp_password', 'smtp_from', 'smtp_from_name', 'smtp_tls']

export default function Settings() {
  const navigate = useNavigate()
  const [groups, setGroups] = useState<Record<string, SettingDef[]>>({})
  const [values, setValues] = useState<Record<string, string>>({})
  const [activeTab, setActiveTab] = useState('basic')
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [testEmail, setTestEmail] = useState('')
  const [testPhone, setTestPhone] = useState('')
  const [query, setQuery] = useState('')
  // SAML 证书轮换
  const [rotateOpen, setRotateOpen] = useState(false)
  const [rotating, setRotating] = useState(false)

  useEffect(() => {
    settingsApi
      .list()
      .then((data) => {
        setGroups(data.groups || {})
        const v: Record<string, string> = {}
        Object.values(data.groups || {}).forEach((items) => {
          items.forEach((item) => {
            v[item.key] = item.value
          })
        })
        setValues(v)
      })
      .catch((err) => toast.error((err as Error).message))
  }, [])

  const set = (key: string, value: string) => setValues((v) => ({ ...v, [key]: value }))

  // 全量设置项（保持后端顺序）
  const allItems = useMemo(() => {
    const seen = new Set<string>()
    const out: SettingDef[] = []
    Object.values(groups).forEach((items) => {
      items.forEach((item) => {
        if (MANAGED_ELSEWHERE.includes(item.key) || seen.has(item.key)) return
        seen.add(item.key)
        out.push(item)
      })
    })
    return out
  }, [groups])

  // 未映射到任何分类的设置项 → 「其他」兜底 Tab（保证后端新增项不会漏显）
  const otherItems = useMemo(
    () => allItems.filter((item) => !KEY_TAB[item.key]),
    [allItems]
  )

  const tabs = useMemo(() => {
    if (otherItems.length > 0) {
      return [...TABS, { id: 'other', label: '其他', desc: '未归类的设置项', keys: otherItems.map((i) => i.key) }]
    }
    return TABS
  }, [otherItems])

  const tabItems = (tabId: string) => allItems.filter((item) => KEY_TAB[item.key] === tabId)

  const smsProvider = values.sms_provider || 'none'

  const smsItems = useMemo(() => {
    const visible = SMS_PROVIDER_FIELDS[smsProvider] || []
    return tabItems('sms').filter((item) => item.key === 'sms_provider' || visible.includes(item.key))
  }, [allItems, smsProvider])

  // 搜索：跨分类按名称 / key 过滤
  const searchResults = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return []
    return allItems
      .filter((item) => item.description.toLowerCase().includes(q) || item.key.toLowerCase().includes(q))
      .map((item) => ({ item, tab: KEY_TAB[item.key] || 'other' }))
  }, [allItems, query])

  const isSwitch = (key: string) => BOOL_KEYS.includes(key)

  const onSave = async () => {
    setSaving(true)
    try {
      const payload = allItems
        .filter((item) => values[item.key] !== '********')
        .map((item) => ({ key: item.key, value: values[item.key] || '' }))
      await settingsApi.update(payload)
      // 头像设置可能已变更，刷新头像配置（侧边栏/列表头像即时生效）
      await useAvatarStore.getState().load().catch(() => {})
      toast.success('保存成功')
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  const onTestSMTP = async () => {
    if (!testEmail.trim()) return toast.warning('请先输入收件邮箱')
    setTesting(true)
    try {
      await settingsApi.testSMTP(testEmail.trim())
      toast.success('测试邮件已发送')
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setTesting(false)
    }
  }

  const onTestSMS = async () => {
    if (!testPhone.trim()) return toast.warning('请先输入收件手机号')
    setTesting(true)
    try {
      await settingsApi.testSMS(testPhone.trim())
      toast.success('测试短信已发送')
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setTesting(false)
    }
  }

  const bgMode = values.login_bg_mode || 'color'

  // SAML 证书：下载当前 PEM / 轮换（后端重新生成密钥对）
  const downloadSAMLCert = () => {
    const pem = values.saml_cert || ''
    if (!pem) return toast.warning('暂无证书')
    const blob = new Blob([pem], { type: 'application/x-pem-file' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = 'oauthgo-saml-cert.pem'
    a.click()
    URL.revokeObjectURL(url)
    toast.success('证书已下载')
  }

  const onRotateSAMLCert = async () => {
    setRotating(true)
    try {
      const info = await settingsApi.samlCertRotate()
      set('saml_cert', info.certificate || '')
      setRotateOpen(false)
      toast.success('SAML 证书已轮换，请同步更新各 SP 的证书配置')
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setRotating(false)
    }
  }

  // 单个设置项的输入控件
  const renderControl = (item: SettingDef) => {
    if (item.key === 'site_desc') {
      return <Textarea rows={3} value={values[item.key] || ''} onChange={(e) => set(item.key, e.target.value)} />
    }
    if (item.key === 'saml_cert') {
      return (
        <div className="space-y-2">
          <Textarea
            rows={5}
            className="font-mono text-xs"
            value={values[item.key] || ''}
            onChange={(e) => set(item.key, e.target.value)}
            placeholder="-----BEGIN CERTIFICATE-----"
          />
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" onClick={downloadSAMLCert} disabled={!values.saml_cert}>
              下载证书
            </Button>
            <Button variant="outline" size="sm" onClick={() => setRotateOpen(true)}>
              轮换证书
            </Button>
          </div>
          <p className="text-xs text-muted-foreground">
            证书用于签发 SAML 断言；轮换后新断言改用新密钥，各 SP 需同步更新本平台证书（metadata）。
          </p>
        </div>
      )
    }
    if (item.key === 'avatar_source') {
      return (
        <Select value={values[item.key] || 'auto'} onValueChange={(v) => set(item.key, v)}>
          <SelectTrigger className="w-full sm:w-72">
            <SelectValue placeholder="选择头像来源" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="auto">自动（QQ 邮箱用 QQ 头像，其余用 Gravatar）</SelectItem>
            <SelectItem value="qq">仅 QQ 邮箱使用 QQ 头像</SelectItem>
            <SelectItem value="gravatar">全部使用 Gravatar</SelectItem>
          </SelectContent>
        </Select>
      )
    }
    if (item.key === 'sms_provider') {
      return (
        <Select value={values[item.key] || 'none'} onValueChange={(v) => set(item.key, v)}>
          <SelectTrigger className="w-full sm:w-52">
            <SelectValue placeholder="选择短信服务商" />
          </SelectTrigger>
          <SelectContent>
            {SMS_PROVIDERS.map((p) => (
              <SelectItem key={p.value} value={p.value}>
                {p.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    }
    if (isSwitch(item.key)) {
      return (
        <div className="flex items-center gap-2">
          <Switch checked={(values[item.key] || '0') === '1'} onCheckedChange={(v) => set(item.key, v ? '1' : '0')} />
          <span className="text-sm text-muted-foreground">{values[item.key] === '1' ? '开启' : '关闭'}</span>
        </div>
      )
    }
    if (item.sensitive) {
      return (
        <Input
          type="password"
          value={values[item.key] === '********' ? '' : values[item.key] || ''}
          onChange={(e) => set(item.key, e.target.value)}
          placeholder="已保存（留空则不修改）"
        />
      )
    }
    if (item.key.startsWith('email_template_')) {
      return <Textarea rows={4} value={values[item.key] || ''} onChange={(e) => set(item.key, e.target.value)} />
    }
    return <Input value={values[item.key] || ''} onChange={(e) => set(item.key, e.target.value)} />
  }

  const tabLabel = (id: string) => tabs.find((t) => t.id === id)?.label || id
  const currentTab = tabs.find((t) => t.id === activeTab)

  return (
    <div>
      <PageHeader
        title="系统设置"
        description="站点信息、用户策略、安全密钥与消息通道配置。"
        actions={
          <Button onClick={onSave} disabled={saving}>
            {saving ? '保存中…' : '保存'}
          </Button>
        }
      />

      {/* 搜索：跨分类过滤设置项 */}
      <div className="relative mb-4 max-w-md">
        <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索设置项（名称或关键字）"
          className="pl-9"
        />
      </div>

      {query.trim() ? (
        /* ---------- 搜索结果视图 ---------- */
        <div className="max-w-3xl space-y-3">
          <p className="text-sm text-muted-foreground">
            找到 {searchResults.length} 项与「{query.trim()}」相关的设置
          </p>
          {searchResults.length === 0 && (
            <div className="rounded-xl border border-dashed border-border p-8 text-center text-sm text-muted-foreground">
              没有匹配的设置项，换个关键字试试
            </div>
          )}
          {searchResults.map(({ item, tab }) => (
            <div key={item.key} className="space-y-2 rounded-xl border border-border bg-card p-4 sm:grid sm:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)] sm:items-center sm:gap-6 sm:p-5">
              <div className="space-y-1">
                <Label>{item.description}</Label>
                <Badge variant="outline" className="font-normal">{tabLabel(tab)}</Badge>
              </div>
              {renderControl(item)}
            </div>
          ))}
        </div>
      ) : (
        /* ---------- 分类浏览 ---------- */
        <Tabs value={activeTab} onValueChange={setActiveTab}>
          <TabsList className="h-auto w-full justify-start sm:overflow-x-auto">
            {tabs.map((t) => (
              <TabsTrigger key={t.id} value={t.id} className="shrink-0">
                {t.label}
              </TabsTrigger>
            ))}
          </TabsList>

          {currentTab?.desc && (
            <p className="mt-4 text-sm text-muted-foreground">{currentTab.desc}</p>
          )}

          <div className="mt-4 max-w-3xl space-y-5">
            {/* 认证服务端：引导至应用管理页（配置已迁移） */}
            {activeTab === 'authserver' ? (
              <div className="space-y-4 rounded-xl border border-border bg-card p-6">
                <div className="space-y-1.5">
                  <h3 className="font-medium">LDAP 目录服务（对外）</h3>
                  <p className="text-sm text-muted-foreground">
                    对外 LDAP 服务的开关、监听端口与 BaseDN 已移至「应用管理 → 认证服务端」页统一管理，保存后热重启生效。
                  </p>
                </div>
                <Button variant="outline" onClick={() => navigate('/apps?tab=auth-servers')}>
                  前往认证服务端
                </Button>
              </div>
            ) : activeTab === 'mail' ? (
              /* 邮件：SMTP 服务器 + 邮件模板两小节 */
              <>
                <section className="space-y-5">
                  <h3 className="text-sm font-medium text-muted-foreground">SMTP 服务器</h3>
                  {tabItems('mail')
                    .filter((item) => MAIL_SERVER_KEYS.includes(item.key))
                    .map((item) => (
                      <SettingRow key={item.key} label={item.description} hint={item.key}>
                        {renderControl(item)}
                      </SettingRow>
                    ))}
                  <div className="flex flex-col gap-3 border-t border-border pt-5 sm:flex-row sm:items-end">
                    <div className="w-full space-y-1.5 sm:w-auto">
                      <Label>发信测试</Label>
                      <Input value={testEmail} onChange={(e) => setTestEmail(e.target.value)} placeholder="输入收件邮箱" className="w-full sm:w-72" />
                    </div>
                    <Button variant="outline" disabled={testing} onClick={onTestSMTP}>
                      {testing ? '发送中…' : '发送测试邮件'}
                    </Button>
                  </div>
                </section>

                <section className="space-y-5 border-t border-border pt-6">
                  <div className="space-y-1">
                    <h3 className="text-sm font-medium text-muted-foreground">邮件模板</h3>
                    <p className="text-xs text-muted-foreground">
                      可用变量：{'{{site_name}}'}、{'{{code}}'}、{'{{expire_minutes}}'}、{'{{account}}'}、{'{{username}}'}
                    </p>
                  </div>
                  {tabItems('mail')
                    .filter((item) => !MAIL_SERVER_KEYS.includes(item.key))
                    .map((item) => (
                      <SettingRow key={item.key} label={item.description} hint={item.key}>
                        {renderControl(item)}
                      </SettingRow>
                    ))}
                </section>
              </>
            ) : activeTab === 'login' ? (
              /* 登录页：背景配置 + 实时预览 */
              <>
                {tabItems('login').map((item) => (
                  <SettingRow key={item.key} label={item.description} hint={item.key}>
                    {item.key === 'login_bg_mode' ? (
                      <Select value={bgMode} onValueChange={(v) => set('login_bg_mode', v)}>
                        <SelectTrigger className="w-full sm:w-44">
                          <SelectValue placeholder="选择背景类型" />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="color">纯色</SelectItem>
                          <SelectItem value="image">图片 URL</SelectItem>
                          <SelectItem value="bing">Bing 每日一图</SelectItem>
                        </SelectContent>
                      </Select>
                    ) : item.key === 'login_bg_color' ? (
                      <div className="flex items-center gap-3">
                        <Input
                          type="color"
                          value={values.login_bg_color || '#1f4037'}
                          onChange={(e) => set('login_bg_color', e.target.value)}
                          className="h-9 w-24 p-1"
                        />
                        <span className="font-mono text-xs text-muted-foreground">{values.login_bg_color || '#1f4037'}</span>
                      </div>
                    ) : (
                      renderControl(item)
                    )}
                  </SettingRow>
                ))}
                <div className="space-y-2 border-t border-border pt-5">
                  <Label>背景预览</Label>
                  <div
                    className="flex h-28 w-full max-w-sm items-center justify-center rounded-xl border border-border"
                    style={
                      bgMode === 'color'
                        ? { background: values.login_bg_color || '#1f4037' }
                        : bgMode === 'image'
                          ? { backgroundImage: `url(${values.login_bg_image_url})`, backgroundSize: 'cover', backgroundPosition: 'center' }
                          : { backgroundImage: 'url(/api/site/bing-daily)', backgroundSize: 'cover', backgroundPosition: 'center' }
                    }
                  >
                    <span className="rounded bg-black/35 px-2 py-1 text-xs text-white">预览</span>
                  </div>
                </div>
              </>
            ) : activeTab === 'sms' ? (
              /* 短信：服务商切换仅显示相关凭据 */
              <>
                {smsItems.map((item) => (
                  <SettingRow key={item.key} label={item.description} hint={item.key}>
                    {renderControl(item)}
                  </SettingRow>
                ))}
                {smsProvider !== 'none' && (
                  <div className="flex flex-col gap-3 border-t border-border pt-5 sm:flex-row sm:items-end">
                    <div className="w-full space-y-1.5 sm:w-auto">
                      <Label>发送测试</Label>
                      <Input value={testPhone} onChange={(e) => setTestPhone(e.target.value)} placeholder="输入收件手机号" className="w-full sm:w-72" />
                    </div>
                    <Button variant="outline" disabled={testing} onClick={onTestSMS}>
                      {testing ? '发送中…' : '发送测试短信'}
                    </Button>
                  </div>
                )}
              </>
            ) : (
              /* 通用分类渲染 */
              tabItems(activeTab).map((item) => (
                <SettingRow key={item.key} label={item.description} hint={item.key}>
                  {renderControl(item)}
                </SettingRow>
              ))
            )}
          </div>
        </Tabs>
      )}

      {/* SAML 证书轮换二次确认（影响下游 SP 验签） */}
      <ConfirmDialog
        open={rotateOpen}
        onOpenChange={(open) => !open && setRotateOpen(false)}
        title="确定轮换 SAML 签名证书吗？"
        description="将重新生成密钥对，之后签发的 SAML 断言使用新证书。已注册的 SP 需同步更新本平台证书（metadata），否则新断言验签将失败。"
        confirmText={rotating ? '轮换中…' : '轮换'}
        destructive
        onConfirm={onRotateSAMLCert}
      />
    </div>
  )
}

function SettingRow({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="grid gap-2 rounded-xl border border-border bg-card p-4 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)] sm:items-center sm:gap-6 sm:p-5">
      <Label>{label}</Label>
      {children}
      {hint && <p className="text-xs text-muted-foreground sm:col-span-2">{hint}</p>}
    </div>
  )
}
