"use client";
import { L } from "@/lib/i18n";

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

export type ConfirmOptions = {
  title: string;
  /** 補足の説明。なければ出さない。 */
  body?: string;
  confirmLabel: string;
  cancelLabel?: string;
};

type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>;

const ConfirmContext = createContext<ConfirmFn | null>(null);

// ブラウザ標準の confirm() の代わりに、アプリの見た目に合わせた確認ダイアログを出す。
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState<ConfirmOptions | null>(null);
  const resolver = useRef<((ok: boolean) => void) | null>(null);
  const returnFocus = useRef<HTMLElement | null>(null);

  const confirm = useCallback<ConfirmFn>((options) => {
    // 開いたままもう一度呼ばれたら、前の問いは「いいえ」で閉じる。
    resolver.current?.(false);
    // autoFocus でフォーカスが移る前に、戻り先を覚える。
    returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setOpen(options);
    return new Promise<boolean>((resolve) => {
      resolver.current = resolve;
    });
  }, []);

  const answer = useCallback((ok: boolean) => {
    resolver.current?.(ok);
    resolver.current = null;
    setOpen(null);
  }, []);

  const dialogRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    // 開く前のフォーカスを覚え、閉じたら戻す。Tab はダイアログの中だけを回す
    // （キーボードだけで取消・購入の確認を完了できるようにする。WCAG 2.2 AA 2.1.2・2.4.3）。
    const previous = returnFocus.current;
    // 初期フォーカスは安全側（やめる）。autoFocus だけに頼らず明示的に移す。
    const initial = dialogRef.current?.querySelectorAll<HTMLElement>("button:not([disabled])");
    initial?.[initial.length - 1]?.focus({ preventScroll: true });
    function onKey(event: KeyboardEvent) {
      if (event.key === "Escape") {
        answer(false);
        return;
      }
      if (event.key !== "Tab" || !dialogRef.current) return;
      const focusable = dialogRef.current.querySelectorAll<HTMLElement>("button:not([disabled])");
      if (focusable.length === 0) return;
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (![...focusable].includes(document.activeElement as HTMLElement)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
      } else if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    }
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      if (previous instanceof HTMLElement && previous.isConnected) previous.focus({ preventScroll: true });
    };
  }, [open, answer]);

  const value = useMemo(() => confirm, [confirm]);

  return (
    <ConfirmContext.Provider value={value}>
      {children}
      {open ? (
        <div
          className="fixed inset-0 z-[100] flex items-center justify-center bg-black/50 px-6"
          role="presentation"
          onClick={(event) => {
            if (event.target === event.currentTarget) answer(false);
          }}
        >
          <div
            ref={dialogRef}
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="confirm-dialog-title"
            aria-describedby={open.body ? "confirm-dialog-desc" : undefined}
            className="w-full max-w-sm space-y-4 rounded-2xl border border-white/20 bg-slate-900 p-5 text-white shadow-xl"
          >
            <h2 id="confirm-dialog-title" className="text-lg font-bold">
              {open.title}
            </h2>
            {open.body ? (
              <p id="confirm-dialog-desc" className="text-sm text-slate-300">
                {open.body}
              </p>
            ) : null}
            <div className="flex flex-col gap-2">
              <button
                type="button"
                onClick={() => answer(true)}
                className="h-11 rounded-full bg-blue-500 font-semibold text-pure-white transition active:scale-[0.98]"
              >
                {open.confirmLabel}
              </button>
              <button
                type="button"
                autoFocus
                onClick={() => answer(false)}
                className="h-11 rounded-full border border-white/25 text-slate-200 transition hover:bg-white/10 active:scale-[0.98]"
              >
                {open.cancelLabel ?? L("やめる")}
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </ConfirmContext.Provider>
  );
}

export function useConfirm() {
  const value = useContext(ConfirmContext);
  if (!value) throw new Error("ConfirmProvider is missing");
  return value;
}

// 通報の確認。どの画面でも同じ文言と見た目にする。
export function reportConfirmOptions(options: { title?: string; body?: string } = {}): ConfirmOptions {
  return {
    title: options.title ?? L("この内容を通報しますか？"),
    body: options.body ?? L("運営が内容を確認します。"),
    confirmLabel: L("通報する"),
  };
}

// 運営が投稿やコメントを非表示にするときの確認。戻す画面がないことを先に伝える。
export function hideConfirmOptions(noun: string): ConfirmOptions {
  return {
    title: L("{noun}を非表示にしますか？", { noun }),
    body: L("投稿者を含むすべての利用者から見えなくなります。画面からは元に戻せません。"),
    confirmLabel: L("非表示にする"),
  };
}

// 削除はブラウザ標準の confirm() を使わず、どの画面でも同じ確認画面を出す。
// モバイルのアプリ内ブラウザでも操作が途切れず、誤操作も防げる。
export function deleteConfirmOptions(noun: string): ConfirmOptions {
  return {
    title: L("{noun}を削除しますか？", { noun }),
    body: L("この操作は取り消せません。"),
    confirmLabel: L("削除する"),
  };
}
