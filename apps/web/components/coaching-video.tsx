"use client";

import { useCallback, useRef, useState, type ComponentPropsWithoutRef } from "react";
import { VideoStepControls } from "@/components/video-step-controls";
import { L } from "@/lib/i18n";

// 再生できなかった時だけ期限を確認する。通常の署名URLや通信障害を期限切れと表示しない。
export function expiredVideoLink(src: string, now = Date.now()) {
  const match = /[?&]__cld_token__=exp=(\d+)~/.exec(src);
  return !!match && Number(match[1]) * 1000 <= now;
}

// ダブルタップ／ダブルクリックでの10秒スキップ（ブラウザ標準コントロールの仕様）を止める（本体 #2092）。
// 2回目のタップを preventDefault して再生位置を動かさない。下端のコントロール帯（シークバー等）への
// タップは対象外にして、通常の操作はそのまま使えるようにする。
const doubleTapWindowMs = 350;
const doubleTapDistancePx = 48;
const controlsBandPx = 56;

// stepControls を付けた画面だけ、動画の下にスロー再生・コマ送りを出す（コーチが選手のフォームを見る画面など）。
// 管理画面・一覧の小さい動画などでは付けない。wrapperClassName は、そのとき動画と操作をまとめる枠の幅に使う。
type CoachingVideoProps = ComponentPropsWithoutRef<"video"> & { src?: string; stepControls?: boolean; wrapperClassName?: string };

export function CoachingVideo({ src, onError, onDoubleClick, onTouchEnd, className, stepControls = false, wrapperClassName, ...props }: CoachingVideoProps) {
  const [expired, setExpired] = useState<string>();
  const [videoElement, setVideoElement] = useState<HTMLVideoElement | null>(null);
  const lastTap = useRef<{ time: number; x: number; y: number } | null>(null);
  const videoRef = useCallback((node: HTMLVideoElement | null) => {
    if (node?.error && src && expiredVideoLink(src)) setExpired(src);
    setVideoElement(node);
  }, [src]);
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
  const video = (
    <video
      {...props}
      src={src}
      className={`${className ?? ""} [touch-action:manipulation]`.trim()}
      ref={videoRef}
      onError={(event) => {
        if (src && expiredVideoLink(src)) setExpired(src);
        onError?.(event);
      }}
      onDoubleClick={(event) => {
        event.preventDefault();
        onDoubleClick?.(event);
      }}
      onTouchEnd={(event) => {
        const touch = event.changedTouches[0];
        if (touch) {
          const rect = event.currentTarget.getBoundingClientRect();
          const inControlsBand = rect.height > 0 && touch.clientY - rect.top > rect.height - controlsBandPx;
          const now = Date.now();
          const prev = lastTap.current;
          if (!inControlsBand && prev && now - prev.time <= doubleTapWindowMs
            && Math.hypot(touch.clientX - prev.x, touch.clientY - prev.y) <= doubleTapDistancePx) {
            event.preventDefault();
            lastTap.current = null;
          } else {
            lastTap.current = inControlsBand ? null : { time: now, x: touch.clientX, y: touch.clientY };
          }
        }
        onTouchEnd?.(event);
      }}
    />
  );
  if (!stepControls) return video;
  return (
    <div className={`min-w-0 space-y-1 ${wrapperClassName ?? ""}`.trim()}>
      {video}
      <VideoStepControls video={videoElement} />
    </div>
  );
}
