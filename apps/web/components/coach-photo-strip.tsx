"use client";
import { usePinchZoom } from "@/components/zoomable-image";
import { L } from "@/lib/i18n";

import { ChevronLeft, ChevronRight, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type TouchEvent as ReactTouchEvent } from "react";
import { createPortal } from "react-dom";

// 特集ページの写真列（本体 #1413 補足1・補足3・補足4）。SNS 行の直下に置く。
// - 並びは左端が証拠画像（運営のみ設定、あるときだけ）、続いてコーチが選んだ写真（最大4枚）。合計最大5枚。
// - サムネイルは高さ80px固定・縦横比のまま・角丸。1行だけで折り返さず、はみ出す分は列の中だけで横にスクロールする
//   （ページ全体は横スクロールしない。スクロールバーは特集の横スライドと同じく隠す）。
// - タップで拡大表示（ビューポート全体を覆う暗い背景）。画像は画面いっぱいには広げず、上下に帯状の余白を残して
//   その間に contain で中央に収める（補足5）。上部に「○/総数」のカウンタ（24px、本体 #1513）を出し、画像の移動に追従させる（補足5）。
//   開く・前後の画像へ移る・閉じるのどれも瞬時に切り替えず、CSS トランジションで滑らかに遷移させる（目安 200〜350ms）。
//   横スワイプは指に追従し、離した位置で前後の画像へスライドする。前後ボタン（PC表示＝幅768px以上のときだけ出す、本体 #1513）・←→キーでも移れる。
//   閉じるボタン・背景のタップ・Esc で閉じる。1倍のときは下スワイプでも閉じる（本体 #1502）：縦が支配的な下向きの
//   ドラッグで写真が指に追従し、離した位置で下へ80px以上なら閉じ、未満なら元の位置へ戻る（速度判定はしない）。
//   拡大中・上スワイプ・2本目の指・touchcancel では閉じない。新しい依存は足さない（zoomable-image.tsx と同じく自前の overlay）。
// - 証拠画像も写真も無いコーチでは列自体を出さない。

// 開閉と画像移動の遷移の長さ（ミリ秒）。補足3の目安（200〜350ms）の中で、反応が鈍く感じない長さにする。
const lightboxFadeMs = 250;
// これ以上指を横に動かして離したら、前後の画像へ移る（px）。
const swipeThreshold = 50;
// これ以上指を下へ動かして離したら、拡大表示を閉じる（px、本体 #1502）。横の swipeThreshold とは独立。
const swipeDownCloseThreshold = 80;
// タッチの方向。最初に6pxを超えて動いた時点で一度だけ決め、そのタッチの間は変えない。
// h＝横（写真の切り替え）、down＝下向き（閉じる操作）、ignore＝上向き（何もしない）。
type TouchMode = "h" | "down" | "ignore";

export type CoachStripPhoto = { src: string; alt: string; kind: "proof" | "photo" };

// stripPhotos は、写真列に出す画像を並び順で返す（証拠画像→コーチの写真、合計最大5枚）。
function stripPhotos(name: string, proofImageUrl: string | null | undefined, photoUrls: readonly string[] | null | undefined): CoachStripPhoto[] {
  const out: CoachStripPhoto[] = [];
  if (proofImageUrl) out.push({ src: proofImageUrl, alt: L("{v0}の公式記録の証拠画像", { v0: name }), kind: "proof" });
  (photoUrls ?? []).filter(Boolean).slice(0, 4).forEach((src, i) => {
    out.push({ src, alt: L("{v0}の写真{v1}", { v0: name, v1: i + 1 }), kind: "photo" });
  });
  return out;
}

export function CoachPhotoStrip({ name, proofImageUrl, photoUrls }: { name: string; proofImageUrl?: string | null; photoUrls?: readonly string[] | null }) {
  const photos = stripPhotos(name, proofImageUrl, photoUrls);
  const [open, setOpen] = useState<number | null>(null);
  const thumbs = useRef<(HTMLButtonElement | null)[]>([]);

  const close = useCallback((last: number) => {
    setOpen(null);
    // 閉じたら、最後に見ていた画像のサムネイルへフォーカスを戻す。
    thumbs.current[last]?.focus({ preventScroll: true });
  }, []);

  if (photos.length === 0) return null;
  return (
    <>
      <ul
        data-testid="coach-photo-strip"
        aria-label={L("写真")}
        className="flex flex-nowrap items-center gap-2 overflow-x-auto overscroll-x-contain [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
      >
        {photos.map((photo, i) => (
          <li key={`${i}-${photo.src}`} className="shrink-0">
            <button
              type="button"
              ref={(node) => { thumbs.current[i] = node; }}
              onClick={() => setOpen(i)}
              data-photo-kind={photo.kind}
              aria-label={L("{v0}を全画面で表示", { v0: photo.alt })}
              className="block cursor-zoom-in overflow-hidden rounded-lg border border-white/15 bg-white/10 transition active:scale-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-400 motion-reduce:transition-none"
            >
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img src={photo.src} alt={photo.alt} loading="lazy" decoding="async" className="block h-20 w-auto max-w-none object-contain" />
            </button>
          </li>
        ))}
      </ul>
      {open !== null ? <PhotoLightbox photos={photos} initial={open} onClosed={close} /> : null}
    </>
  );
}

// PhotoLightbox は、写真列の全画面表示。マウント直後に表示状態へ切り替えてフェード＋軽い拡大で開き、
// 閉じるときは逆の遷移が終わってから onClosed を呼ぶ（それまでは DOM に残す）。
function PhotoLightbox({ photos, initial, onClosed }: { photos: CoachStripPhoto[]; initial: number; onClosed: (last: number) => void }) {
  const [index, setIndex] = useState(initial);
  const [shown, setShown] = useState(false);
  const [drag, setDrag] = useState<number | null>(null);
  // 下スワイプの追従量（y方向 px、0以上）。null は追従していない。
  const [pull, setPull] = useState<number | null>(null);
  const { overlayRef, imgRef, view, viewRef, reset } = usePinchZoom(true);
  const closing = useRef(false);
  const touch = useRef<{ x: number; y: number; mode: TouchMode | null; pull: number } | null>(null);
  const swiped = useRef(false);
  const closeButton = useRef<HTMLButtonElement>(null);
  const closeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const indexRef = useRef(index);

  useEffect(() => {
    indexRef.current = index;
  }, [index]);

  const go = useCallback(
    (next: number) => {
      const target = Math.min(photos.length - 1, Math.max(0, next));
      if (target === indexRef.current) return;
      touch.current = null;
      setDrag(null);
      setPull(null);
      reset();
      setIndex(target);
    },
    [photos.length, reset],
  );

  const close = useCallback(() => {
    if (closing.current) return;
    closing.current = true;
    setShown(false);
    closeTimer.current = setTimeout(() => onClosed(indexRef.current), lightboxFadeMs);
  }, [onClosed]);

  // 開く：初めの1フレームは非表示の形で描き、次のフレームで表示の形にしてトランジションを走らせる。
  useEffect(() => {
    const frame = requestAnimationFrame(() => setShown(true));
    closeButton.current?.focus({ preventScroll: true });
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(closeTimer.current);
    };
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") close();
      else if (e.key === "ArrowRight") go(indexRef.current + 1);
      else if (e.key === "ArrowLeft") go(indexRef.current - 1);
    };
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [close, go]);

  function onTouchStart(e: ReactTouchEvent) {
    if (e.touches.length !== 1 || viewRef.current.scale > 1) {
      // 2本目が触れたらスライド・下スワイプの追従を取り消し、指を離すまで再開しない。
      touch.current = null;
      setDrag(null);
      setPull(null);
      swiped.current = true;
      return;
    }
    touch.current = { x: e.touches[0].clientX, y: e.touches[0].clientY, mode: null, pull: 0 };
    swiped.current = false;
  }
  function onTouchMove(e: ReactTouchEvent) {
    const t = touch.current;
    if (!t || e.touches.length !== 1) return;
    const dx = e.touches[0].clientX - t.x;
    const dy = e.touches[0].clientY - t.y;
    if (t.mode === null && Math.abs(dx) + Math.abs(dy) > 6) {
      // 縦の中でも向きは確定時点で固定する。上向きで確定したタッチは、後で下へ動いても閉じる操作にしない。
      t.mode = Math.abs(dx) > Math.abs(dy) ? "h" : dy > 0 ? "down" : "ignore";
    }
    if (t.mode === "down") {
      // 上へは動かさない。判定は離した時点の位置で行うので、最後の追従量を覚えておく。
      t.pull = Math.max(0, dy);
      setPull(t.pull);
      return;
    }
    if (t.mode !== "h") return;
    // 端では引っぱりを弱めて、先が無いことを伝える。
    const atEdge = (dx > 0 && indexRef.current === 0) || (dx < 0 && indexRef.current === photos.length - 1);
    setDrag(atEdge ? dx / 3 : dx);
  }
  function onTouchEnd() {
    const t = touch.current;
    touch.current = null;
    if (t?.mode === "down") {
      swiped.current = true;
      // 閉じるときは写真を引いた位置のままフェードさせる（元へ戻してから消えないように追従量を残す）。
      if (t.pull >= swipeDownCloseThreshold) close();
      else setPull(null);
      return;
    }
    setPull(null);
    if (t?.mode !== "h" || drag === null) {
      setDrag(null);
      return;
    }
    swiped.current = true;
    if (drag <= -swipeThreshold) go(indexRef.current + 1);
    else if (drag >= swipeThreshold) go(indexRef.current - 1);
    setDrag(null);
  }
  function onTouchCancel() {
    // 横は従来どおり指を離したのと同じ扱い。縦（下スワイプ）は閉じる操作にせず、元の位置へ戻すだけ。
    if (touch.current?.mode === "h") {
      onTouchEnd();
      return;
    }
    touch.current = null;
    setDrag(null);
    setPull(null);
  }

  const current = photos[index];
  const fade = `transition-opacity duration-[250ms] ease-out motion-reduce:transition-none ${shown ? "opacity-100" : "opacity-0"}`;
  const body = (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={current.alt}
      ref={overlayRef}
      data-testid="coach-photo-lightbox"
      data-state={shown ? "open" : "closed"}
      className={`fixed inset-0 z-[100] touch-none select-none overflow-hidden bg-black/90 ${fade}`}
      onTouchStart={onTouchStart}
      onTouchMove={onTouchMove}
      onTouchEnd={onTouchEnd}
      onTouchCancel={onTouchCancel}
    >
      <div
        data-testid="coach-photo-lightbox-track"
        className={`flex h-full w-full ${drag === null && pull === null ? "transition-transform duration-[300ms] ease-out motion-reduce:transition-none" : ""}`}
        style={{ transform: `translateX(calc(${-index * 100}% + ${drag ?? 0}px)) translateY(${pull ?? 0}px)` }}
      >
        {photos.map((photo, i) => (
          <div
            key={`${i}-${photo.src}`}
            aria-hidden={i !== index}
            // 上下に帯状の余白（画面の高さの約15%ずつ）を残し、画像はその間に収める（補足5）。
            className="flex h-full w-full shrink-0 items-center justify-center px-4 py-[max(15dvh,calc(4.5rem+env(safe-area-inset-top)))]"
            // 背景（画像の外）のタップで閉じる。スワイプの直後のタップは閉じる操作に数えない。
            onClick={(e) => {
              if (swiped.current) {
                swiped.current = false;
                return;
              }
              if (viewRef.current.scale === 1 && e.target === e.currentTarget) close();
            }}
          >
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img
              ref={i === index ? imgRef : undefined}
              src={photo.src}
              alt={photo.alt}
              draggable={false}
              className={`max-h-full max-w-full object-contain transition-[scale] duration-[250ms] ease-out motion-reduce:transition-none ${shown ? "scale-100" : "scale-95"}`}
              style={i === index ? { transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})` } : undefined}
            />
          </div>
        ))}
      </div>
      <button
        ref={closeButton}
        type="button"
        aria-label={L("閉じる")}
        onClick={close}
        className="absolute right-4 top-[calc(1rem+env(safe-area-inset-top))] flex size-11 items-center justify-center rounded-full bg-black/50 text-pure-white"
      >
        <X className="size-6" aria-hidden />
      </button>
      {photos.length > 1 ? (
        <>
          <button
            type="button"
            aria-label={L("前の画像")}
            onClick={() => go(index - 1)}
            disabled={index === 0}
            className="absolute left-2 top-1/2 hidden size-11 -translate-y-1/2 items-center justify-center rounded-full bg-black/50 text-pure-white disabled:opacity-30 md:flex"
          >
            <ChevronLeft className="size-6" aria-hidden />
          </button>
          <button
            type="button"
            aria-label={L("次の画像")}
            onClick={() => go(index + 1)}
            disabled={index === photos.length - 1}
            className="absolute right-2 top-1/2 hidden size-11 -translate-y-1/2 items-center justify-center rounded-full bg-black/50 text-pure-white disabled:opacity-30 md:flex"
          >
            <ChevronRight className="size-6" aria-hidden />
          </button>
        </>
      ) : null}
      {/* 上部のカウンタ「○/総数」（補足5）。総数は証拠画像＋選択写真の実枚数。 */}
      <p data-testid="coach-photo-lightbox-counter" className="pointer-events-none absolute inset-x-0 top-[calc(1.5rem+env(safe-area-inset-top))] text-center text-2xl font-semibold tabular-nums text-pure-white" aria-live="polite">
        {index + 1}/{photos.length}
      </p>
    </div>
  );
  return typeof document === "undefined" ? body : createPortal(body, document.body);
}
