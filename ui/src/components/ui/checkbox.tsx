import { cn } from "@/lib/cn";

// The one checkbox. The label is the touch target: 44 px high below lg, where a
// finger is the pointer, and compact on a desktop pointer. With no children the
// box sits alone in a cell and `aria-label` names it; the label still carries
// the target size.
export function Checkbox({
  children,
  className,
  inputClassName,
  title,
  ...props
}: Omit<React.InputHTMLAttributes<HTMLInputElement>, "type"> & {
  inputClassName?: string;
}) {
  return (
    <label
      title={title}
      className={cn(
        "inline-flex cursor-pointer items-center gap-1.5 max-lg:min-h-11",
        !children && "max-lg:min-w-11 max-lg:justify-center",
        className,
      )}
    >
      <input type="checkbox" className={cn("accent-primary max-lg:size-5", inputClassName)} {...props} />
      {children}
    </label>
  );
}
