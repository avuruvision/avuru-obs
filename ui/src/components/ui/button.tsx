import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/cn";

export const buttonVariants = cva(
  "inline-flex items-center justify-center gap-1.5 rounded-lg font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary disabled:pointer-events-none disabled:opacity-50",
  {
    variants: {
      variant: {
        primary: "bg-primary text-primary-content hover:opacity-90",
        secondary:
          "border border-neutral bg-base-200 text-base-content hover:bg-base-300",
        ghost: "text-base-content/70 hover:bg-base-300 hover:text-base-content",
        danger: "bg-error text-error-content hover:opacity-90",
      },
      size: {
        sm: "h-7 px-2.5 text-xs",
        // Same as sm on a desktop pointer; 44 px high below lg, where a finger
        // is the pointer (WCAG 2.2 target size). Use for row actions.
        touch: "h-7 px-2.5 text-xs max-lg:h-11 max-lg:px-3",
        md: "h-9 px-4 text-sm",
        icon: "h-8 w-8",
      },
    },
    defaultVariants: { variant: "secondary", size: "md" },
  },
);

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {}

export function Button({ className, variant, size, ...props }: ButtonProps) {
  return (
    <button className={cn(buttonVariants({ variant, size }), className)} {...props} />
  );
}
