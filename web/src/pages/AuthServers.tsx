import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { RefreshCw, Save, Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { casInfoApi, ldapServerApi, settingsApi, type CasClientInfo, type LdapServerStatus } from '@/lib/api'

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

/** 认证服务端：CAS 协议端点 + LDAP 目录服务配置（管理员） */
export default function AuthServers() {
  const [cas, setCas] = useState<CasClientInfo | null>(null)
  const [ldap, setLdap] = useState<LdapServerStatus | null>(null)
  const [ldapEnabled, setLdapEnabled] = useState(false)
  const [ldapPort, setLdapPort] = useState('1389')
  const [ldapBaseDN, setLdapBaseDN] = useState('dc=oauthgo,dc=local')
  const [saving, setSaving] = useState(false)

  const load = useCallback(async () => {
    try {
      const [casData, status] = await Promise.all([casInfoApi.info(), ldapServerApi.status()])
      setCas(casData)
      setLdap(status)
      setLdapEnabled(status.enabled)
      setLdapPort(String(status.port))
      setLdapBaseDN(status.base_dn)
    } catch (err) {
      toast.error((err as Error).message)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const saveLdap = async () => {
    const port = Number(ldapPort)
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      toast.error('端口须为 1-65535 的整数')
      return
    }
    if (!ldapBaseDN.trim()) {
      toast.error('BaseDN 不能为空')
      return
    }
    setSaving(true)
    try {
      const items: { key: string; value: string }[] = [
        { key: 'ldap_server_enabled', value: ldapEnabled ? '1' : '0' },
        { key: 'ldap_server_port', value: String(port) },
        { key: 'ldap_server_base_dn', value: ldapBaseDN.trim() }
      ]
      await settingsApi.update(items)
      toast.success('已保存并热重启 LDAP 服务端')
      load()
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  const casEndpoints: [string, string][] = cas
    ? (Object.entries(cas.endpoints) as [string, string][])
    : []

  return (
    <div className="space-y-6">
      {/* CAS 服务端 */}
      <div className="rounded-md border border-border bg-card">
        <div className="border-b border-border px-4 py-3">
          <h2 className="text-sm font-medium">CAS 服务端（CAS 1.0 / 2.0 / 3.0 + Single Sign-Out）</h2>
        </div>
        <div className="space-y-2 px-4 py-3 text-sm">
          {casEndpoints.length === 0 && <p className="text-muted-foreground">加载中…</p>}
          {casEndpoints.map(([key, url]) => (
            <div key={key} className="flex flex-wrap items-center gap-2">
              <span className="w-32 shrink-0 text-muted-foreground">{key}</span>
              <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono text-xs">{url}</code>
              <CopyButton text={url} label="端点地址 " />
            </div>
          ))}
          <p className="pt-1 text-xs leading-relaxed text-muted-foreground">{cas?.note}</p>
        </div>
      </div>

      {/* LDAP 目录服务 */}
      <div className="rounded-md border border-border bg-card">
        <div className="flex flex-row items-center justify-between border-b border-border px-4 py-3">
          <h2 className="text-sm font-medium">LDAP 目录服务（对外提供 bind + search）</h2>
          {ldap && (
            <Badge variant={ldap.running ? 'default' : 'secondary'} className="font-normal">
              {ldap.running ? `运行中 :${ldap.port}` : '已停止'}
            </Badge>
          )}
        </div>
        <div className="space-y-4 px-4 py-3">
          <div className="flex items-center justify-between rounded-md border border-border px-3 py-2">
            <div className="text-sm">
              <div>启用 LDAP 服务端</div>
              <div className="text-xs text-muted-foreground">
                统一 bind DN：uid/cn=&lt;用户名&gt;,ou=users,&lt;BaseDN&gt;；search 须先 bind（匿名按 RFC 4513 放行但无查询权限）
              </div>
            </div>
            <Switch checked={ldapEnabled} onCheckedChange={setLdapEnabled} />
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label>监听端口</Label>
              <Input value={ldapPort} onChange={(e) => setLdapPort(e.target.value)} placeholder="1389" className="font-mono text-xs" />
            </div>
            <div className="space-y-1.5">
              <Label>BaseDN</Label>
              <Input value={ldapBaseDN} onChange={(e) => setLdapBaseDN(e.target.value)} placeholder="dc=oauthgo,dc=local" className="font-mono text-xs" />
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Button size="sm" onClick={saveLdap} disabled={saving} className="gap-1">
              <Save className="h-3 w-3" /> {saving ? '保存中…' : '保存并生效'}
            </Button>
            <Button size="sm" variant="outline" onClick={load} className="gap-1">
              <RefreshCw className="h-3 w-3" /> 刷新状态
            </Button>
          </div>
          <p className="text-xs leading-relaxed text-muted-foreground">
            配置保存后服务端立即热重启。用户条目：uid / cn / sn / mail / objectClass=inetOrgPerson（默认仅 200 条）。LDAP 协议无会话登出概念：账号被封禁或改密后，下次 bind 立即失效；对外仅明文 LDAP，生产环境请置于内网或前置 TLS。
          </p>
        </div>
      </div>
    </div>
  )
}
