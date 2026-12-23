"use client";

import { useEffect, useState } from "react";
import { L } from "@/lib/i18n";

// 動画の下に置く、スロー再生・コマ送り・再生位置スクラバー・全画面ボタン（フォームを細かく見るため）。
// ブラウザ標準コントロールは置き換えず、その下に足す。動画の取得・署名・期限の仕組みには触らない。
// 動画の「1コマ」は配信側で決まらない（端末・形式で異なる）ため、30fps 相当の 1/30 秒を1コマとして動かす。

export const playbackRates = [0.25, 0.5, 1] as const;
export const frameStepSeconds = 1 / 30;

// stepVideoTime は、今の位置から delta 秒動かした先を 0〜長さ に収めて返す。長さ不明のときは下限だけ守る。
export function stepVideoTime(current: number, delta: number, duration: number) {
  const next = current + delta;
  const upper = Number.isFinite(duration) && duration > 0 ? duration : Number.POSITIVE_INFINITY;
  return Math.min(Math.max(0, next), upper);
}

// 動画要素への書き込みはここに集める（props の要素を直接書き換えない形にする）。
function applyRate(video: HTMLVideoElement, rate: number) {
  // 別の動画を読み込んでも速度が戻らないよう、既定値も合わせる。
  video.defaultPlaybackRate = rate;
  video.playbackRate = rate;
}

function seekVideo(video: HTMLVideoElement, seconds: number) {
  video.currentTime = seconds;
}

// 全画面化。標準 Fullscreen API が使えない iPhone Safari では、動画専用の
// webkitEnterFullscreen を使う。失敗しても画面はそのまま（標準メニューからは入れる）。
export function enterVideoFullscreen(video: HTMLVideoElement) {
  const webkit = (video as HTMLVideoElement & { webkitEnterFullscreen?: () => void }).webkitEnterFullscreen;
  try {
    if (typeof video.requestFullscreen === "function") {
      void video.requestFullscreen().catch(() => {
        try { webkit?.call(video); } catch { /* 全画面に入れなくても再生は続く */ }
      });
    } else {
      webkit?.call(video);
    }
  } catch { /* 全画面に入れなくても再生は続く */ }
}

function formatTime(seconds: number) {
  const safe = Number.isFinite(seconds) && seconds > 0 ? seconds : 0;
  const minutes = Math.floor(safe / 60);
  const rest = safe - minutes * 60;
  return `${minutes}:${rest.toFixed(2).padStart(5, "0")}`;
}

export function VideoStepControls({
  video,
  speed = true,
  scrubber = false,
  className,
}: {
  video: HTMLVideoElement | null;
  speed?: boolean;
  scrubber?: boolean;
  className?: string;
}) {
  const [rate, setRate] = useState(1);
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(Number.NaN);

  // 動画側の変化（再生・シーク・標準メニューでの速度変更・別の動画への切替）を表示に反映する。
  useEffect(() => {
    if (!video) return;
    const sync = () => {
      setTime(video.currentTime || 0);
      setDuration(video.duration);
      setRate(video.playbackRate || 1);
    };
    sync();
    const events = ["timeupdate", "seeked", "seeking", "loadedmetadata", "durationchange", "ratechange", "emptied"] as const;
    for (const name of events) video.addEventListener(name, sync);
    return () => {
      for (const name of events) video.removeEventListener(name, sync);
    };
  }, [video]);

  const known = Number.isFinite(duration) && duration > 0;

  function changeRate(next: number) {
    if (!video) return;
    applyRate(video, next);
    setRate(next);
  }

  function step(direction: -1 | 1) {
    if (!video) return;
    video.pause();
    const next = stepVideoTime(video.currentTime || 0, direction * frameStepSeconds, video.duration);
    seekVideo(video, next);
    setTime(next);
  }

  function seek(value: number) {
    if (!video || !known) return;
    const next = stepVideoTime(value, 0, video.duration);
    seekVideo(video, next);
    setTime(next);
  }

  const buttonClass = "min-h-9 min-w-9 rounded-full border border-white/25 px-2 text-xs font-semibold disabled:opacity-40";
  return (
    <div data-testid="video-step-controls" className={`space-y-1 ${className ?? ""}`.trim()}>
      {scrubber ? (
        <div className="flex items-center gap-2">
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
      ) : null}
      <div className="flex flex-wrap items-center justify-center gap-1">
        <button type="button" className={buttonClass} aria-label={L("1コマ戻す")} disabled={!video} onClick={() => step(-1)}>
          <span aria-hidden="true">◀︎|</span>
        </button>
        <button type="button" className={buttonClass} aria-label={L("1コマ進む")} disabled={!video} onClick={() => step(1)}>
          <span aria-hidden="true">|▶︎</span>
        </button>
        {speed ? (
          <span role="group" aria-label={L("再生速度")} className="flex items-center gap-1">
            {playbackRates.map((value) => (
              <button
                key={value}
                type="button"
                aria-pressed={rate === value}
                aria-label={L("再生速度{rate}倍", { rate: value })}
                disabled={!video}
                onClick={() => changeRate(value)}
                className={`${buttonClass} ${rate === value ? "border-amber-300 bg-amber-300 text-slate-950" : ""}`}
              >
                {value}×
              </button>
            ))}
          </span>
        ) : null}
        <button type="button" className={buttonClass} aria-label={L("全画面表示")} disabled={!video} onClick={() => video && enterVideoFullscreen(video)}>
          <span aria-hidden="true">⛶</span>
        </button>
      </div>
    </div>
  );
}
