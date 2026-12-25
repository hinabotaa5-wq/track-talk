"use client";

import { useState } from "react";
import { CharCounter } from "@/components/text-length";
import { cn } from "@/lib/utils";
import type { Ref, TextareaHTMLAttributes } from "react";

export function Textarea({
  className,
  ref,
  perLine,
  charLimit,
  ...props
}: TextareaHTMLAttributes<HTMLTextAreaElement> & { perLine?: boolean; charLimit?: number; ref?: Ref<HTMLTextAreaElement> }) {
  const [draft, setDraft] = useState(String(props.defaultValue ?? ""));
  const text = String(props.value ?? draft);
  const values = perLine ? text.split("\n") : [text];
  return (<>
    <textarea
      ref={ref}
      className={cn(
        "w-full min-w-0 max-w-full rounded-md border border-white/25 glass bg-white/10 px-3 py-2 text-base text-slate-100 outline-none placeholder:text-slate-300 focus:border-blue-400",
        className,
      )}
      {...props}
      onInput={e => {
        if (charLimit && props.value === undefined) setDraft(e.currentTarget.value);
        props.onInput?.(e);
      }}
      data-char-limit={charLimit} data-per-line={perLine}
      aria-invalid={charLimit && values.some(v => [...v.trim()].length > charLimit) ? true : props["aria-invalid"]}
    />
    {charLimit != null && values.map((value, i) => <CharCounter key={i} value={value} max={charLimit} />)}
  </>);
}
