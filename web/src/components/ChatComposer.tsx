import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import {
  Button,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Spinner,
  Textarea,
  ToggleGroup,
  ToggleGroupItem,
} from '@cyber/ui'
import { readViewMemory, writeViewMemory } from '@/lib/view-memory'
import { useSessionState } from '@/lib/session-state'
import { api } from '@/lib/api'
import {
  directiveErrorMessage,
  directiveFingerprint,
  directiveKeyFor,
  directiveReceipt,
  directiveRequest,
  oneShotDirections,
  randomRequestKey,
  runningDirectionsHint,
  type DirectiveDraft,
} from '@/lib/directive'
import { statusLabel } from '@/lib/format'
import { usePoll } from '@/lib/hooks'
import type { DirectiveResponse, DirectiveTarget, Intent } from '@/lib/types'

const pending = new Map<string, Promise<DirectiveResponse>>()

type ComposerProps = {
  onSent: (result: DirectiveResponse) => void
  paused: boolean
  runningExecutors: number
  autoFocus?: boolean
  compact?: boolean
  recipient?: Intent | 'commander'
}

export function ChatComposer(props: ComposerProps) {
  if (props.recipient) {
    const id = props.recipient === 'commander' ? 'commander' : props.recipient.id
    return <Composer key={id} {...props} storage={`workbench.draft.${id}`} />
  }
  return <SelectableComposer {...props} />
}

function SelectableComposer(props: ComposerProps) {
  const intents = usePoll(api.intents, 8000)
  return <Composer {...props} intents={intents} storage="composer" />
}

function Composer({ onSent, paused, runningExecutors, autoFocus = false, compact = false, recipient, storage, intents }: ComposerProps & {
  storage: string
  intents?: { data?: Intent[]; error?: string }
}) {
  const [savedTarget, setTarget] = useSessionState<DirectiveTarget>('composer.target', 'commander')
  const [savedID, setIntentID] = useSessionState('composer.intentID', '')
  const target = recipient ? (recipient === 'commander' ? 'commander' : 'intent') : savedTarget
  const intentID = recipient ? (recipient === 'commander' ? '' : recipient.id) : savedID
  const textKey = `${storage}.text`
  const requestKey = `${storage}.request`
  const [text, setText] = useSessionState(textKey, '')
  const draftScope = `draft:${window.location.pathname}`
  const pendingID = JSON.stringify([draftScope, storage])
  const [busy, setBusy] = useState(() => pending.has(pendingID))
  const [error, setError] = useState('')
  const [receipt, setReceipt] = useState('')

  const directions = useMemo(() => oneShotDirections(intents?.data ?? []), [intents?.data])
  const selected = recipient && recipient !== 'commander' ? recipient : target === 'intent' ? directions.find((i) => i.id === intentID) : undefined

  useEffect(() => {
    if (!intents?.data || intents?.error || target !== 'intent' || !intentID) return
    if (!directions.some((i) => i.id === intentID)) setIntentID('')
  }, [target, intentID, directions, intents?.data, intents?.error])

  const [savedKey, setSavedKey] = useSessionState(requestKey, { fingerprint: '', key: '' })
  const keyRef = useRef(savedKey)
  const active = useRef(true)
  const observed = useRef<Promise<DirectiveResponse>>()
  useLayoutEffect(() => {
    active.current = true
    const request = pending.get(pendingID)
    if (request && request !== observed.current) void receive(request, text.trim())
    return () => {
      active.current = false
    }
  }, [])

  function chooseTarget(next: DirectiveTarget) {
    if (busy) return
    setTarget(next)
    setError('')
    setReceipt('')
  }

  function hint(): string {
    if (target === 'commander') {
      return paused
        ? '项目已暂停：消息会排队，点「继续项目」后由指挥官的下一轮读取。'
        : `只影响指挥官下一轮决策；要加意图、加资产或放宽范围，就发在这里。${runningDirectionsHint(runningExecutors)}。`
    }
    if (selected) {
      return `只送达这个意图（${statusLabel(selected.status)}）：正在跑就插话，否则排到它下一轮；同时上报指挥官裁决。`
    }
    return '只送达选中的意图；同时上报指挥官裁决。'
  }

  async function send() {
    const content = text.trim()
    if (!content || busy || pending.has(pendingID)) return
    if (target === 'intent' && !intentID) {
      setError('先选一个意图再下发')
      return
    }
    const draft: DirectiveDraft = {
      text: content,
      target,
      intentID: target === 'intent' ? intentID : '',
    }
    keyRef.current = directiveKeyFor(keyRef.current, directiveFingerprint(draft), randomRequestKey)
    setSavedKey(keyRef.current)
    setBusy(true)
    setError('')
    setReceipt('')
    const body = directiveRequest(draft, keyRef.current.key)
    const request = api.directive(body)
    pending.set(pendingID, request)
    await receive(request, content)
  }

  async function receive(request: Promise<DirectiveResponse>, content: string) {
    observed.current = request
    try {
      const result = await request
      if (!active.current) {
        const stored = readViewMemory<{ key: string }>(draftScope, requestKey)
        const sameTarget = recipient !== undefined || (
          (readViewMemory<string>(draftScope, 'composer.target') ?? 'commander') === target &&
          (target !== 'intent' || readViewMemory<string>(draftScope, 'composer.intentID') === intentID)
        )
        if (sameTarget && stored?.key === keyRef.current.key &&
            readViewMemory<string>(draftScope, textKey)?.trim() === content) {
          writeViewMemory(draftScope, textKey, '')
          writeViewMemory(draftScope, requestKey, { fingerprint: '', key: '' })
        }
        return
      }
      setReceipt(directiveReceipt(result))
      setText('')
      keyRef.current = { fingerprint: '', key: '' }
      setSavedKey(keyRef.current)
      onSent(result)
    } catch (e) {
      if (active.current) setError(directiveErrorMessage(e))
    } finally {
      if (pending.get(pendingID) === request) pending.delete(pendingID)
      if (active.current) setBusy(false)
    }
  }

  const choiceClass = compact ? 'h-7 px-1.5 text-[10.5px]' : 'h-8 px-2 text-[11px]'
  const sendFromKeyboard = (e: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    const native = e.nativeEvent
    if (e.key === 'Enter' && !e.shiftKey && !native.isComposing && native.keyCode !== 229) {
      e.preventDefault()
      void send()
    }
  }
  const placeholder = target === 'commander'
    ? '例如：这台机器的日志审计也在范围内；订阅可以测；先补 /api 的授权模型。'
    : '例如：这个意图先停在只读验证；portal.example 主站也在范围内。'
  const label = target === 'commander' ? '发给指挥官' : '发给意图'

  const targetPicker = (
    <ToggleGroup value={target} onValueChange={(value) => chooseTarget(value as DirectiveTarget)} disabled={busy} ariaLabel="下发对象">
      <ToggleGroupItem value="commander" className={choiceClass}>指挥官</ToggleGroupItem>
      <ToggleGroupItem value="intent" className={choiceClass}>某个意图</ToggleGroupItem>
    </ToggleGroup>
  )

  const directionPicker = target === 'intent' && (
    <div className="space-y-1.5">
      <Select
        value={intentID || undefined}
        onValueChange={(value) => setIntentID(value)}
        disabled={busy || directions.length === 0}
      >
        <SelectTrigger className={compact ? 'h-7 text-[11px]' : 'h-8 text-[12px]'} aria-label="选择下发意图">
          <SelectValue placeholder={directions.length > 0 ? '选择意图' : '没有可选意图'} />
        </SelectTrigger>
        <SelectContent className="max-w-[calc(100vw-2rem)]">
          {directions.map((intent) => (
            <SelectItem key={intent.id} value={intent.id} className="text-[12px]">
              <span className="truncate">{intent.title}</span>
              <span className="ml-1.5 font-mono text-[11px] text-ink-3">{intent.id.slice(0, 12)}</span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {selected && (
        <div className="flex flex-wrap items-center gap-x-2 text-[11px] text-ink-3">
          <span className="font-mono">{selected.id}</span>
          <span>{statusLabel(selected.status)}</span>
        </div>
      )}
    </div>
  )

  const hintLine = (
    <p id="composer-hint" className={compact ? 'text-[10.5px] leading-4 text-ink-3' : 'text-[11px] leading-4 text-ink-3'}>
      {hint()}
    </p>
  )

  const tail = (
    <>
      {error && (
        <div role="alert" className="text-[11px] leading-4 text-destructive">
          {error}
        </div>
      )}
      {receipt && (
        <p data-directive-receipt className={compact ? 'text-[11px] leading-5 text-ink-2' : 'text-[12px] leading-5 text-ink-2'}>
          {receipt}
        </p>
      )}
    </>
  )

  if (recipient) {
    return (
      <div className="rounded-2xl border border-input bg-card px-3.5 py-2.5 shadow-sm focus-within:border-info/70 focus-within:ring-2 focus-within:ring-info/10 dark:bg-surface-2" data-directive-composer>
        <Textarea rows={2} value={text} disabled={busy} maxLength={4000}
          onChange={e => setText(e.target.value)} onKeyDown={sendFromKeyboard}
          aria-label={label} placeholder="写消息，Shift + Enter 换行"
          className="min-h-10 resize-none border-0 bg-transparent p-0 text-sm shadow-none focus-visible:ring-0" />
        <div className="flex items-center gap-2 text-xs text-ink-3">
          <span className="min-w-0 flex-1 truncate" title={selected ? `${selected.title} · ${selected.id}` : '指挥官'}>
            发给 <span className="font-medium text-ink-2">{selected ? selected.title || selected.id : '指挥官'}</span>
          </span>
          {text.length > 0 && <span className="saker-nums">{text.length}/4000</span>}
          <Button size="sm" className="rounded-full px-4 disabled:bg-surface-3 disabled:text-ink-3 disabled:opacity-100" disabled={busy || !text.trim()} onClick={() => void send()}>{busy ? '发送中…' : '发送'}</Button>
        </div>
        <p className="mt-0.5 text-[11px] text-ink-3">{selected ? '消息同时上报指挥官。' : paused ? '项目已暂停，消息将排队等候。' : '指挥官将在下一轮收到消息。'}</p>
        {tail}
      </div>
    )
  }

  if (compact) {
    return (
      <div className="shrink-0 space-y-1.5 px-3 py-2.5 sm:px-6" data-directive-composer data-compact="true">
        <div className="flex items-end gap-2">
          <Textarea
            rows={2}
            value={text}
            disabled={busy}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={sendFromKeyboard}
            maxLength={4000}
            autoFocus={autoFocus}
            enterKeyHint="send"
            aria-describedby="composer-hint"
            placeholder={target === 'commander' ? '给指挥官写消息…' : '给选中的意图写消息…'}
            className="h-12 min-h-[44px] min-w-0 flex-1 text-base leading-relaxed placeholder:text-ink-2 @sm:h-auto sm:text-[12px]"
            aria-label="下发内容"
          />
          <Button
            size="sm"
            className="mb-0.5 shrink-0"
            disabled={busy || !text.trim() || (target === 'intent' && !intentID)}
            onClick={() => void send()}
          >
            {busy && <Spinner size="sm" className="text-primary-foreground" />}
            {busy ? '处理中…' : label}
          </Button>
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <div className="flex items-center gap-1.5">
            <span className="text-[10px] text-ink-3">对象</span>
            {targetPicker}
          </div>
          <span className="saker-nums ml-auto font-mono text-[10px] text-ink-3">{text.trim().length}/4000</span>
        </div>
        {directionPicker}
        {hintLine}
        {tail}
      </div>
    )
  }

  return (
    <div className="shrink-0 space-y-2 p-3" data-directive-composer>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[10.5px] text-ink-3">对象</span>
          {targetPicker}
        </div>
        <span className="text-[11px] text-ink-3">给指挥官的会进入它下一轮；给意图的只到那个意图</span>
      </div>
      {directionPicker}
      <Textarea
        rows={2}
        value={text}
        disabled={busy}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={sendFromKeyboard}
        maxLength={4000}
        autoFocus={autoFocus}
        enterKeyHint="send"
        aria-describedby="composer-hint"
        placeholder={placeholder}
        className="min-h-[56px] text-[12px] leading-relaxed placeholder:text-ink-2"
        aria-label="下发内容"
      />
      <div className="flex items-center gap-2">
        <span className="saker-nums font-mono text-[11px] text-ink-3">
          {text.trim().length}/4000 · Enter 发送，Shift+Enter 换行
        </span>
        <Button
          size="sm"
          className="ml-auto shrink-0"
          disabled={busy || !text.trim() || (target === 'intent' && !intentID)}
          onClick={() => void send()}
        >
          {busy && <Spinner size="sm" className="text-primary-foreground" />}
          {busy ? '处理中…' : label}
        </Button>
      </div>
      {hintLine}
      {tail}
    </div>
  )
}
