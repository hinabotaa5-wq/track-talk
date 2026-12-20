"use client";

import Link, { useLinkStatus } from "next/link";
import { useEffect, useId, useState, type ComponentProps, type ReactNode } from "react";
import { afterStartup } from "@/lib/after-startup";
import { markLinkPending, useIsLinkPending } from "@/lib/pending-link";

// 開いている途中のリンクは、指定した待ち時間を超えたら文字とアイコンを薄い空色にする。
// 読み込み中のアニメーションはアイコンではなく画面に出す(ScreenLoader)。
function TabContent({ id, children, delay }: { id: string; children: ReactNode; delay: number }) {
  const { pending: linkPending } = useLinkStatus();
  const markedPending = useIsLinkPending(id);
  const waiting = markedPending || linkPending;
  const [delayed, setDelayed] = useState(false);
  useEffect(() => {
    if (!waiting || delay === 0) return;
    const timer = setTimeout(() => setDelayed(true), delay);
    return () => { clearTimeout(timer); setDelayed(false); };
  }, [waiting, delay]);
  const pending = waiting && (delay === 0 || delayed);
  return (
    <span aria-busy={pending || undefined} className={`contents ${pending ? "[&>*]:text-blue-300" : ""}`}>
      {children}
    </span>
  );
}

// 起動時の通信を優先し、空き時間か操作の気配があった時点でタブを準備する。
// eagerPrefetch は、起動が済んだ画面（コーチメニューのタイルなど）で最初から先読みする入口に使う。
// タイル先はログイン必須範囲で動的描画のため、通常の先読みでは画面の中身が用意されず、
// タップしてからサーバー往復が始まって反応が遅く感じられる（#2102）。prefetch={true} と組み合わせる。
export function MainTabLink({ children, prefetch = null, pendingDelay = 0, eagerPrefetch = false, ...props }: ComponentProps<typeof Link> & { pendingDelay?: number; eagerPrefetch?: boolean }) {
  const id = useId();
  const [ready, setReady] = useState(eagerPrefetch);
  useEffect(() => afterStartup(() => setReady(true)), []);
  return (
    <Link
      {...props}
      data-pending-link=""
      data-screen-loader=""
      data-pending-delay={pendingDelay || undefined}
      prefetch={ready ? prefetch : false}
      onNavigate={(event) => { props.onNavigate?.(event); markLinkPending(id, typeof props.href === "string" ? props.href : props.href.pathname ?? ""); }}
      onPointerEnter={(event) => { setReady(true); props.onPointerEnter?.(event); }}
      onPointerDown={(event) => { setReady(true); props.onPointerDown?.(event); }}
      onFocus={(event) => { setReady(true); props.onFocus?.(event); }}
    >
      <TabContent id={id} delay={pendingDelay}>{children}</TabContent>
    </Link>
  );
}
