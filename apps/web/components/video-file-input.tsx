"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import { L } from "@/lib/i18n";

// 動画選択欄の共通部品（本体 #2280）。
// ファイルを受け取ってから親の確認（長さ・容量・形式）が終わるまで
// 「受け取っています」を出し、選ばずに閉じたらその旨を出し、受け付けなかった理由は
// 入力欄の直下に出してその場所へスクロールする。無言で消えたように見せない。
export function VideoFileInput({
  label,
  error,
  disabled,
  onPick,
  onOpen,
}: {
  label: ReactNode;
  error?: string | null;
  disabled?: boolean;
  // 親の確認処理。Promise を返す間は「受け取っています」を保つ。
  onOpen?: () => void;
  onPick: (file: File) => void | Promise<void>;
}) {
  const [receiving, setReceiving] = useState(false);
  const [cancelled, setCancelled] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const errorRef = useRef<HTMLParagraphElement>(null);
  // 受け取り中かどうかと、change が来たかどうか。フォーカス復帰の判定に使う。
  const waiting = useRef(false);
  const picked = useRef(false);

  // 理由が出たら、その場所が見える位置まで寄せる（画面外で気づけない形にしない）。
  useEffect(() => {
    if (error) errorRef.current?.scrollIntoView?.({ block: "nearest" });
  }, [error]);

  // 選ばずに閉じた検知のフォールバック：cancel イベントが来ない環境では、
  // ピッカーを閉じて画面にフォーカスが戻ってから少し待っても change が来なければ
  // 選ばれなかったものとして知らせる。後からファイルが届いたら表示は消す。
  useEffect(() => {

    let timer: number | undefined;
    const onFocus = () => {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        if (!waiting.current || picked.current) return;
        waiting.current = false;
        setReceiving(false);
        setCancelled(true);
      }, 1500);
    };
    window.addEventListener("focus", onFocus);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("focus", onFocus);
    };
  }, []);

  function finishCancelled() {
    if (!waiting.current || picked.current) return;
    waiting.current = false;
    setReceiving(false);
    setCancelled(true);
  }

  // cancel イベントは React の props に無いため、DOM イベントとして受ける。
  useEffect(() => {
    const input = inputRef.current;
    if (!input) return;
    const onCancel = () => finishCancelled();
    input.addEventListener("cancel", onCancel);
    return () => input.removeEventListener("cancel", onCancel);
  }, []);

  return (
    <div className="block space-y-1">
      <label className="block space-y-1">
        <span className="block font-semibold">{label}</span>
        <span className="block text-xs text-slate-300">
          {L("60秒以内にトリミングしてから選んでください（100MB以内・mp4／mov／webm）")}
        </span>
        <span className="block text-xs text-slate-300">{L("iCloudの動画は選択に時間がかかることがあります。事前に端末へダウンロードしてください。")}</span>
        <input
          ref={inputRef}
          className="block w-full text-[0px] text-transparent file:text-sm file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
          type="file"
          accept="video/mp4,video/quicktime,video/webm"
          disabled={disabled}
          onClick={() => {
            waiting.current = true;
            picked.current = false;
            setCancelled(false);
            onOpen?.();
          }}
          onChange={(e) => {
            const file = e.target.files?.[0] ?? null;
            // 同じファイルの選び直しでも change が発火するよう、値は毎回空に戻す。
            e.target.value = "";
            if (!file) {
              finishCancelled();
              return;
            }
            picked.current = true;
            setReceiving(true);
            setCancelled(false);
            void Promise.resolve(onPick(file)).finally(() => {
              waiting.current = false;
              setReceiving(false);
            });
          }}
        />
      </label>
      {receiving ? (
        <p role="status" className="text-sm text-slate-300">{L("動画を受け取っています…")}</p>
      ) : null}
      {!receiving && cancelled ? (
        <p role="status" className="text-sm text-slate-300">{L("動画は選ばれませんでした")}</p>
      ) : null}
      {error && !cancelled && !receiving ? (
        <p ref={errorRef} role="alert" className="text-sm text-red-400">{error}</p>
      ) : null}
    </div>
  );
}
