import { Skeleton, SkeletonList } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { pageGutter } from './Page'

export function PageSkeleton() {
  return (
    <div className="flex h-full min-h-0 flex-col" aria-busy="true" aria-label="页面加载中">
      { }
      <div className={cn('saker-page-header flex shrink-0 items-center gap-3 border-b border-hairline py-3 sm:py-5', pageGutter)}>
        <div className="min-w-0 space-y-2">
          <Skeleton className="h-3 w-24" />
          <Skeleton className="h-7 w-28" />
          <Skeleton className="h-3.5 w-32 sm:w-72" />
        </div>
        <div className="ml-auto shrink-0">
          <Skeleton className="h-8 w-24" />
        </div>
      </div>
      { }
      <div className={cn('min-h-0 flex-1 overflow-hidden py-4 sm:py-5', pageGutter)}>
        <div className="grid grid-cols-1 gap-4 xl:grid-cols-3">
          {[0, 1, 2].map((index) => (
            <div key={index}>
              <Skeleton className="h-20 rounded-xl" />
            </div>
          ))}
        </div>
        <div className="mt-4">
          <div className="rounded-xl border border-hairline bg-card p-4">
            <SkeletonList count={5} />
          </div>
        </div>
      </div>
    </div>
  )
}
