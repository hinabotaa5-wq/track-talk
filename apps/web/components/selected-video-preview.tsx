"use client";
import { useEffect, useState } from "react";
import { L } from "@/lib/i18n";

// 選んだ動画を小さく表示して、その場で再生できるようにする（本体 #2089）。
// 申込みフォームと確認画面の両方で使う。ファイル名も添えて、取り違えに気づけるようにする。
export function SelectedVideoPreview({ file }: { file: File }) {
  const [url, setUrl] = useState<string | null>(null);
  useEffect(() => {
    if (typeof URL.createObjectURL !== "function") return;
    let objectUrl: string;
    try {
      objectUrl = URL.createObjectURL(file);
    } catch {
      return;
    }
    // オブジェクトURLは外部資源なので、生成・解放と表示を effect で同期する。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setUrl(objectUrl);
    return () => {
      URL.revokeObjectURL(objectUrl);
      setUrl(null);
    };
  }, [file]);

  return (
    <div className="space-y-1" data-testid="selected-video-preview">
      {url ? (
        <video
          src={url}
          controls
          playsInline
          preload="metadata"
          aria-label={L("選んだ動画のプレビュー")}
          className="h-28 w-44 max-w-full rounded-lg bg-black object-contain"
        />
      ) : null}
      <span className="block max-w-full truncate text-xs text-slate-300">{file.name}</span>
    </div>
  );
}
