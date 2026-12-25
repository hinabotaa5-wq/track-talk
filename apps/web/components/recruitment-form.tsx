"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { useEffect, useRef, useState, type FormEvent } from "react";
import { loginPathFrom } from "@/lib/safe-next";
import { useRouter } from "next/navigation";
import { recruitmentSchema } from "@/lib/validators";
import { PREFECTURES } from "@/lib/prefectures";
import { Input } from "./ui/input";
import { Textarea } from "./ui/textarea";
import { Button } from "./ui/button";
import { FormError } from "./form-error";
import { UploadProgress } from "./upload-progress";
import { SubmittingProgress } from "./submitting-progress";
import type { Post } from "@/lib/types";
import { apiFetch, apiErrorText } from "@/lib/api";
import { uploadToCloudinary, type CloudinarySignature, type CloudinaryUploadProgress } from "@/lib/cloudinary-upload";
import { shrinkImage } from "@/lib/shrink-image";
import { useActionLock } from "@/lib/use-action-lock";
import { usePostRequestKey } from "@/lib/use-post-request-key";
import { clearHomeFeeds } from "@/lib/home-feed-cache";
import { useAuth } from "./auth-provider";

const maxPhotoBytes = 10 * 1024 * 1024;
const maxPhotos = 1;
const fieldClass = "mt-1";

function looksLikeImage(file: File) {
  return file.type.startsWith("image/") || /\.(jpe?g|png|webp|gif|heic|heif)$/i.test(file.name);
}

type KeptPhoto = { public_id: string; url: string };

type PhotoFile = { file: File; url: string };

export function RecruitmentForm({ initial, returnTo }: { initial?: Post; returnTo?: "me" }) {
  const { token, session } = useAuth();
  const router = useRouter();
  const recruitment = initial?.recruitment;
  const [title, setTitle] = useState(initial?.title ?? "");
  const [prefectures, setPrefectures] = useState<string[]>(recruitment?.prefectures ?? []);
  const [venue, setVenue] = useState(recruitment?.venue ?? "");
  const [schedule, setSchedule] = useState(recruitment?.schedule ?? "");
  const [genderRatio, setGenderRatio] = useState(recruitment?.gender_ratio ?? "");
  const [averageAge, setAverageAge] = useState(recruitment?.average_age ?? "");
  const [recruitAge, setRecruitAge] = useState(recruitment?.recruit_age ?? "");
  const [links, setLinks] = useState<string[]>(recruitment?.links?.length ? recruitment.links : [""]);
  const [body, setBody] = useState(initial?.body ?? "");
  const [kept, setKept] = useState<KeptPhoto[]>(recruitment?.photos ?? []);
  const [files, setFiles] = useState<PhotoFile[]>([]);
  const [photoNotice, setPhotoNotice] = useState("");
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const [upload, setUpload] = useState<CloudinaryUploadProgress | null>(null);
  const [uploadFile, setUploadFile] = useState<File | null>(null);
  const [uploadPhase, setUploadPhase] = useState<"upload" | "saving">("upload");
  const { pending: submitting, acquire, release } = useActionLock();
  const postRequestKey = usePostRequestKey();
  const filesRef = useRef(files);

  useEffect(() => {
    filesRef.current = files;
  }, [files]);

  useEffect(() => {
    return () => {
      for (const item of filesRef.current) URL.revokeObjectURL(item.url);
    };
  }, []);

  function togglePrefecture(code: string) {
    setPrefectures((current) =>
      current.includes(code) ? current.filter((item) => item !== code) : [...current, code],
    );
  }

  function addFiles(list: FileList | null) {
    if (!list || list.length === 0) return;
    const incoming = Array.from(list);
    setPhotoNotice(incoming.length > maxPhotos ? L("1枚までです。") : "");
    const room = maxPhotos - kept.length - files.length;
    if (room <= 0) return;
    const next = [...files];
    for (const file of incoming.slice(0, room)) {
      next.push({ file, url: URL.createObjectURL(file) });
    }
    setFiles(next);
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (!session) {
      router.push(loginPathFrom(window.location));
      return;
    }
    setError("");
    setStatus("");
    setUpload(null);
    setUploadFile(null);
    const parsed = recruitmentSchema.safeParse({
      title,
      prefectures,
      venue,
      schedule,
      gender_ratio: genderRatio,
      average_age: averageAge,
      recruit_age: recruitAge,
      links: links.map((link) => link.trim()).filter(Boolean),
      body,
    });
    if (!parsed.success) {
      setError(parsed.error.issues[0]?.message ?? L("入力を確認してください"));
      return;
    }
    if (kept.length + files.length > maxPhotos) {
      setError(L("写真は1枚までです"));
      return;
    }
    for (const item of files) {
      if (!looksLikeImage(item.file)) {
        setError(L("写真ファイルを選んでください"));
        return;
      }
    }
    if (!acquire()) return;
    try {
      const imageIDs = kept.map((photo) => photo.public_id);
      for (const [index, item] of files.entries()) {
        setStatus(L("写真を準備しています（{v0}/{length}）", { v0: index + 1, length: files.length }));
        const sending = await shrinkImage(item.file);
        if (sending.size > maxPhotoBytes) {
          throw new Error(L("10MB以内の写真にしてください"));
        }
        const signed = await apiFetch<CloudinarySignature>("/v1/uploads/image", { method: "POST", token });
        setStatus("");
        setUploadPhase("upload");
        setUploadFile(sending);
        setUpload({ loaded: 0, total: sending.size, percent: 0 });
        const result = await uploadToCloudinary("image", sending, signed, setUpload);
        if (result.public_id !== signed.public_id) {
          throw new Error(L("写真のアップロードに失敗しました"));
        }
        imageIDs.push(result.public_id);
      }
      setUpload((current) => (current ? { ...current, loaded: current.total, percent: 100 } : current));
      setUploadPhase("saving");
      const payload = { ...parsed.data, kind: "recruitment", image_public_ids: imageIDs };
      const post = initial
        ? await apiFetch<Post>(`/v1/posts/${initial.id}`, {
            method: "PATCH",
            token,
            body: JSON.stringify(payload),
          })
        : await apiFetch<Post>("/v1/posts", {
            method: "POST",
            token,
            body: JSON.stringify({ ...payload, request_key: postRequestKey() }),
          });
      clearHomeFeeds();
      // 編集のあとは編集画面を履歴から外し、ヘッダーの戻るで編集画面に戻らないようにする。
      (initial ? router.replace : router.push)(initial ? (returnTo === "me" ? `/posts/${post.id}?from=me` : `/posts/${post.id}`) : "/?sort=new");
    } catch (e) {
      setError(apiErrorText(e, e instanceof Error ? e.message : L("保存に失敗しました")));
      setStatus("");
      setUpload(null);
      setUploadFile(null);
      release();
    }
  }

  const photoCount = kept.length + files.length;

  return (
    <form onSubmitCapture={validateLength} onSubmit={onSubmit} className="space-y-4">
      <label className="block text-sm font-medium">{L("チーム名")}<Input className={fieldClass} charLimit={120} value={title} onChange={(e) => setTitle(e.target.value)} />
      </label>
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">{L("活動場所")}</legend>
        <div className="max-h-48 overflow-y-auto rounded-md border border-white/25 glass bg-white/8 p-2">
          <ul className="grid grid-cols-3 gap-1">
            {PREFECTURES.map((prefecture) => (
              <li key={prefecture.code}>
                <label className="flex min-h-11 items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={prefectures.includes(prefecture.code)}
                    onChange={() => togglePrefecture(prefecture.code)}
                  />
                  {prefecture.name}
                </label>
              </li>
            ))}
          </ul>
        </div>
        <Input
          className={fieldClass}
          charLimit={80}
          placeholder={L("〇〇競技場")}
          value={venue}
          onChange={(e) => setVenue(e.target.value)}
          aria-label={L("活動場所の詳細")}
        />
      </fieldset>
      <label className="block text-sm font-medium">{L("活動時間")}<Input
          className={fieldClass}
          charLimit={80}
          placeholder={L("毎週火曜 19:00–21:00")}
          value={schedule}
          onChange={(e) => setSchedule(e.target.value)}
        />
      </label>
      <label className="block text-sm font-medium">{L("男女比")}<Input
          className={fieldClass}
          charLimit={80}
          placeholder={L("男性7：女性3")}
          value={genderRatio}
          onChange={(e) => setGenderRatio(e.target.value)}
        />
      </label>
      <label className="block text-sm font-medium">{L("平均年齢")}<Input
          className={fieldClass}
          charLimit={80}
          placeholder={L("25歳")}
          value={averageAge}
          onChange={(e) => setAverageAge(e.target.value)}
        />
      </label>
      <label className="block text-sm font-medium">{L("募集年齢")}<Input
          className={fieldClass}
          charLimit={80}
          placeholder={L("18〜30歳")}
          value={recruitAge}
          onChange={(e) => setRecruitAge(e.target.value)}
        />
      </label>
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">{L("SNSのURL")}</legend>
        {links.map((link, index) => (
          <div key={index} className="flex items-center gap-2">
            <Input
              type="url"
              inputMode="url"
              charLimit={500}
              placeholder="https://"
              value={link}
              aria-label={L("SNSのURL {v0}", { v0: index + 1 })}
              onChange={(e) =>
                setLinks((current) => current.map((item, i) => (i === index ? e.target.value : item)))
              }
            />
            {links.length > 1 ? (
              <button
                type="button"
                className="shrink-0 text-sm text-slate-200 transition active:scale-[0.98]"
                onClick={() => setLinks((current) => current.filter((_, i) => i !== index))}
              >{L("削除")}</button>
            ) : null}
          </div>
        ))}
        <button
          type="button"
          className="text-sm text-blue-400 transition active:scale-[0.98] disabled:text-slate-600"
          disabled={links.length >= 4}
          onClick={() => setLinks((current) => [...current, ""])}
        >{L("URLを追加")}</button>
      </fieldset>
      <label className="block text-sm font-medium">{L("詳細")}<Textarea rows={10} className="mt-1" charLimit={10000} value={body} onChange={(e) => setBody(e.target.value)} />
      </label>
      <div className="space-y-2">
        <p className="text-sm font-medium">{L("チームの写真")}</p>
        <FormError message={photoNotice} />
        {kept.length > 0 || files.length > 0 ? (
          <ul className="grid grid-cols-3 gap-2">
            {kept.map((photo) => (
              <li key={photo.public_id} className="space-y-1">
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img src={photo.url} alt="" className="aspect-[4/3] w-full rounded-md bg-black/25 object-cover" />
                <button
                  type="button"
                  className="text-sm text-slate-200 transition active:scale-[0.98]"
                  onClick={() => {
                    setPhotoNotice("");
                    setKept((current) => current.filter((item) => item.public_id !== photo.public_id));
                  }}
                >{L("削除")}</button>
              </li>
            ))}
            {files.map((preview) => (
              <li key={preview.url} className="space-y-1">
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img src={preview.url} alt="" className="aspect-[4/3] w-full rounded-md bg-black/25 object-cover" />
                <button
                  type="button"
                  className="text-sm text-slate-200 transition active:scale-[0.98]"
                  onClick={() => {
                    setPhotoNotice("");
                    URL.revokeObjectURL(preview.url);
                    setFiles((current) => current.filter((item) => item !== preview));
                  }}
                >{L("削除")}</button>
              </li>
            ))}
          </ul>
        ) : null}
        {photoCount < maxPhotos ? (
          <input
            aria-label={L("チームの写真")}
            className="block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
            type="file"
            accept="image/jpeg,image/png,image/webp,image/gif,image/heic,image/heif"
            multiple
            onChange={(e) => {
              addFiles(e.target.files);
              e.target.value = "";
            }}
            disabled={submitting}
          />
        ) : null}
      </div>
      {upload ? (
        <UploadProgress
          noun="写真"
          phase={uploadPhase}
          progress={upload}
          fileName={uploadFile?.name}
          fileSize={uploadFile?.size}
        />
      ) : submitting ? <SubmittingProgress label={initial ? L("投稿を更新しています") : L("投稿を送信しています")} /> : null}
      {status ? <p className="text-sm text-slate-200">{status}</p> : null}
      <FormError message={error} />
      <Button type="submit" className="w-full" disabled={submitting}>
        {submitting ? (initial ? L("更新しています") : L("送っています")) : initial ? L("更新する") : L("投稿する")}
      </Button>
    </form>
  );
}
