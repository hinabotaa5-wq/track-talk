"use client";

import { useEffect, useState } from "react";
import { L } from "@/lib/i18n";

// 動画の下に置く再生位置スクラバー（注釈写真で止めたいコマを探すため）。
// ブラウザ標準コントロールは置き換えず、その下に足す。動画の取得・署名・期限の仕組みには触らない。
// 動画の下の操作ボタン（コマ送り・再生速度・全画面）は #2383 で削除した。拡大などは標準コントロールから使う。

// clampVideoTime は、指定位置を 0〜長さ に収めて返す。長さ不明のときは下限だけ守る。
export function clampVideoTime(seconds: number, duration: number) {
  const upper = Number.isFinite(duration) && duration > 0 ? duration : Number.POSITIVE_INFINITY;
  return Math.min(Math.max(0, seconds), upper);
}

// 動画要素への書き込みはここに集める（props の要素を直接書き換えない形にする）。
function seekVideo(video: HTMLVideoElement, seconds: number) {
  video.currentTime = seconds;
}

function formatTime(seconds: number) {
  const safe = Number.isFinite(seconds) && seconds > 0 ? seconds : 0;
  const minutes = Math.floor(safe / 60);
  const rest = safe - minutes * 60;
  return `${minutes}:${rest.toFixed(2).padStart(5, "0")}`;
}

export function VideoStepControls({
  video,
  className,
}: {
  video: HTMLVideoElement | null;
  className?: string;
}) {
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(Number.NaN);

  // 動画側の変化（再生・シーク・別の動画への切替）を表示に反映する。
  useEffect(() => {
    if (!video) return;
    const sync = () => {
      setTime(video.currentTime || 0);
      setDuration(video.duration);
    };
    sync();
    const events = ["timeupdate", "seeked", "seeking", "loadedmetadata", "durationchange", "emptied"] as const;
    for (const name of events) video.addEventListener(name, sync);
    return () => {
      for (const name of events) video.removeEventListener(name, sync);
    };
  }, [video]);

  const known = Number.isFinite(duration) && duration > 0;

  function seek(value: number) {
    if (!video || !known) return;
    const next = clampVideoTime(value, video.duration);
    seekVideo(video, next);
    setTime(next);
  }

  return (
    <div data-testid="video-step-controls" className={`flex items-center gap-2 ${className ?? ""}`.trim()}>
      <input
        type="range"
        data-testid="video-scrubber"
        aria-label={L("再生位置")}
        aria-valuetext={`${formatTime(time)} / ${formatTime(known ? duration : 0)}`}
        className="min-w-0 flex-1 accent-amber-300"
        min={0}
        max={known ? duration : 0}
        step="any"
        value={known ? Math.min(time, duration) : 0}
        disabled={!video || !known}
        onChange={(e) => seek(Number(e.target.value))}
      />
      <span className="shrink-0 text-[11px] tabular-nums text-slate-300">{formatTime(time)}</span>
    </div>
  );
}
