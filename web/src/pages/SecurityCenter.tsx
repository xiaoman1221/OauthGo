import { useCallback, useEffect, useMemo, useState } from 'react'
import { toast } from 'sonner'
import { ShieldAlert, ShieldBan, Eye, Search } from 'lucide-react'
import { PageHeader } from '@/components/page-header'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { Badge } from '@/components/ui/badge'
import { StatusBadge } from '@/components/status-badge'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@/components/ui/dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue
} from '@/components/ui/select'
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
import { auditApi, securityApi, type AuditLog, type Ban, type WatchedUser } from '@/lib/api'

type Tab = 'events' | 'logs' | 'bans' | 'watched'

const RESULT_LABELS: Record<string, string> = {
  success: '成功',
  failed: '失败',
  denied: '越权/拒绝',
  rate_limited: '触发限流'
}

function resultStatus(result: string): 'success' | 'danger' | 'warning' | 'muted' {
  switch (result) {
    case 'success':
      return 'success'
    case 'denied':
      return 'danger'
    case 'rate_limited':
      return 'warning'
    default:
      return 'muted'
  }
}

function formatTime(value?: string | null) {
  if (!value) return '-'
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? '-' : d.toLocaleString()
}

interface BanForm {
  kind: 'ip' | 'user'
  target: string
  reason: string
  expires_in_days: string
}

const emptyBan: BanForm = { kind: 'ip', target: '', reason: '', expires_in_days: '0' }

export default function SecurityCenter() {
  const [tab, setTab] = useState<Tab>('events')

  // 日志
  const [logs, setLogs] = useState<AuditLog[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [pageSize] = useState(20)
  const [result, setResult] = useState('')
  const [keyword, setKeyword] = useState('')
  const [loading, setLoading] = useState(false)
  const [detail, setDetail] = useState<AuditLog | null>(null)

  // 封禁 / 监控
  const [bans, setBans] = useState<Ban[]>([])
  const [watched, setWatched] = useState<WatchedUser[]>([])
  const [banOpen, setBanOpen] = useState(false)
  const [banForm, setBanForm] = useState<BanForm>(emptyBan)
  const [banSaving, setBanSaving] = useState(false)
  const [deleteBan, setDeleteBan] = useState<Ban | null>(null)

  const securityOnly = tab === 'events'

  const loadLogs = useCallback(
    async (p = 1) => {
      setLoading(true)
      try {
        const params: Record<string, unknown> = { page: p, page_size: pageSize }
        if (securityOnly) params.security = 1
        if (result) params.result = result
        if (keyword.trim()) params.keyword = keyword.trim()
        const data = await auditApi.list(params)
        setLogs(data.list || [])
        setTotal(data.total)
        setPage(p)
      } catch (err) {
        toast.error((err as Error).message)
      } finally {
        setLoading(false)
      }
    },
    [pageSize, result, keyword, securityOnly]
  )

  const loadBans = useCallback(async () => {
    try {
      const data = await securityApi.bans()
      setBans(data.list || [])
    } catch (err) {
      toast.error((err as Error).message)
    }
  }, [])

  const loadWatched = useCallback(async () => {
    try {
      const data = await securityApi.watchedUsers()
      setWatched(data.list || [])
    } catch (err) {
      toast.error((err as Error).message)
    }
  }, [])

  useEffect(() => {
    loadLogs(1)
  }, [loadLogs])

  useEffect(() => {
    if (tab === 'bans') loadBans()
    if (tab === 'watched') loadWatched()
  }, [tab, loadBans, loadWatched])

  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  const openBanFor = (kind: 'ip' | 'user', target: string) => {
    setBanForm({ ...emptyBan, kind, target })
    setBanOpen(true)
  }

  const onCreateBan = async () => {
    if (!banForm.target.trim()) return toast.warning('请填写封禁目标')
    setBanSaving(true)
    try {
      await securityApi.createBan({
        kind: banForm.kind,
        target: banForm.target.trim(),
        reason: banForm.reason.trim(),
        expires_in_days: Number(banForm.expires_in_days) || 0
      })
      toast.success('已封禁')
      setBanOpen(false)
      setBanForm(emptyBan)
      loadBans()
    } catch (err) {
      toast.error((err as Error).message)
    } finally {
      setBanSaving(false)
    }
  }

  const onDeleteBan = async () => {
    if (!deleteBan) return
    try {
      await securityApi.deleteBan(deleteBan.id)
      toast.success('已解除封禁')
      setDeleteBan(null)
      loadBans()
    } catch (err) {
      toast.error((err as Error).message)
    }
  }

  const onUnwatch = async (user: WatchedUser) => {
    try {
      await securityApi.updateWatch(user.id, { watched: false })
      toast.success('已取消重点监控')
      loadWatched()
    } catch (err) {
      toast.error((err as Error).message)
    }
  }

  const detailParams = useMemo(() => {
    if (!detail?.params) return ''
    try {
      return JSON.stringify(JSON.parse(detail.params), null, 2)
    } catch {
      return detail.params
    }
  }, [detail])

  return (
    <div>
      <PageHeader
        title="安全中心"
        description="操作审计、越权与攻击事件、IP / 用户封禁与重点监控。"
        actions={
          <Button variant="outline" onClick={() => openBanFor('ip', '')}>
            <ShieldBan className="h-4 w-4" /> 新建封禁
          </Button>
        }
      />

      <Tabs value={tab} onValueChange={(v) => setTab(v as Tab)}>
        <TabsList>
          <TabsTrigger value="events">安全事件</TabsTrigger>
          <TabsTrigger value="logs">操作日志</TabsTrigger>
          <TabsTrigger value="bans">封禁管理</TabsTrigger>
          <TabsTrigger value="watched">重点监控</TabsTrigger>
        </TabsList>

        {(tab === 'events' || tab === 'logs') && (
          <TabsContent value={tab} className="mt-6 space-y-4">
            <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center">
              <div className="relative">
                <Search className="absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                <Input
                  value={keyword}
                  onChange={(e) => setKeyword(e.target.value)}
                  onKeyDown={(e) => e.key === 'Enter' && loadLogs(1)}
                  placeholder="搜索用户 / IP / 路径 / 原因"
                  className="w-full pl-8 sm:w-72"
                />
              </div>
              <Select value={result || 'all'} onValueChange={(v) => setResult(v === 'all' ? '' : v)}>
                <SelectTrigger className="w-36">
                  <SelectValue placeholder="全部结果" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">全部结果</SelectItem>
                  <SelectItem value="denied">越权/拒绝</SelectItem>
                  <SelectItem value="rate_limited">触发限流</SelectItem>
                  <SelectItem value="failed">失败</SelectItem>
                  <SelectItem value="success">成功</SelectItem>
                </SelectContent>
              </Select>
              <Button variant="ghost" className="self-start sm:ml-auto sm:self-auto" onClick={() => { setKeyword(''); setResult(''); loadLogs(1) }}>
                重置
              </Button>
              {tab === 'events' && (
                <span className="ml-auto text-xs text-muted-foreground">越权访问会自动标记账号为「重点监控」</span>
              )}
            </div>

            <div className="overflow-hidden rounded-md border border-border bg-card">
                <Table className="min-w-[900px]">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-44">时间</TableHead>
                    <TableHead>用户</TableHead>
                    <TableHead>动作</TableHead>
                    <TableHead className="w-24">结果</TableHead>
                    <TableHead>IP</TableHead>
                    <TableHead className="w-56">访问方式</TableHead>
                    <TableHead className="w-16">状态</TableHead>
                    <TableHead className="w-20 text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {!loading && logs.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={8} className="h-24 text-center text-sm text-muted-foreground">
                        暂无记录
                      </TableCell>
                    </TableRow>
                  )}
                  {logs.map((row) => (
                    <TableRow key={row.id} className={row.security ? 'bg-destructive/5' : undefined}>
                      <TableCell className="text-xs text-muted-foreground">{formatTime(row.created_at)}</TableCell>
                      <TableCell>
                        <div className="text-sm">{row.username || '-'}</div>
                        {row.user_id ? <div className="text-xs text-muted-foreground">#{row.user_id}</div> : null}
                      </TableCell>
                      <TableCell className="font-mono text-xs">{row.action}</TableCell>
                      <TableCell>
                        <StatusBadge status={resultStatus(row.result)}>
                          {RESULT_LABELS[row.result] || row.result}
                        </StatusBadge>
                      </TableCell>
                      <TableCell className="font-mono text-xs text-muted-foreground">{row.ip || '-'}</TableCell>
                      <TableCell className="font-mono text-xs text-muted-foreground">
                        {row.method} {row.path}
                      </TableCell>
                      <TableCell className="text-xs">{row.status}</TableCell>
                      <TableCell className="text-right">
                        <Button variant="ghost" size="sm" onClick={() => setDetail(row)}>
                          详情
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>

            <div className="flex flex-col gap-3 text-sm text-muted-foreground sm:flex-row sm:items-center sm:justify-between">
              <span>共 {total} 条</span>
              <div className="flex items-center gap-1">
                <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => loadLogs(page - 1)}>
                  上一页
                </Button>
                <span className="px-3 text-xs">{page} / {totalPages}</span>
                <Button variant="outline" size="sm" disabled={page >= totalPages} onClick={() => loadLogs(page + 1)}>
                  下一页
                </Button>
              </div>
            </div>
          </TabsContent>
        )}

        {tab === 'bans' && (
          <TabsContent value="bans" className="mt-6 space-y-4">
            <div className="overflow-hidden rounded-md border border-border bg-card">
              <Table className="min-w-[700px]">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-24">类型</TableHead>
                    <TableHead>目标</TableHead>
                    <TableHead>原因</TableHead>
                    <TableHead className="w-44">到期时间</TableHead>
                    <TableHead className="w-44">创建时间</TableHead>
                    <TableHead className="w-24 text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {bans.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={6} className="h-24 text-center text-sm text-muted-foreground">
                        暂无封禁记录
                      </TableCell>
                    </TableRow>
                  )}
                  {bans.map((b) => {
                    const expired = b.expires_at ? new Date(b.expires_at).getTime() < Date.now() : false
                    return (
                      <TableRow key={b.id}>
                        <TableCell>
                          <Badge variant={b.kind === 'ip' ? 'secondary' : 'destructive'} className="font-normal">
                            {b.kind === 'ip' ? 'IP' : '用户'}
                          </Badge>
                        </TableCell>
                        <TableCell className="font-mono text-xs">{b.target}</TableCell>
                        <TableCell className="text-sm text-muted-foreground">{b.reason || '-'}</TableCell>
                        <TableCell className="text-xs">
                          {b.expires_at ? (
                            expired ? <span className="text-muted-foreground">{formatTime(b.expires_at)}（已过期）</span> : formatTime(b.expires_at)
                          ) : (
                            <span className="text-destructive">永久</span>
                          )}
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">{formatTime(b.created_at)}</TableCell>
                        <TableCell className="text-right">
                          <Button variant="ghost" size="sm" className="text-destructive" onClick={() => setDeleteBan(b)}>
                            解除
                          </Button>
                        </TableCell>
                      </TableRow>
                    )
                  })}
                </TableBody>
              </Table>
            </div>
          </TabsContent>
        )}

        {tab === 'watched' && (
          <TabsContent value="watched" className="mt-6 space-y-4">
            <p className="text-sm text-muted-foreground">
              权限不足（403）的账号会自动进入重点监控；也可在用户管理中手动标记。
            </p>
            <div className="overflow-hidden rounded-md border border-border bg-card">
              <Table className="min-w-[700px]">
                <TableHeader>
                  <TableRow>
                    <TableHead>用户</TableHead>
                    <TableHead>原因</TableHead>
                    <TableHead className="w-44">最近越权时间</TableHead>
                    <TableHead className="w-28 text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {watched.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={4} className="h-24 text-center text-sm text-muted-foreground">
                        暂无重点监控账号
                      </TableCell>
                    </TableRow>
                  )}
                  {watched.map((u) => (
                    <TableRow key={u.id}>
                      <TableCell>
                        <div className="text-sm">{u.nickname || u.username}</div>
                        <div className="text-xs text-muted-foreground">@{u.username} · #{u.id}</div>
                      </TableCell>
                      <TableCell className="text-sm text-muted-foreground">{u.watch_reason || '-'}</TableCell>
                      <TableCell className="text-xs text-muted-foreground">{formatTime(u.last_denied_at)}</TableCell>
                      <TableCell className="text-right">
                        <Button variant="ghost" size="sm" onClick={() => onUnwatch(u)}>
                          <Eye className="h-3.5 w-3.5" /> 取消监控
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          </TabsContent>
        )}
      </Tabs>

      {/* 事件详情 */}
      <Dialog open={!!detail} onOpenChange={(open) => !open && setDetail(null)}>
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>事件详情</DialogTitle>
            <DialogDescription>
              {detail?.security ? '安全事件' : '操作记录'} · {detail?.action}
            </DialogDescription>
          </DialogHeader>
          {detail && (
            <div className="space-y-4 text-sm">
              <dl className="grid grid-cols-2 gap-x-6 gap-y-3">
                <Item label="操作用户" value={detail.username ? `${detail.username}（#${detail.user_id}）` : detail.user_id ? `#${detail.user_id}` : '未认证'} />
                <Item label="时间" value={formatTime(detail.created_at)} />
                <Item label="IP" value={detail.ip || '-'} mono />
                <Item label="访问方式" value={`${detail.method} ${detail.path}`} mono />
                <Item label="结果" value={RESULT_LABELS[detail.result] || detail.result} />
                <Item label="状态码" value={String(detail.status)} />
                <Item label="资源" value={`${detail.resource}${detail.resource_id ? ' #' + detail.resource_id : ''}`} />
                <Item label="User-Agent" value={detail.user_agent || '-'} />
              </dl>
              {detail.message && (
                <div>
                  <div className="text-xs text-muted-foreground">原因</div>
                  <div className="mt-1 rounded-md border border-border bg-muted/30 px-3 py-2 text-sm">{detail.message}</div>
                </div>
              )}
              <div>
                <div className="text-xs text-muted-foreground">请求参数（敏感字段已打码）</div>
                <pre className="mt-1 max-h-56 overflow-auto rounded-md border border-border bg-muted/30 px-3 py-2 text-xs">
                  {detailParams || '无'}
                </pre>
              </div>
            </div>
          )}
          <DialogFooter className="gap-2">
            {detail?.ip && (
              <Button variant="outline" onClick={() => openBanFor('ip', detail.ip)}>
                <ShieldAlert className="h-4 w-4" /> 封禁该 IP
              </Button>
            )}
            {detail?.user_id ? (
              <Button variant="outline" onClick={() => openBanFor('user', String(detail.user_id))}>
                <ShieldBan className="h-4 w-4" /> 封禁该用户
              </Button>
            ) : null}
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 新建封禁 */}
      <Dialog open={banOpen} onOpenChange={setBanOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>新建封禁</DialogTitle>
            <DialogDescription>
              IP 封禁对所有来源生效；用户封禁会立即吊销该用户的全部登录凭证。
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-4">
            <div className="space-y-1.5">
              <Label>类型</Label>
              <Select value={banForm.kind} onValueChange={(v) => setBanForm({ ...banForm, kind: v as 'ip' | 'user' })}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="ip">客户端 IP</SelectItem>
                  <SelectItem value="user">用户 ID</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label>目标 *</Label>
              <Input
                value={banForm.target}
                onChange={(e) => setBanForm({ ...banForm, target: e.target.value })}
                placeholder={banForm.kind === 'ip' ? '如 203.0.113.9' : '用户 ID，如 12'}
                className="font-mono"
              />
            </div>
            <div className="space-y-1.5">
              <Label>原因</Label>
              <Textarea
                rows={2}
                value={banForm.reason}
                onChange={(e) => setBanForm({ ...banForm, reason: e.target.value })}
                placeholder="如：暴力破解登录、越权扫描"
              />
            </div>
            <div className="space-y-1.5">
              <Label>有效期（天，0 表示永久）</Label>
              <Input
                type="number"
                min={0}
                value={banForm.expires_in_days}
                onChange={(e) => setBanForm({ ...banForm, expires_in_days: e.target.value })}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setBanOpen(false)}>取消</Button>
            <Button onClick={onCreateBan} disabled={banSaving}>
              {banSaving ? '提交中…' : '确认封禁'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleteBan}
        onOpenChange={(open) => !open && setDeleteBan(null)}
        title={`解除对「${deleteBan?.target ?? ''}」的封禁？`}
        description="解除后该 IP / 用户可立即恢复访问。"
        confirmText="解除封禁"
        destructive
        onConfirm={onDeleteBan}
      />
    </div>
  )
}

function Item({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className={`mt-0.5 break-all ${mono ? 'font-mono text-xs' : ''}`}>{value}</dd>
    </div>
  )
}
