import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { KeyRound, Plus, Copy, RefreshCw, ExternalLink } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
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
import { ConfirmDialog } from '@/components/ui/confirm'
import { samlApi, type SamlCertInfo, type SamlSP } from '@/lib/api'

function formatTime(value?: string | null) {
  if (!value) return '-'
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? '-' : d.toLocaleString()
}

function CopyButton({ text, label }: { text: string; label: string }) {
  return (
    <Button
      variant="ghost"
      size="sm"
      className="h-7 gap-1 px-2 text-xs"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text)
          toast.success(`${label}已复制`)
        } catch {
          toast.error('复制失败')
        }
      }}
    >
      <Copy className="h-3 w-3" /> 复制
    </Button>
  )
}

interface SPForm {
  id: number
  name: string
  entity_id: string
  acs_url: string
  slo_url: string
  name_id_format: string
  sp_cert: string
  enabled: boolean
}

const emptySP: SPForm = {
  id: 0,
  name: '',
  entity_id: '',
  acs_url: '',
  slo_url: '',
  name_id_format: 'unspecified',
  sp_cert: '',
  enabled: true
}

export default function SamlSPs({ embedded = false }: { embedded?: boolean }) {
  const [sps, setSps] = useState<SamlSP[]>([])
  const [owners, setOwners] = useState<Record<string, { id: number; name: string; username: string }>>({})
  const [endpoints, setEndpoints] = useState({ metadata_url: '', sso_url: '', slo_url: '', entity_id: '' })
  const [cert, setCert] = useState<SamlCertInfo | null>(null)
  const [loading, setLoading] = useState(false)

  const [editorOpen, setEditorOpen] = useState(false)
  const [form, setForm] = useState<SPForm>(emptySP)
  const [saving, setSaving] = useState(false)
  const [deleting, setDeleting] = useState<SamlSP | null>(null)
  const [rotating, setRotating] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [listData, certData] = await Promise.all([samlApi.list(), samlApi.cert()])
      setSps(listData.list || [])
      setOwners(listData.owners || {})
      setEndpoints(listData.endpoints || { metadata_url: '', sso_url: '', slo_url: '', entity_id: '' })
      setCert(certData)
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const openCreate = () => {
    setForm(emptySP)
    setEditorOpen(true)
  }

  const openEdit = (sp: SamlSP) => {
    setForm({
      id: sp.id,
      name: sp.name,
      entity_id: sp.entity_id,
      acs_url: sp.acs_url,
      slo_url: sp.slo_url || '',
      name_id_format: sp.name_id_format || 'unspecified',
      sp_cert: '',
      enabled: sp.enabled
    })
    setEditorOpen(true)
  }

  const save = async () => {
    if (!form.name.trim() || !form.entity_id.trim() || !form.acs_url.trim()) {
      toast.error('名称、EntityID 与 ACS 地址均为必填')
      return
    }
    if (!/^https?:\/\//.test(form.acs_url.trim())) {
      toast.error('ACS 地址必须以 http(s):// 开头')
      return
    }
    if (form.slo_url.trim() && !/^https?:\/\//.test(form.slo_url.trim())) {
      toast.error('SLO 地址必须以 http(s):// 开头')
      return
    }
    setSaving(true)
    try {
      const payload: Record<string, unknown> = {
        name: form.name.trim(),
        entity_id: form.entity_id.trim(),
        acs_url: form.acs_url.trim(),
        slo_url: form.slo_url.trim(),
        name_id_format: form.name_id_format === 'unspecified' ? '' : form.name_id_format,
        enabled: form.enabled
      }
      // 编辑时未改动证书则不提交（接口不回传 PEM）
      if (form.sp_cert.trim()) payload.sp_cert = form.sp_cert.trim()
      if (form.id > 0) payload.id = form.id
      if (form.id > 0) await samlApi.update(form.id, payload)
      else await samlApi.create(payload)
      toast.success(form.id > 0 ? 'SP 已更新' : 'SP 已注册')
      setEditorOpen(false)
      load()
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  const remove = async () => {
    if (!deleting) return
    try {
      await samlApi.remove(deleting.id)
      toast.success('SP 已删除')
      setDeleting(null)
      load()
    } catch (err) {
      toast.error((err as Error).message)
    }
  }

  const rotateCert = async () => {
    setRotating(true)
    try {
      const data = await samlApi.regenerateCert()
      setCert(data)
      toast.success('证书已轮换（断言即签即验，无长期令牌）')
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setRotating(false)
    }
  }

  const ownerName = (sp: SamlSP) => {
    if (!sp.owner_id) return '-'
    const o = owners[String(sp.owner_id)]
    return o ? `#${o.id} ${o.name}` : `#${sp.owner_id}`
  }

  return (
    <>
      {!embedded && (
        <PageHeader
          title="SAML 服务提供方"
          description="把本平台作为 SAML 2.0 IdP 接入下游应用：注册 SP、分发 metadata，外部系统即可跳转本平台完成统一登录。"
        />
      )}

      <div className="space-y-6">
        {/* 端点信息 */}
        <div className="rounded-md border border-border bg-card">
          <div className="border-b border-border px-4 py-3">
            <h2 className="text-sm font-medium">接入端点（给 SP 管理员的信息）</h2>
          </div>
          <div className="space-y-2 px-4 py-3 text-sm">
            <div className="flex flex-wrap items-center gap-2">
              <span className="w-28 shrink-0 text-muted-foreground">Metadata URL</span>
              <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono text-xs">{endpoints.metadata_url || '-'}</code>
              <CopyButton text={endpoints.metadata_url} label="Metadata URL " />
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="w-28 shrink-0 text-muted-foreground">SSO URL</span>
              <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono text-xs">{endpoints.sso_url || '-'}</code>
              <CopyButton text={endpoints.sso_url} label="SSO URL " />
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="w-28 shrink-0 text-muted-foreground">SLO URL</span>
              <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono text-xs">{endpoints.slo_url || '-'}</code>
              <CopyButton text={endpoints.slo_url} label="SLO URL " />
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="w-28 shrink-0 text-muted-foreground">IdP EntityID</span>
              <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono text-xs">{endpoints.entity_id || '-'}</code>
              <CopyButton text={endpoints.entity_id} label="EntityID " />
            </div>
          </div>
        </div>

        {/* 证书 */}
        <div className="rounded-md border border-border bg-card">
          <div className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
            <h2 className="text-sm font-medium">SAML 签发证书（RSA 2048，自动生成）</h2>
            <Button variant="outline" size="sm" disabled={rotating} onClick={rotateCert} className="gap-1">
              <RefreshCw className={'h-3 w-3' + (rotating ? ' animate-spin' : '')} /> 轮换证书
            </Button>
          </div>
          <div className="space-y-2 px-4 py-3 text-sm">
            <div className="flex flex-wrap gap-x-8 gap-y-1 text-muted-foreground">
              <span>主体：{cert?.subject || '-'}</span>
              <span>有效期至：{formatTime(cert?.not_after)}</span>
              <span className="font-mono text-xs">序列号：{cert?.serial_number || '-'}</span>
            </div>
            {cert?.certificate && (
              <Textarea readOnly rows={4} value={cert.certificate} className="font-mono text-[11px]" />
            )}
            <p className="text-xs text-muted-foreground">
              IdP 签发断言与「SAML 统一认证」渠道共用该证书；断言即签即验、无长期令牌，轮换不影响已登录会话。
            </p>
          </div>
        </div>

        {/* SP 列表 */}
        <div className="rounded-md border border-border bg-card">
          <div className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
            <h2 className="text-sm font-medium">已注册服务提供方（{sps.length}）</h2>
            <Button size="sm" onClick={openCreate} className="gap-1">
              <Plus className="h-3 w-3" /> 注册 SP
            </Button>
          </div>
          <div className="p-0">
            <div className="overflow-hidden rounded-md border border-border bg-card">
              <Table className="min-w-[900px]">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-32">名称</TableHead>
                    <TableHead>EntityID</TableHead>
                    <TableHead>ACS 地址</TableHead>
                    <TableHead>SLO 地址</TableHead>
                    <TableHead className="w-36">创建人</TableHead>
                    <TableHead className="w-20">状态</TableHead>
                    <TableHead className="w-44 text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {loading && (
                    <TableRow>
                      <TableCell colSpan={7} className="h-20 text-center text-sm text-muted-foreground">
                        加载中…
                      </TableCell>
                    </TableRow>
                  )}
                  {!loading && sps.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={7} className="h-20 text-center text-sm text-muted-foreground">
                        暂无注册的 SP，点击「注册 SP」接入第一个下游应用
                      </TableCell>
                    </TableRow>
                  )}
                  {sps.map((sp) => (
                    <TableRow key={sp.id}>
                      <TableCell className="text-sm">{sp.name}</TableCell>
                      <TableCell className="max-w-[220px] truncate font-mono text-xs" title={sp.entity_id}>
                        {sp.entity_id}
                      </TableCell>
                      <TableCell className="max-w-[200px] truncate font-mono text-xs" title={sp.acs_url}>
                        {sp.acs_url}
                      </TableCell>
                      <TableCell className="max-w-[180px] truncate font-mono text-xs" title={sp.slo_url || '未配置（不参与单点登出）'}>
                        {sp.slo_url || <span className="text-muted-foreground">未配置</span>}
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">{ownerName(sp)}</TableCell>
                      <TableCell>
                        <Badge variant={sp.enabled ? 'default' : 'secondary'} className="font-normal">
                          {sp.enabled ? '启用' : '停用'}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-right">
                        <div className="flex justify-end gap-1">
                          <Button variant="ghost" size="sm" onClick={() => openEdit(sp)}>
                            编辑
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={!sp.enabled}
                            onClick={async () => {
                              try {
                                await samlApi.testLogin(sp.id)
                                toast.success('测试断言已向该 SP 签发（IdP-initiated）')
                              } catch (err) {
                                toast.error((err as Error).message)
                              }
                            }}
                          >
                            测试
                          </Button>
                          <Button variant="ghost" size="sm" className="text-destructive" onClick={() => setDeleting(sp)}>
                            删除
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </div>
        </div>

        <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <KeyRound className="h-3 w-3" />
          SP 侧接入：导入本平台 metadata URL → 在 IdP 侧用「测试」发起 IdP-initiated 登录联调，或由 SP 发起 SSO 走完整流程。
          <ExternalLink className="h-3 w-3" />
        </p>
      </div>

      {/* SP 编辑弹窗 */}
      <Dialog open={editorOpen} onOpenChange={setEditorOpen}>
        <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{form.id > 0 ? '编辑服务提供方' : '注册服务提供方'}</DialogTitle>
            <DialogDescription>
              EntityID 必须与 SP metadata 的 entityID 一致；ACS 为断言回传地址。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1">
              <Label>名称</Label>
              <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="下游应用名称" />
            </div>
            <div className="space-y-1">
              <Label>EntityID</Label>
              <Input value={form.entity_id} onChange={(e) => setForm({ ...form, entity_id: e.target.value })} placeholder="urn:example:sp 或 https://sp.example.com/metadata" className="font-mono text-xs" />
            </div>
            <div className="space-y-1">
              <Label>ACS 地址（断言消费地址）</Label>
              <Input value={form.acs_url} onChange={(e) => setForm({ ...form, acs_url: e.target.value })} placeholder="https://sp.example.com/acs" className="font-mono text-xs" />
            </div>
            <div className="flex items-center justify-between rounded-md border border-border px-3 py-2">
              <div className="text-sm">
                <div>启用该 SP</div>
                <div className="text-xs text-muted-foreground">停用后 IdP 拒绝其全部 SSO 请求</div>
              </div>
              <Switch checked={form.enabled} onCheckedChange={(v) => setForm({ ...form, enabled: v })} />
            </div>
            <details className="rounded-md border border-border px-3 py-2">
              <summary className="cursor-pointer text-sm text-muted-foreground">高级参数</summary>
              <div className="mt-3 space-y-3">
                <div className="space-y-1">
                  <Label>SLO 登出地址（可选）</Label>
                  <Input value={form.slo_url} onChange={(e) => setForm({ ...form, slo_url: e.target.value })} placeholder="https://sp.example.com/slo" className="font-mono text-xs" />
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    SP 的 Single Logout 服务地址。填写后 SP 发来的 LogoutRequest 会销毁本平台会话，并向该用户其他已登录 SP 传播登出；未填则该 SP 不参与单点登出。
                  </p>
                </div>
                <div className="space-y-1">
                  <Label>SP 签名证书（PEM，可选）</Label>
                  <Textarea
                    rows={4}
                    value={form.sp_cert}
                    onChange={(e) => setForm({ ...form, sp_cert: e.target.value })}
                    placeholder="SP 对 AuthnRequest 签名时提供其公钥证书（-----BEGIN CERTIFICATE-----）；留空则 SP 以不签名方式发起"
                    className="font-mono text-[11px]"
                  />
                </div>
                <div className="space-y-1">
                  <Label>NameID 格式</Label>
                  <Input value={form.name_id_format} onChange={(e) => setForm({ ...form, name_id_format: e.target.value })} placeholder="unspecified（默认）" className="font-mono text-xs" />
                </div>
              </div>
            </details>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setEditorOpen(false)}>
              取消
            </Button>
            <Button onClick={save} disabled={saving}>
              {saving ? '保存中…' : '保存'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 删除确认 */}
      <ConfirmDialog
        open={!!deleting}
        title="删除服务提供方"
        description={`确定删除 SP「${deleting?.name}」？该 SP 的用户将无法继续通过 SAML 登录。`}
        confirmText="删除"
        onConfirm={remove}
        onOpenChange={(v) => {
          if (!v) setDeleting(null)
        }}
      />
    </>
  )
}
