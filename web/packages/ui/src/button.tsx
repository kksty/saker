import * as React from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@cyber/theme'

const buttonVariants = cva(
  'inline-flex select-none items-center justify-center whitespace-nowrap rounded-md text-ui font-medium ring-offset-background transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-40',
  {
    variants: {
      variant: {
        default: 'bg-primary-solid text-primary-foreground hover:bg-primary-solid-hover',
        destructive: 'bg-destructive text-destructive-foreground hover:bg-destructive/90',
        outline: 'border border-border bg-transparent text-ink hover:border-ink-3/40 hover:bg-surface-2',
        secondary: 'bg-secondary text-secondary-foreground hover:bg-accent',
        ghost: 'text-ink-2 hover:bg-surface-2 hover:text-ink',
        link: 'text-primary underline-offset-4 hover:underline',
        soft: 'bg-primary/12 text-primary hover:bg-primary/18',
      },
      size: {
        default: 'h-[var(--saker-control,36px)] gap-2 px-3.5 py-2',
        sm: 'h-[var(--saker-control-sm,32px)] gap-1.5 rounded-md px-3 text-ui',
        xs: 'h-6 gap-1 rounded px-2 text-[11px]',
        lg: 'h-11 gap-2 rounded-lg px-5',
        icon: 'h-[var(--saker-control,36px)] w-[var(--saker-control,36px)]',
        'icon-sm': 'h-[var(--saker-control-sm,32px)] w-[var(--saker-control-sm,32px)]',
        'icon-xs': 'h-7 w-7',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  }
)

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean
  active?: boolean
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, active = false, asChild = false, ...props }, ref) => {
    const Comp = asChild ? Slot : 'button'
    return (
      <Comp
        className={cn(
          buttonVariants({ variant, size }),
          active && 'bg-primary/10 text-primary hover:bg-primary/10 hover:text-primary',
          className,
        )}
        ref={ref}
        aria-pressed={active || undefined}
        {...props}
      />
    )
  }
)
Button.displayName = 'Button'

export { Button, buttonVariants }
