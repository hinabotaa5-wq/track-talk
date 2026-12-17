"use client";

import { useState, type ComponentPropsWithoutRef } from "react";
import { L } from "@/lib/i18n";

// 再生できなかった時だけ期限を確認する。通常の署名URLや通信障害を期限切れと表示しない。
export function expiredVideoLink(src: string, now = Date.now()) {
  const match = /[?&]__cld_token__=exp=(\d+)~/.exec(src);
  return !!match && Number(match[1]) * 1000 <= now;
}

export function CoachingVideo({ src, onError, ...props }: ComponentPropsWithoutRef<"video"> & { src?: string }) {
  const [expired, setExpired] = useState<string>();
  if (src && src === expired) {
    return (
      <div role="alert" className="min-w-0 max-w-full space-y-2 rounded-lg border p-3 text-sm break-words">
        <p>{L("動画リンクの有効期限が切れました。入力中の内容を保存してから、ページを再読み込みしてください。")}</p>
        <button type="button" className="rounded-lg border px-3 py-2 font-semibold" onClick={() => window.location.reload()}>
          {L("再読み込みして動画を開く")}
        </button>
      </div>
    );
  }
  return (
    <video
      {...props}
      src={src}
      ref={(node) => {
        if (node?.error && src && expiredVideoLink(src)) setExpired(src);
      }}
      onError={(event) => {
        if (src && expiredVideoLink(src)) setExpired(src);
        onError?.(event);
      }}
    />
  );
}
