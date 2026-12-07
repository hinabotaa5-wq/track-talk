"use client";
import { L } from "@/lib/i18n";

import { apiFetch, ApiRequestError } from "@/lib/api";
import { uploadToCloudinary, type CloudinarySignature } from "@/lib/cloudinary-upload";
import { shrinkImage } from "@/lib/shrink-image";
import type { CoachApplication } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useState } from "react";

// コーチの顔写真。コーチ一覧・返答と一緒に届くプロフィール・コーチ画面で使う。
// 写真がなければ、ニックネームの1文字目を丸の中に出す。

const maxPhotoBytes = 10 * 1024 * 1024;

export function CoachAvatar({ url, name, size = 56 }: { url: string; name: string | null; size?: number }) {
  const style = { width: size, height: size };
  if (url) {
    // eslint-disable-next-line @next/next/no-img-element
    return <img src={url} alt={L("{v0}の顔写真", { v0: name ?? L("コーチ") })} style={style} className="shrink-0 rounded-full bg-white/10 object-cover" />;
  }
  return (
    <span
      aria-hidden
      style={style}
      className="flex shrink-0 items-center justify-center rounded-full bg-white/15 text-lg font-bold text-slate-200"
    >
      {(name ?? "?").slice(0, 1)}
    </span>
  );
}

// uploadImageFile は、選んだ写真を縮めて署名付きで Cloudinary に上げ、public_id を返す（顔写真・写真列・証拠画像で共通）。
// 失敗したら理由を Error で投げる。API のフィールドエラーは呼び出し側で読む。
export async function uploadImageFile(file: File, token: string | null): Promise<string> {
  if (!file.type.startsWith("image/") && !/\.(jpe?g|png|webp|heic|heif)$/i.test(file.name)) {
    throw new Error(L("写真ファイルを選んでください"));
  }
  const sending = await shrinkImage(file);
  if (sending.size > maxPhotoBytes) throw new Error(L("10MB以内の写真にしてください"));
  const signed = await apiFetch<CloudinarySignature>("/v1/uploads/image", { method: "POST", token });
  const uploaded = await uploadToCloudinary("image", sending, signed, () => {});
  if (uploaded.public_id !== signed.public_id) throw new Error(L("写真のアップロードに失敗しました"));
  return uploaded.public_id;
}

// uploadCoachPhoto は、選んだ写真を縮めて上げ、コーチの顔写真として登録する。失敗したら理由を Error で投げる。
export async function uploadCoachPhoto(file: File, token: string | null): Promise<CoachApplication> {
  try {
    const publicID = await uploadImageFile(file, token);
    const d = await apiFetch<{ application: CoachApplication }>("/v1/coach/me/photo", {
      method: "PUT",
      token,
      body: JSON.stringify({ photo_public_id: publicID }),
    });
    return d.application;
  } catch (err) {
    if (err instanceof ApiRequestError) throw new Error(err.fields?.photo_public_id || err.message);
    throw err;
  }
}

// CoachPhotoForm は、応募中か承認済みのコーチが顔写真を選んで登録する。
export function CoachPhotoForm({
  application,
  nickname,
  token,
  onSaved,
}: {
  application: CoachApplication;
  nickname: string | null;
  token: string | null;
  onSaved: (a: CoachApplication) => void;
}) {
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const { pending, acquire, release } = useActionLock();

  async function onPick(file: File | null) {
    if (!file || !acquire()) return;
    setError("");
    try {
      setStatus(L("アップロードしています…"));
      onSaved(await uploadCoachPhoto(file, token));
    } catch (err) {
      setError(err instanceof Error ? err.message : L("写真を登録できませんでした"));
    } finally {
      setStatus("");
      release();
    }
  }

  return (
    <div className="flex items-center gap-3">
      <CoachAvatar url={application.photo_url} name={nickname} size={64} />
      <div className="min-w-0 space-y-1 text-sm">
        <p className="font-semibold">{L("顔写真")}</p>
        <label className="inline-flex cursor-pointer rounded-full bg-white/15 px-3 py-1.5 text-sm font-semibold text-slate-100">
          {application.photo_url ? L("写真を変える") : L("写真を選ぶ")}
          <input
            type="file"
            accept="image/jpeg,image/png,image/webp,image/heic,image/heif"
            className="sr-only"
            disabled={pending}
            onChange={(e) => {
              void onPick(e.target.files?.[0] ?? null);
              e.target.value = "";
            }}
          />
        </label>
        <p className="text-xs text-slate-300">{L("顔がはっきり写った写真にしてください。コーチ一覧に載ります。{v0}", { v0: application.photo_url ? "" : L("写真がないと承認されません。") })}</p>
        {status ? <p className="text-xs text-slate-200">{status}</p> : null}
        {error ? <p className="text-xs text-red-400">{error}</p> : null}
      </div>
    </div>
  );
}

// コーチが選べる写真の上限（本体 #1413）。特集ページの写真列は、運営が設定する証拠画像と合わせて最大5枚。
export const maxCoachGalleryPhotos = 4;

// saveCoachGalleryPhotos は、写真の並びを全置換で保存し、更新後の応募を返す。
async function saveCoachGalleryPhotos(ids: string[], token: string | null): Promise<CoachApplication> {
  const d = await apiFetch<{ application: CoachApplication }>("/v1/coach/me/photos", {
    method: "PUT",
    token,
    body: JSON.stringify({ photo_public_ids: ids }),
  });
  return d.application;
}

// CoachGalleryForm は、応募中か承認済みのコーチが特集ページの写真（最大4枚）を追加・削除する（本体 #1413）。
// 並び替えは作らない（順番を変えたいときは削除して追加し直す）。証拠リンク・証拠画像は運営だけが設定するので、ここには置かない。
export function CoachGalleryForm({
  application,
  token,
  onSaved,
}: {
  application: CoachApplication;
  token: string | null;
  onSaved: (a: CoachApplication) => void;
}) {
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const { pending, acquire, release } = useActionLock();
  const ids = application.profile_photo_public_ids ?? [];
  const urls = application.profile_photo_urls ?? [];
  const full = ids.length >= maxCoachGalleryPhotos;

  async function run(label: string, next: (current: string[]) => Promise<string[]>) {
    if (!acquire()) return;
    setError("");
    try {
      setStatus(label);
      onSaved(await saveCoachGalleryPhotos(await next(ids), token));
    } catch (err) {
      if (err instanceof ApiRequestError) setError(err.fields?.photo_public_ids || err.message);
      else setError(err instanceof Error ? err.message : L("写真を保存できませんでした"));
    } finally {
      setStatus("");
      release();
    }
  }

  return (
    <section data-testid="coach-gallery-form" className="space-y-2 text-sm">
      <p className="font-semibold">{L("写真（最大4枚）")}</p>
      <p className="text-xs text-slate-300">
        {L("特集ページのSNS欄の下に、この順番で並びます。並び替えはできないので、順番を変えたいときは削除して追加し直してください。")}
      </p>
      {ids.length ? (
        <ul className="flex flex-wrap gap-2">
          {ids.map((id, i) => (
            <li key={id} className="relative">
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img src={urls[i] ?? ""} alt={L("写真{v0}", { v0: i + 1 })} className="block h-20 w-auto max-w-[10rem] rounded-lg border border-white/15 bg-white/10 object-contain" />
              <button
                type="button"
                disabled={pending}
                onClick={() => void run(L("削除しています…"), async (current) => current.filter((x) => x !== id))}
                aria-label={L("写真{v0}を削除", { v0: i + 1 })}
                className="mt-1 block w-full rounded-full bg-white/15 px-2 py-1 text-xs font-semibold text-red-300 disabled:opacity-50"
              >
                {L("削除")}
              </button>
            </li>
          ))}
        </ul>
      ) : null}
      {full ? (
        <p className="text-xs text-amber-300">{L("写真は4枚まで登録できます。追加するには、先にどれかを削除してください。")}</p>
      ) : (
        <label className={`inline-flex rounded-full bg-white/15 px-3 py-1.5 text-sm font-semibold text-slate-100 ${pending ? "opacity-50" : "cursor-pointer"}`}>
          {L("写真を追加")}
          <input
            type="file"
            accept="image/jpeg,image/png,image/webp,image/heic,image/heif"
            className="sr-only"
            disabled={pending || full}
            onChange={(e) => {
              const file = e.target.files?.[0] ?? null;
              e.target.value = "";
              if (!file) return;
              void run(L("アップロードしています…"), async (current) => [...current, await uploadImageFile(file, token)]);
            }}
          />
        </label>
      )}
      {status ? <p className="text-xs text-slate-200">{status}</p> : null}
      {error ? <p className="text-xs text-red-400">{error}</p> : null}
    </section>
  );
}
