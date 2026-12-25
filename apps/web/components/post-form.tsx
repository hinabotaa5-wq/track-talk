"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { zodResolver } from "@hookform/resolvers/zod";
import { loginPathFrom } from "@/lib/safe-next";
import { useForm } from "react-hook-form";
import { postSchema } from "@/lib/validators";
import type { z } from "zod";
import { Textarea } from "./ui/textarea";
import { Button } from "./ui/button";
import { UploadProgress } from "./upload-progress";
import { SubmittingProgress } from "./submitting-progress";
import type { Post } from "@/lib/types";
import { apiFetch, apiErrorText } from "@/lib/api";
import { uploadToCloudinary, type CloudinarySignature, type CloudinaryUploadProgress } from "@/lib/cloudinary-upload";
import { shrinkImage } from "@/lib/shrink-image";
import { useActionLock } from "@/lib/use-action-lock";
import { usePostRequestKey } from "@/lib/use-post-request-key";
import { useAuth } from "./auth-provider";
import { clearHomeFeeds } from "@/lib/home-feed-cache";
import { useRouter } from "next/navigation";
import { useState } from "react";

type Values = z.infer<typeof postSchema>;

const maxPhotoBytes = 10 * 1024 * 1024;

export function PostForm({ initial, returnTo }: { initial?: Post; returnTo?: "me" }) {
  const { token, session } = useAuth();
  const router = useRouter();
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const [upload, setUpload] = useState<CloudinaryUploadProgress | null>(null);
  const [uploadPhase, setUploadPhase] = useState<"upload" | "saving">("upload");
  const [photo, setPhoto] = useState<File | null>(null);
  const { pending, acquire, release } = useActionLock();
  const postRequestKey = usePostRequestKey();
  const form = useForm<Values>({
    resolver: zodResolver(postSchema),
    defaultValues: {
      body: initial?.body ?? "",
    },
  });

  async function onSubmit(values: Values) {
    if (!session) {
      router.push(loginPathFrom(window.location));
      return;
    }
    const validatesTextContent = !initial || initial.kind === "text";
    if (validatesTextContent && !values.body.trim() && !photo && !initial?.thumbnail_url) {
      setError(L("詳細か写真を入力してください"));
      return;
    }
    if (!acquire()) return;
    setError("");
    setStatus("");
    setUpload(null);
    const payload: { title: string; body: string; image_public_id?: string } = {
      title: "",
      body: values.body,
    };
    try {
      if (!initial && photo) {
        const looksLikeImage = photo.type.startsWith("image/") || /\.(jpe?g|png|webp|gif|heic|heif)$/i.test(photo.name);
        if (!looksLikeImage) {
          setError(L("写真ファイルを選んでください"));
          release();
          return;
        }
        setStatus(L("アップロードの準備をしています…"));
        const [sending, signed] = await Promise.all([
          shrinkImage(photo),
          apiFetch<CloudinarySignature>("/v1/uploads/image", { method: "POST", token }),
        ]);
        if (sending.size > maxPhotoBytes) {
          setError(L("10MB以内の写真にしてください"));
          setStatus("");
          release();
          return;
        }
        setStatus("");
        setUploadPhase("upload");
        setUpload({ loaded: 0, total: sending.size, percent: 0 });
        const result = await uploadToCloudinary("image", sending, signed, setUpload);
        if (result.public_id !== signed.public_id) {
          throw new Error(L("写真のアップロードに失敗しました"));
        }
        payload.image_public_id = result.public_id;
        setUpload((current) => (current ? { ...current, loaded: current.total, percent: 100 } : current));
        setUploadPhase("saving");
        setStatus("");
      }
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
      release();
    }
  }

  return (
    <form onSubmitCapture={validateLength} onSubmit={form.handleSubmit(onSubmit)} className="space-y-4">
      {!initial ? (
        <label className="block text-sm font-medium">{L("写真")}<input
            className="mt-1 block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
            type="file"
            accept="image/jpeg,image/png,image/webp,image/gif,image/heic,image/heif"
            onChange={(e) => setPhoto(e.target.files?.[0] ?? null)}
            disabled={pending}
          />
        </label>
      ) : initial.thumbnail_url ? (
        // eslint-disable-next-line @next/next/no-img-element
        <img src={initial.thumbnail_url} alt="" className="max-h-80 w-full rounded-md bg-black/25 object-contain" />
      ) : null}
      <label className="block text-sm font-medium">{L("詳細")}<Textarea charLimit={10000} rows={3} className="mt-1" {...form.register("body")} />
      </label>
      {form.formState.errors.body ? (
        <p className="text-sm text-red-400">{form.formState.errors.body.message}</p>
      ) : null}
      {upload ? (
        <UploadProgress noun="写真" phase={uploadPhase} progress={upload} fileName={photo?.name} fileSize={photo?.size} />
      ) : pending ? <SubmittingProgress label={initial ? L("投稿を更新しています") : L("投稿を送信しています")} /> : null}
      {status ? <p className="text-sm text-slate-200">{status}</p> : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      <Button type="submit" className="w-full" disabled={pending}>
        {pending ? (initial ? L("更新しています") : L("送っています")) : initial ? L("更新する") : L("投稿する")}
      </Button>
    </form>
  );
}
