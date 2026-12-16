import { useState, type FormEvent } from 'react'
import { Cable, Loader2, Monitor } from 'lucide-react'
import { Button, Callout, Field, Input, ToggleGroup, ToggleGroupItem } from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import type { OperatorRequest } from '@/lib/types'

const modes = [
  { id: 'cdp', label: '连接已有浏览器', icon: Cable },
  { id: 'new', label: '打开新浏览器', icon: Monitor },
] as const

type Mode = typeof modes[number]['id']
type AccessInput = Parameters<typeof api.createAccess>[0]

export function BrowserConnectionForm({ context, busy, onClose, onSave }: {
  context?: OperatorRequest
  busy: boolean
  onClose: () => void
  onSave: (input: AccessInput) => Promise<void>
}) {
  const [mode, setMode] = useState<Mode>('cdp')
  const [name, setName] = useState('')
  const [origin, setOrigin] = useState('')
  const [cdp, setCDP] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  async function save(event: FormEvent) {
    event.preventDefault()
    if (busy) return
    setError('')
    setSubmitting(true)
    try {
      await onSave({
        name: name.trim(),
        kind: 'browser',
        origin: mode === 'new' ? origin.trim() : '',
        cdp_url: mode === 'cdp' ? cdp.trim() : '',
        ...(context ? { intent_id: context.intent_id, request_id: context.request.id } : {}),
      })
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Panel
      title={context ? `为「${context.title}」准备登录现场` : '连接浏览器'}
      extra={<Button size="sm" variant="ghost" disabled={busy} onClick={onClose}>取消</Button>}
    >
      <form onSubmit={save} className="space-y-4">
        <ToggleGroup className="grid grid-cols-2" ariaLabel="连接方式" disabled={busy} value={mode}
          onValueChange={value => { setMode(value as Mode); setError('') }}>
          {modes.map(({ id, label, icon: Icon }) => (
            <ToggleGroupItem key={id} value={id} className="px-1.5 py-2">
              <Icon className="size-4" />{label}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <Field
          label={mode === 'cdp' ? 'CDP 地址' : '站点 / 登录页'}
          hint={mode === 'cdp' ? '填写已开启调试的浏览器地址。连接后沿用现有标签页和登录状态。' : '在执行宿主上启动可见窗口。网页使用该宿主提供的字体。'}
        >
          <Input
            key={mode}
            type="url"
            required
            disabled={busy}
            placeholder={mode === 'cdp' ? 'http://127.0.0.1:9222' : 'https://app.example/login'}
            value={mode === 'cdp' ? cdp : origin}
            onChange={e => mode === 'cdp' ? setCDP(e.target.value) : setOrigin(e.target.value)}
            className="font-mono text-[12px]"
            inputMode="url"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
        </Field>
        <Field label="名称（可选）" hint="可按用途或账号给浏览器命名。">
          <Input maxLength={100} disabled={busy} value={name} onChange={e => setName(e.target.value)} autoComplete="off" />
        </Field>
        {error && <div role="alert"><Callout tone="destructive">{error}</Callout></div>}
        <Button type="submit" size="sm" disabled={busy}>
          {submitting && <Loader2 className="h-4 w-4 motion-safe:animate-spin" />}
          {submitting ? '正在准备…' : mode === 'cdp' ? '连接 CDP' : '启动浏览器'}
        </Button>
      </form>
    </Panel>
  )
}
