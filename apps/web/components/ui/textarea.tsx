import { cn } from "@/lib/utils";
import type { Ref, TextareaHTMLAttributes } from "react";

export function Textarea({
  className,
  ref,
  ...props
}: TextareaHTMLAttributes<HTMLTextAreaElement> & { ref?: Ref<HTMLTextAreaElement> }) {
  return (
    <textarea
      ref={ref}
      className={cn(
        "w-full min-w-0 max-w-full rounded-md border border-white/25 glass bg-white/10 px-3 py-2 text-base text-slate-100 outline-none placeholder:text-slate-300 focus:border-blue-400",
        className,
      )}
      {...props}
    />
  );
}
