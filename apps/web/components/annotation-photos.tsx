"use client";

import { Button } from "@/components/ui/button";
import { apiFetch, apiErrorText } from "@/lib/api";
import { L } from "@/lib/i18n";
import type { ReviewAnnotationPhoto } from "@/lib/types";
import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";

// 注釈写真（本体 #2052）。コーチが選手動画を止めたコマを取り込み、ペン・直線・矢印・丸・文字で描き込んで回答に添える。
// 標準の Canvas と Pointer Events だけで作り、マウス・タッチ・ペンで動く。書き出しは JPEG で、API が中身を確かめて書き直す。
// スタンダードは1回答に2枚まで、プレミアムはグループごとに2枚まで（まとめには付けない）。任意。

export const maxAnnotationPhotos = 2;
// 取り込んだコマの長辺。API の上限（2048px）より小さく、手書きの線が読める大きさ。
export const annotationLongSide = 1600;

export type AnnotationTool = "pen" | "line" | "arrow" | "circle" | "text";
type Point = { x: number; y: number };
export type AnnotationShape =
  | { tool: "pen"; color: string; points: Point[] }
  | { tool: "line" | "arrow" | "circle"; color: string; from: Point; to: Point }
  | { tool: "text"; color: string; at: Point; text: string };

export const annotationColors = [
  { value: "#ef4444", get label() { return L("赤"); } },
  { value: "#facc15", get label() { return L("黄"); } },
  { value: "#ffffff", get label() { return L("白"); } },
];

const toolLabels: Record<AnnotationTool, () => string> = {
  pen: () => L("ペン"),
  line: () => L("直線"),
  arrow: () => L("矢印"),
  circle: () => L("丸"),
  text: () => L("文字"),
};

// 線の太さは画像の大きさに合わせる（長辺1600pxで6px）。
function strokeWidth(canvas: { width: number; height: number }) {
  return Math.max(3, Math.round(Math.max(canvas.width, canvas.height) / 270));
}

// drawShape は、描き込み1つを Canvas に描く。描き直し（取り消し・全消去）のたびに全部を描き直す。
export function drawShape(ctx: CanvasRenderingContext2D, shape: AnnotationShape) {
  const width = strokeWidth(ctx.canvas);
  ctx.save();
  ctx.strokeStyle = shape.color;
  ctx.fillStyle = shape.color;
  ctx.lineWidth = width;
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
  ctx.shadowColor = "rgba(0,0,0,0.6)";
  ctx.shadowBlur = width;
  switch (shape.tool) {
    case "pen": {
      ctx.beginPath();
      shape.points.forEach((p, i) => (i === 0 ? ctx.moveTo(p.x, p.y) : ctx.lineTo(p.x, p.y)));
      if (shape.points.length === 1) ctx.lineTo(shape.points[0].x + 0.1, shape.points[0].y);
      ctx.stroke();
      break;
    }
    case "line":
    case "arrow": {
      ctx.beginPath();
      ctx.moveTo(shape.from.x, shape.from.y);
      ctx.lineTo(shape.to.x, shape.to.y);
      ctx.stroke();
      if (shape.tool === "arrow") {
        const angle = Math.atan2(shape.to.y - shape.from.y, shape.to.x - shape.from.x);
        const head = width * 4;
        ctx.beginPath();
        ctx.moveTo(shape.to.x, shape.to.y);
        ctx.lineTo(shape.to.x - head * Math.cos(angle - Math.PI / 6), shape.to.y - head * Math.sin(angle - Math.PI / 6));
        ctx.lineTo(shape.to.x - head * Math.cos(angle + Math.PI / 6), shape.to.y - head * Math.sin(angle + Math.PI / 6));
        ctx.closePath();
        ctx.fill();
      }
      break;
    }
    case "circle": {
      const cx = (shape.from.x + shape.to.x) / 2;
      const cy = (shape.from.y + shape.to.y) / 2;
      ctx.beginPath();
      ctx.ellipse(cx, cy, Math.abs(shape.to.x - shape.from.x) / 2, Math.abs(shape.to.y - shape.from.y) / 2, 0, 0, Math.PI * 2);
      ctx.stroke();
      break;
    }
    case "text": {
      ctx.font = `bold ${width * 6}px sans-serif`;
      ctx.textBaseline = "top";
      ctx.fillText(shape.text, shape.at.x, shape.at.y);
      break;
    }
  }
  ctx.restore();
}

export type AnnotationVideo = { label: string; url: string };

// AnnotationEditor は、動画を選んで止め、そのコマに描き込んで送る画面。送れたら onSaved に写真を渡す。
export function AnnotationEditor({
  requestId,
  videos,
  token,
  onSaved,
  onCancel,
}: {
  requestId: string;
  videos: AnnotationVideo[];
  token: string | null;
  onSaved: (photo: ReviewAnnotationPhoto) => void;
  onCancel: () => void;
}) {
  const [videoIndex, setVideoIndex] = useState(0);
  const videoRef = useRef<HTMLVideoElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const frameRef = useRef<ImageData | null>(null);
  const [captured, setCaptured] = useState(false);
  const [tool, setTool] = useState<AnnotationTool>("pen");
  const [color, setColor] = useState(annotationColors[0].value);
  const [shapes, setShapes] = useState<AnnotationShape[]>([]);
  const drawing = useRef<AnnotationShape | null>(null);
  const [textAt, setTextAt] = useState<Point | null>(null);
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const [sending, setSending] = useState(false);

  function redraw(list: AnnotationShape[], extra?: AnnotationShape | null) {
    const canvas = canvasRef.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx || !frameRef.current) return;
    ctx.putImageData(frameRef.current, 0, 0);
    for (const shape of list) drawShape(ctx, shape);
    if (extra) drawShape(ctx, extra);
  }

  useEffect(() => {
    if (captured) redraw(shapes);
    // shapes が変わるたびに描き直す。
  }, [shapes, captured]);

  // 止めているコマを Canvas に取り込む。配信元が CORS を許していないと Canvas が汚れて書き出せないので、ここで確かめる。
  function capture() {
    setError("");
    const video = videoRef.current;
    const canvas = canvasRef.current;
    if (!video || !canvas || video.readyState < 2 || !video.videoWidth) {
      setError(L("動画を読み込んでから、描き込みたいところで止めてください"));
      return;
    }
    video.pause();
    const scale = Math.min(1, annotationLongSide / Math.max(video.videoWidth, video.videoHeight));
    canvas.width = Math.round(video.videoWidth * scale);
    canvas.height = Math.round(video.videoHeight * scale);
    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    try {
      ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
      frameRef.current = ctx.getImageData(0, 0, canvas.width, canvas.height);
    } catch {
      setError(L("この動画からは写真を作れませんでした。ページを読み込み直してからもう一度お試しください"));
      return;
    }
    setShapes([]);
    setCaptured(true);
  }

  function point(event: ReactPointerEvent<HTMLCanvasElement>): Point {
    const canvas = event.currentTarget;
    const rect = canvas.getBoundingClientRect();
    return {
      x: ((event.clientX - rect.left) / rect.width) * canvas.width,
      y: ((event.clientY - rect.top) / rect.height) * canvas.height,
    };
  }

  function onPointerDown(event: ReactPointerEvent<HTMLCanvasElement>) {
    if (!captured || sending) return;
    const at = point(event);
    if (tool === "text") {
      setTextAt(at);
      setText("");
      return;
    }
    event.currentTarget.setPointerCapture?.(event.pointerId);
    drawing.current = tool === "pen" ? { tool, color, points: [at] } : { tool, color, from: at, to: at };
    redraw(shapes, drawing.current);
  }

  function onPointerMove(event: ReactPointerEvent<HTMLCanvasElement>) {
    const current = drawing.current;
    if (!current) return;
    const at = point(event);
    if (current.tool === "pen") current.points.push(at);
    else if (current.tool !== "text") current.to = at;
    redraw(shapes, current);
  }

  function onPointerUp() {
    const current = drawing.current;
    drawing.current = null;
    if (current) setShapes((prev) => [...prev, current]);
  }

  function placeText() {
    const value = text.trim();
    if (textAt && value) setShapes((prev) => [...prev, { tool: "text", color, at: textAt, text: value }]);
    setTextAt(null);
    setText("");
  }

  async function save() {
    const canvas = canvasRef.current;
    if (!canvas || !captured) return;
    setSending(true);
    setError("");
    try {
      redraw(shapes);
      const blob = await new Promise<Blob | null>((resolve) => {
        try {
          canvas.toBlob(resolve, "image/jpeg", 0.9);
        } catch {
          resolve(null);
        }
      });
      if (!blob) throw new Error(L("この動画からは写真を作れませんでした。ページを読み込み直してからもう一度お試しください"));
      const form = new FormData();
      form.append("file", blob, "annotation.jpg");
      const photo = await apiFetch<ReviewAnnotationPhoto>(`/v1/coach/requests/${requestId}/annotation-photos`, { method: "POST", token, body: form });
      onSaved({ ...photo, group_position: null, expired: false });
    } catch (err) {
      setError(apiErrorText(err, L("注釈写真を保存できませんでした")));
    } finally {
      setSending(false);
    }
  }

  const video = videos[videoIndex];
  return (
    <div data-testid="annotation-editor" className="space-y-3 rounded-xl border border-white/20 bg-white/5 p-3">
      {videos.length > 1 && !captured ? (
        <label className="block space-y-1 text-sm">
          <span className="font-semibold">{L("描き込む動画")}</span>
          <select className="w-full rounded-lg border border-white/20 bg-transparent p-2" value={videoIndex} onChange={(e) => setVideoIndex(Number(e.target.value))}>
            {videos.map((v, i) => (
              <option key={v.url} value={i}>{v.label}</option>
            ))}
          </select>
        </label>
      ) : null}
      <div className={captured ? "hidden" : "space-y-2"}>
        <p className="text-xs text-slate-300">{L("描き込みたいところで動画を止めて、「このコマに描き込む」を押してください。")}</p>
        {/* Canvas に取り込むので crossOrigin を付けて読む（CORS を許す配信元だけ書き出せる）。 */}
        {video ? <video ref={videoRef} src={video.url} crossOrigin="anonymous" controls playsInline preload="metadata" className="mx-auto max-h-[60vh] w-full rounded-lg bg-black" /> : null}
        <Button type="button" className="w-full" onClick={capture} disabled={!video}>{L("このコマに描き込む")}</Button>
      </div>
      <canvas
        ref={canvasRef}
        data-testid="annotation-canvas"
        aria-label={L("注釈写真の描き込み")}
        className={captured ? "block w-full touch-none rounded-lg bg-black" : "hidden"}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
      />
      {captured ? (
        <div className="space-y-2">
          <div className="flex flex-wrap gap-2" role="group" aria-label={L("道具")}>
            {(Object.keys(toolLabels) as AnnotationTool[]).map((t) => (
              <button key={t} type="button" aria-pressed={tool === t} onClick={() => setTool(t)}
                className={`min-h-11 rounded-full border px-3 text-sm ${tool === t ? "border-amber-300 bg-amber-300 text-slate-950" : "border-white/25"}`}>
                {toolLabels[t]()}
              </button>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2" role="group" aria-label={L("色")}>
            {annotationColors.map((c) => (
              <button key={c.value} type="button" aria-pressed={color === c.value} aria-label={c.label} onClick={() => setColor(c.value)}
                className={`size-11 rounded-full border-2 ${color === c.value ? "border-amber-300" : "border-white/25"}`} style={{ backgroundColor: c.value }} />
            ))}
            <button type="button" className="min-h-11 rounded-full border border-white/25 px-3 text-sm" disabled={shapes.length === 0}
              onClick={() => setShapes((prev) => prev.slice(0, -1))}>{L("1つ戻す")}</button>
            <button type="button" className="min-h-11 rounded-full border border-white/25 px-3 text-sm" disabled={shapes.length === 0}
              onClick={() => setShapes([])}>{L("全部消す")}</button>
          </div>
          {textAt ? (
            <div className="flex gap-2">
              <input
                autoFocus
                className="min-w-0 flex-1 rounded-lg border border-white/20 bg-transparent p-2 text-sm"
                aria-label={L("入れる文字")}
                value={text}
                maxLength={40}
                onChange={(e) => setText(e.target.value)}
                onKeyDown={(e) => {
                  // 日本語の変換を確定する Enter では置かない。
                  if (e.key === "Enter" && !e.nativeEvent.isComposing && e.keyCode !== 229) {
                    e.preventDefault();
                    placeText();
                  }
                }}
              />
              <Button type="button" onClick={placeText}>{L("置く")}</Button>
            </div>
          ) : tool === "text" ? (
            <p className="text-xs text-slate-300">{L("文字を入れたい場所をタップしてください")}</p>
          ) : null}
          <p className="text-xs text-slate-300">{L("連絡先（SNS・メール・電話番号など）は書き込まないでください。描き込みの文字は翻訳されません。")}</p>
        </div>
      ) : null}
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      <div className="flex gap-2">
        <Button type="button" variant="secondary" className="flex-1" onClick={onCancel} disabled={sending}>{L("やめる")}</Button>
        {captured ? (
          <>
            <Button type="button" variant="secondary" className="flex-1" onClick={() => { setCaptured(false); setShapes([]); }} disabled={sending}>{L("コマを選び直す")}</Button>
            <Button type="button" className="flex-1" onClick={() => void save()} disabled={sending}>{sending ? L("保存しています…") : L("この写真を付ける")}</Button>
          </>
        ) : null}
      </div>
    </div>
  );
}

// AnnotationPhotoPicker は、回答の欄の下に置く「注釈写真（任意・2枚まで）」の欄。付けた写真の確認と外す操作、作る入口を出す。
export function AnnotationPhotoPicker({
  requestId,
  videos,
  token,
  photos,
  onChange,
  error,
  disabled,
  label,
}: {
  requestId: string;
  videos: AnnotationVideo[];
  token: string | null;
  photos: ReviewAnnotationPhoto[];
  onChange: (photos: ReviewAnnotationPhoto[]) => void;
  error?: string;
  disabled?: boolean;
  label?: string;
}) {
  const [editing, setEditing] = useState(false);
  return (
    <div className="space-y-2 text-sm" data-testid="annotation-photo-picker">
      <p className="font-semibold">{label ?? L("注釈写真（任意・{max}枚まで）", { max: maxAnnotationPhotos })}</p>
      {photos.length > 0 ? (
        <ul className="grid grid-cols-2 gap-2">
          {photos.map((photo, i) => (
            <li key={photo.id} className="space-y-1">
              {photo.url ? (
                // 署名付き URL の写真なので next/image の最適化を通さない。
                // eslint-disable-next-line @next/next/no-img-element
                <img src={photo.url} alt={L("注釈写真{n}", { n: i + 1 })} className="w-full rounded-lg border border-white/20" />
              ) : null}
              <button type="button" className="text-xs text-slate-300 underline" disabled={disabled}
                onClick={() => onChange(photos.filter((p) => p.id !== photo.id))}>{L("この写真を外す")}</button>
            </li>
          ))}
        </ul>
      ) : null}
      {editing ? (
        <AnnotationEditor
          requestId={requestId}
          videos={videos}
          token={token}
          onCancel={() => setEditing(false)}
          onSaved={(photo) => {
            onChange([...photos, photo]);
            setEditing(false);
          }}
        />
      ) : photos.length < maxAnnotationPhotos && videos.length > 0 ? (
        <Button type="button" variant="secondary" className="w-full" disabled={disabled} onClick={() => setEditing(true)}>
          {L("動画のコマに描き込んで写真を付ける")}
        </Button>
      ) : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
    </div>
  );
}

// AnnotationPhotoList は、選手・コーチ・運営の回答の表示で、添付された注釈写真を並べる。
// 保持期限・削除の後は壊れた画像を出さず、期限切れと書く（選手動画の期限切れ表示と揃える）。
export function AnnotationPhotoList({ photos }: { photos: ReviewAnnotationPhoto[] }) {
  if (photos.length === 0) return null;
  return (
    <div className="space-y-2" data-testid="annotation-photos">
      <p className="text-xs font-semibold text-slate-300">{L("注釈写真")}</p>
      <ul className="grid grid-cols-1 gap-2 sm:grid-cols-2">
        {photos.map((photo, i) => (
          <li key={photo.id}>
            {photo.url && !photo.expired ? (
              <a href={photo.url} target="_blank" rel="noreferrer">
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img src={photo.url} alt={L("コーチの注釈写真{n}", { n: i + 1 })} loading="lazy" className="w-full rounded-lg border border-white/20" />
              </a>
            ) : (
              <p className="rounded-lg border border-white/15 p-3 text-xs text-slate-300">{L("保存期間が過ぎたため、注釈写真は表示できません")}</p>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}
