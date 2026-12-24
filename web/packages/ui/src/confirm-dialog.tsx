import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogTitle, DialogDescription } from './dialog'
import { Button } from './button'

export interface ConfirmOptions {
  title?: string
  description?: ReactNode
  confirmLabel?: string
  cancelLabel?: string
  closeLabel?: string
  destructive?: boolean
}

export interface ConfirmLabels {
  title?: string
  confirm?: string
  cancel?: string
  close?: string
}

const DEFAULT_LABELS: Required<ConfirmLabels> = {
  title: 'Please confirm',
  confirm: 'Confirm',
  cancel: 'Cancel',
  close: 'Close',
}

type ConfirmFn = (opts?: ConfirmOptions) => Promise<boolean>

const ConfirmContext = createContext<ConfirmFn | null>(null)

export function ConfirmProvider({ children, labels }: { children: ReactNode; labels?: ConfirmLabels }) {
  const [open, setOpen] = useState(false)
  const [opts, setOpts] = useState<ConfirmOptions>({})
  const resolver = useRef<((v: boolean) => void) | null>(null)
  const l = useMemo(() => ({ ...DEFAULT_LABELS, ...labels }), [labels])

  const confirm = useCallback<ConfirmFn>((next = {}) => {
    setOpts(next)
    setOpen(true)
    return new Promise<boolean>((resolve) => {
      resolver.current = resolve
    })
  }, [])

  const settle = useCallback((value: boolean) => {
    setOpen(false)
    resolver.current?.(value)
    resolver.current = null
  }, [])

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <Dialog open={open} onOpenChange={(next) => { if (!next) settle(false) }}>
        <DialogContent className="max-w-md" closeLabel={opts.closeLabel || l.close}>
          <DialogHeader>
            <DialogTitle>{opts.title || l.title}</DialogTitle>
            {opts.description != null && (
              <DialogDescription className="whitespace-pre-line leading-relaxed">
                {opts.description}
              </DialogDescription>
            )}
          </DialogHeader>
          <DialogFooter className="mt-2 gap-2">
            <Button type="button" variant="outline" onClick={() => settle(false)}>
              {opts.cancelLabel || l.cancel}
            </Button>
            <Button
              type="button"
              variant={opts.destructive ? 'destructive' : 'default'}
              onClick={() => settle(true)}
            >
              {opts.confirmLabel || l.confirm}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </ConfirmContext.Provider>
  )
}

export function useConfirm(): ConfirmFn {
  const ctx = useContext(ConfirmContext)
  if (!ctx) throw new Error('useConfirm must be used within a ConfirmProvider')
  return ctx
}
