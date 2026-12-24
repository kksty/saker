import { CircleStop } from 'lucide-react'
import { Button } from '@cyber/ui'
import { cn } from '@cyber/theme'

export function StopIntentButton({
  title,
  onStop,
  className,
  alwaysShowLabel = false,
}: {
  title: string
  onStop: () => void
  className?: string
  alwaysShowLabel?: boolean
}) {
  return (
    <Button
      type="button"
      size="xs"
      variant="ghost"
      className={cn(
        'group/stop shrink-0 px-1.5 text-ink-3 hover:bg-destructive/10 hover:text-destructive',
        className,
      )}
      aria-label="停放意图：写清理由后移出工作视图"
      title={`停放「${title}」：正在跑的 run 会先取消再停放，理由必填`}
      onClick={onStop}
    >
      <CircleStop className="h-4 w-4" aria-hidden="true" />
      {alwaysShowLabel ? (
        <span className="text-[11px]">停放</span>
      ) : (
        <>
          <span className="text-[11px] sm:hidden">停放</span>
          <span className="hidden text-[11px] sm:group-hover/stop:inline">停放</span>
        </>
      )}
    </Button>
  )
}
