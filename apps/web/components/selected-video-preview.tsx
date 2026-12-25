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
    // ブラウザが生成する blob: URL だけを表示する。想定外の値が返ったら
    // 解放してプレビューを出さない（ファイル名の表示は残る）。
    if (!objectUrl.startsWith("blob:")) {
      URL.revokeObjectURL(objectUrl);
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
          // blob: URL はブラウザ生成で中身を選べないが、属性へ入れる前に
          // encodeURI で引用符や山括弧などのメタ文字を潰しておく。
          src={encodeURI(url) + "#t=0.1"}
          key={url}
          onError={e => { e.currentTarget.hidden = true; }}
          controls
          playsInline
          preload="auto"
          aria-label={L("選んだ動画のプレビュー")}
          className="h-28 w-44 max-w-full rounded-lg bg-black object-contain"
        />
      ) : null}
      <span className="block max-w-full truncate text-xs text-slate-300">{file.name}</span>
    </div>
  );
}
