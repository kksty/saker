import * as React from 'react'
import * as PopoverPrimitive from '@radix-ui/react-popover'
import { cn } from '@cyber/theme'

export const TOUCH_CLICK_GUARD_MS = 700

interface PopoverState {
  open: boolean
  onToggle: (next: boolean) => void
}

const PopoverStateContext = React.createContext<PopoverState | null>(null)

function Popover({
  open,
  defaultOpen,
  onOpenChange,
  ...props
}: React.ComponentPropsWithoutRef<typeof PopoverPrimitive.Root>) {
  const [uncontrolled, setUncontrolled] = React.useState(Boolean(defaultOpen))
  const value = open ?? uncontrolled
  const set = React.useCallback(
    (next: boolean) => {
      if (open === undefined) setUncontrolled(next)
      onOpenChange?.(next)
    },
    [open, onOpenChange],
  )
  const state = React.useMemo(() => ({ open: value, onToggle: set }), [value, set])
  return (
    <PopoverStateContext.Provider value={state}>
      <PopoverPrimitive.Root {...props} open={value} onOpenChange={set} />
    </PopoverStateContext.Provider>
  )
}

const PopoverTrigger = React.forwardRef<
  React.ElementRef<typeof PopoverPrimitive.Trigger>,
  React.ComponentPropsWithoutRef<typeof PopoverPrimitive.Trigger>
>(({ onPointerDown, onClick, ...props }, ref) => {
  const state = React.useContext(PopoverStateContext)
  const touchAt = React.useRef(0)

  return (
    <PopoverPrimitive.Trigger
      ref={ref}
      {...props}
      onPointerDown={(event) => {
        onPointerDown?.(event)
        if (event.pointerType !== 'touch' || !state) return
        touchAt.current = Date.now()
        state.onToggle(!state.open)
      }}
      onClick={(event) => {
        if (Date.now() - touchAt.current < TOUCH_CLICK_GUARD_MS) {
          event.preventDefault()
          return
        }
        onClick?.(event)
      }}
    />
  )
})
PopoverTrigger.displayName = 'PopoverTrigger'

const PopoverClose = PopoverPrimitive.Close

const PopoverContent = React.forwardRef<
  React.ElementRef<typeof PopoverPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof PopoverPrimitive.Content>
>(({ className, align = 'center', sideOffset = 4, ...props }, ref) => (
  <PopoverPrimitive.Portal>
    <PopoverPrimitive.Content
      ref={ref}
      align={align}
      sideOffset={sideOffset}
      className={cn(
        'z-50 w-72 rounded-lg border border-hairline bg-popover p-3 text-popover-foreground shadow-elevated outline-none data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 data-[side=bottom]:slide-in-from-top-2 data-[side=left]:slide-in-from-right-2 data-[side=right]:slide-in-from-left-2 data-[side=top]:slide-in-from-bottom-2',
        className
      )}
      {...props}
    />
  </PopoverPrimitive.Portal>
))
PopoverContent.displayName = PopoverPrimitive.Content.displayName

export { Popover, PopoverTrigger, PopoverClose, PopoverContent }
