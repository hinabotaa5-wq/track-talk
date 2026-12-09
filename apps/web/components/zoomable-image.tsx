"use client";
import { L } from "@/lib/i18n";

import Image from "next/image";
import { useCallback, useEffect, useRef, useState } from "react";

type Props = {
  src: string;
  alt: string;
  wrapperClassName?: string;
  imageClassName?: string;
  sizes: string;
  priority?: boolean;
  /** 親が relative + 高さ固定のときは fill、そうでなければ width/height で描画する */
  fill?: boolean;
};

const MAX_SCALE = 4;
const initialView = { scale: 1, x: 0, y: 0 };

type View = typeof initialView;

/**
 * つまんだ位置を中心に拡大する（本体 #1491）。
 * 画像は transform `translate(x, y) scale(s)`（原点は画像の中心）で描くので、画像の中心から見た点 p は
 * 画面上で「画像のレイアウト上の中心 + (x, y) + s·p」に来る。
 * ピンチ開始時の2本指の中点 focal（画像のレイアウト上の中心から見た位置）の下にある点 p = (focal − 開始時の x/y) / 開始時の倍率 が、
 * 倍率 scale になっても focal の下に留まるよう、x/y = focal − scale·p にする。上限・移動範囲のクランプは呼び出し側で行う。
 * 中心（focal が 0, 0）でつまんだ場合、開始時に x/y が 0 なら x/y は 0 のまま（従来どおり）。
 */
export function pinchViewAt(start: View, focal: { x: number; y: number }, scale: number): View {
  const ratio = scale / start.scale;
  return {
    scale,
    x: focal.x - (focal.x - start.x) * ratio,
    y: focal.y - (focal.y - start.y) * ratio,
  };
}

/** ブラウザ全体ではなく写真だけをピンチ拡大・ドラッグ移動できるようにする */
export function usePinchZoom(open: boolean) {
  const overlayRef = useRef<HTMLDivElement>(null);
  const imgRef = useRef<HTMLImageElement>(null);
  const [view, setView] = useState<View>(initialView);
  const viewRef = useRef(view);
  const gestureRef = useRef<{
    pinch: { dist: number; start: View; focal: { x: number; y: number } } | null;
    pan: { x: number; y: number; vx: number; vy: number } | null;
  }>({ pinch: null, pan: null });

  const updateView = useCallback((next: View) => {
    viewRef.current = next;
    setView(next);
  }, []);

  const reset = useCallback(() => {
    gestureRef.current.pinch = null;
    gestureRef.current.pan = null;
    updateView(initialView);
  }, [updateView]);

  useEffect(() => {
    const overlay = overlayRef.current;
    if (!open || !overlay) return;
    const gesture = gestureRef.current;

    const clamp = (scale: number, x: number, y: number) => {
      const s = Math.min(MAX_SCALE, Math.max(1, scale));
      if (s === 1) return initialView;
      const img = imgRef.current;
      const maxX = ((img?.clientWidth ?? 0) * (s - 1)) / 2;
      const maxY = ((img?.clientHeight ?? 0) * (s - 1)) / 2;
      return { scale: s, x: Math.min(maxX, Math.max(-maxX, x)), y: Math.min(maxY, Math.max(-maxY, y)) };
    };
    const dist = (t: TouchList) => Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY);
    // 2本指の中点を、画像のレイアウト上の中心（transform を除いた中心）から見た位置で返す（本体 #1491）。
    // 描画中の矩形は transform を含むが、倍率は中心が原点なので中心は動かず、平行移動の分だけずれている。
    const focalOf = (t: TouchList, v: View) => {
      const rect = imgRef.current?.getBoundingClientRect();
      const cx = rect ? rect.left + rect.width / 2 - v.x : 0;
      const cy = rect ? rect.top + rect.height / 2 - v.y : 0;
      return { x: (t[0].clientX + t[1].clientX) / 2 - cx, y: (t[0].clientY + t[1].clientY) / 2 - cy };
    };
    const startPan = (t: Touch) => {
      gesture.pan = { x: t.clientX, y: t.clientY, vx: viewRef.current.x, vy: viewRef.current.y };
    };

    const onStart = (e: TouchEvent) => {
      if (e.touches.length === 2) {
        const distance = dist(e.touches);
        const start = viewRef.current;
        gesture.pinch = distance > 0 ? { dist: distance, start, focal: focalOf(e.touches, start) } : null;
        gesture.pan = null;
      } else if (e.touches.length === 1 && viewRef.current.scale > 1) {
        startPan(e.touches[0]);
      }
    };
    const onMove = (e: TouchEvent) => {
      const v = viewRef.current;
      const { pinch, pan } = gesture;
      if (pinch && e.touches.length === 2) {
        e.preventDefault();
        // 倍率を先に 1〜4 に収めてから、つまんだ位置を中心にした x/y を求め、移動範囲に収める。
        const scale = Math.min(MAX_SCALE, Math.max(1, (pinch.start.scale * dist(e.touches)) / pinch.dist));
        const next = pinchViewAt(pinch.start, pinch.focal, scale);
        updateView(clamp(next.scale, next.x, next.y));
      } else if (pan && e.touches.length === 1) {
        e.preventDefault();
        updateView(clamp(v.scale, pan.vx + e.touches[0].clientX - pan.x, pan.vy + e.touches[0].clientY - pan.y));
      }
    };
    const onEnd = (e: TouchEvent) => {
      if (e.touches.length < 2) gesture.pinch = null;
      if (e.touches.length === 0) gesture.pan = null;
      else if (e.touches.length === 1 && viewRef.current.scale > 1) startPan(e.touches[0]);
    };
    overlay.addEventListener("touchstart", onStart, { passive: true });
    overlay.addEventListener("touchmove", onMove, { passive: false });
    overlay.addEventListener("touchend", onEnd);
    overlay.addEventListener("touchcancel", onEnd);
    return () => {
      overlay.removeEventListener("touchstart", onStart);
      overlay.removeEventListener("touchmove", onMove);
      overlay.removeEventListener("touchend", onEnd);
      overlay.removeEventListener("touchcancel", onEnd);
      reset();
    };
  }, [open, reset, updateView]);

  return { overlayRef, imgRef, view, viewRef, reset };
}

export function ZoomableImage({ src, alt, wrapperClassName, imageClassName, sizes, priority, fill }: Props) {
  const [open, setOpen] = useState(false);
  const { overlayRef, imgRef, view } = usePinchZoom(open);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [open]);

  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        aria-label={L("写真を拡大表示")}
        className={`${wrapperClassName ?? ""} block cursor-zoom-in`}
      >
        {fill ? (
          <Image src={src} alt={alt} fill sizes={sizes} className={imageClassName} loading={priority ? undefined : "lazy"} priority={priority} />
        ) : (
          <Image src={src} alt={alt} width={1200} height={800} sizes={sizes} className={imageClassName} priority={priority} />
        )}
      </button>
      {open ? (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={L("写真の拡大表示")}
          ref={overlayRef}
          className="fixed inset-0 z-[100] flex touch-none items-center justify-center bg-black/90 p-4"
          onClick={() => {
            if (view.scale === 1) setOpen(false);
          }}
        >
          <button
            type="button"
            aria-label={L("閉じる")}
            onClick={() => setOpen(false)}
            className="absolute right-4 top-[calc(1rem+env(safe-area-inset-top))] flex h-10 w-10 items-center justify-center rounded-full bg-black/40 text-2xl text-pure-white"
          >
            ×
          </button>
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            ref={imgRef}
            src={src}
            alt={alt}
            className="max-h-full max-w-full object-contain"
            style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})` }}
          />
        </div>
      ) : null}
    </>
  );
}
