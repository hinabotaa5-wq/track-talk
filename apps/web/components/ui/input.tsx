"use client";

import { useState } from "react";
import { CharCounter } from "@/components/text-length";
import { cn } from "@/lib/utils";
import type { InputHTMLAttributes } from "react";

export function Input({ className, charLimit, hideCounter, ...props }: InputHTMLAttributes<HTMLInputElement> & { charLimit?: number; hideCounter?: boolean }) {
  const [draft, setDraft] = useState(String(props.defaultValue ?? ""));
  const text = String(props.value ?? draft);
  return (<>
    <input
      className={cn(
        "w-full min-w-0 max-w-full rounded-md border border-white/25 glass bg-white/10 px-3 py-2 text-base text-slate-100 outline-none placeholder:text-slate-300 focus:border-blue-400",
        className,
      )}
      {...props}
      onInput={e => {
        if (charLimit && props.value === undefined) setDraft(e.currentTarget.value);
        props.onInput?.(e);
      }}
      data-char-limit={charLimit}
      aria-invalid={charLimit && [...text.trim()].length > charLimit ? true : props["aria-invalid"]}
    />
    {/* メール欄は文字数カウンターを出さない（本体 #2551）。254文字の上限自体は data-char-limit・aria-invalid・各フォームの検証で残す。 */}
    {charLimit != null && props.type !== "email" && !hideCounter && <CharCounter value={text} max={charLimit} />}
  </>);
}
