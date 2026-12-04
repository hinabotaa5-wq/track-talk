"use client";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useAuth } from "@/components/auth-provider";
import { apiErrorText, apiFetch } from "@/lib/api";
import { uploadToCloudinary, type CloudinarySignature } from "@/lib/cloudinary-upload";
import { coachEventLabels, coachEvents } from "@/lib/coach-recruit";
import { formatDateTime } from "@/lib/format";
import { L } from "@/lib/i18n";
import { shrinkImage } from "@/lib/shrink-image";
import { BestRecordDisplayField } from "@/components/best-record-display-field";
import type { BestRecordDisplay, CoachEvent, CoachInvite } from "@/lib/types";
import Link from "next/link";
import { useEffect, useState, type FormEvent } from "react";

const maxPhotoBytes = 10 * 1024 * 1024;
const blank = { label: "", name: "", events: [] as CoachEvent[], best_record: "", best_record_display: "best_record" as BestRecordDisplay, achievements: "", years: "", sns_urls: "", hitokoto: "", country_code: "JP", desired_standard_price_yen: "", desired_premium_price_yen: "" };

export default function CoachInvitesAdmin() {
  const { token } = useAuth();
  const [draft, setDraft] = useState(blank);
  const [photo, setPhoto] = useState<File | null>(null);
  const [invites, setInvites] = useState<CoachInvite[]>([]);
  const [issued, setIssued] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});

  useEffect(() => {
    if (!token) return;
    let live = true;
    apiFetch<{ invites: CoachInvite[] }>("/v1/admin/coaching/invite-codes", { token })
      .then((data) => { if (live) setInvites(data.invites); })
      .catch((e) => { if (live) setError(apiErrorText(e, L("読み込めませんでした"))); });
    return () => { live = false; };
  }, [token]);

  function toggle(event: CoachEvent) {
    setDraft((current) => ({ ...current, events: current.events.includes(event) ? current.events.filter((value) => value !== event) : [...current.events, event] }));
  }

  async function uploadPhoto(file: File) {
    if (!file.type.startsWith("image/") && !/\.(jpe?g|png|webp|heic|heif)$/i.test(file.name)) throw new Error(L("写真ファイルを選んでください"));
    const sending = await shrinkImage(file);
    if (sending.size > maxPhotoBytes) throw new Error(L("10MB以内の写真にしてください"));
    const signed = await apiFetch<CloudinarySignature>("/v1/uploads/image", { method: "POST", token });
    const uploaded = await uploadToCloudinary("image", sending, signed, () => {});
    if (uploaded.public_id !== signed.public_id) throw new Error(L("写真のアップロードに失敗しました"));
    return uploaded.public_id;
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    const missing: Record<string, string> = {};
    if (!photo) missing.photo_public_id = L("顔写真を選んでください");
    if (!draft.name.trim()) missing.name = L("名前を入力してください");
    if (!draft.events.length) missing.events = L("担当種目を1つ以上選んでください");
    if (!draft.best_record.trim()) missing.best_record = L("記録を入力してください");
    if (!draft.achievements.trim()) missing.achievements = L("成績や指導経験を入力してください");
    if (!draft.sns_urls.split("\n").some(Boolean)) missing.sns_urls = L("SNS・ホームページを1件以上入力してください");
    if (Object.keys(missing).length) { setFields(missing); return; }
    if (!photo) return;
    setPending(true); setError(""); setFields({}); setIssued("");
    try {
      const photo_public_id = await uploadPhoto(photo);
      const data = await apiFetch<{ invite: CoachInvite }>("/v1/admin/coaching/invite-codes", {
        method: "POST", token,
        body: JSON.stringify({ ...draft, photo_public_id, years: draft.years ? Number(draft.years) : 0,
          sns_urls: draft.sns_urls.split("\n").map((value) => value.trim()).filter(Boolean),
          desired_standard_price_yen: draft.desired_standard_price_yen ? Number(draft.desired_standard_price_yen) : null,
          desired_premium_price_yen: draft.desired_premium_price_yen ? Number(draft.desired_premium_price_yen) : null }),
      });
      setIssued(data.invite.code); setInvites((current) => [data.invite, ...current]); setDraft(blank); setPhoto(null);
    } catch (e) {
      const request = e as { fields?: Record<string, string> };
      if (request.fields) setFields(request.fields); else setError(apiErrorText(e, L("発行できませんでした")));
    } finally { setPending(false); }
  }

  async function remove(code: string) {
    if (!confirm(L("この未使用の招待コードを削除しますか？"))) return;
    setPending(true); setError("");
    try { await apiFetch(`/v1/admin/coaching/invite-codes/${code}`, { method: "DELETE", token }); setInvites((current) => current.filter((invite) => invite.code !== code)); }
    catch (e) { setError(apiErrorText(e, L("削除できませんでした"))); }
    finally { setPending(false); }
  }
  const field = (name: string) => fields[name] ? <p className="text-xs text-red-400">{fields[name]}</p> : null;

  return <div className="mx-auto max-w-lg space-y-6">
    <div><h1 className="text-2xl font-bold">{L("コーチ招待コード")}</h1><p className="mt-1 text-sm text-slate-200">{L("本人に渡す前に、コーチプロフィールを用意します。")}</p></div>
    <form onSubmit={submit} className="space-y-4 rounded-xl border border-white/20 bg-white/10 p-4">
      <label className="block text-sm">{L("運営用メモ（任意）")}<Input value={draft.label} maxLength={80} onChange={(e) => setDraft({ ...draft, label: e.target.value })} />{field("label")}</label>
      <label className="block text-sm">{L("名前")}<Input required value={draft.name} maxLength={80} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />{field("name")}</label>
      <fieldset><legend className="text-sm">{L("担当種目(複数可)")}</legend><div className="mt-2 flex flex-wrap gap-2">{coachEvents.map((event) => <button key={event} type="button" aria-pressed={draft.events.includes(event)} onClick={() => toggle(event)} className={`rounded-full border px-3 py-1 text-sm ${draft.events.includes(event) ? "border-blue-400 bg-blue-500/30" : "border-white/25"}`}>{coachEventLabels[event]}</button>)}</div>{field("events")}</fieldset>
      <label className="block text-sm">{L("記録")}<Input required value={draft.best_record} maxLength={200} onChange={(e) => setDraft({ ...draft, best_record: e.target.value })} />{field("best_record")}</label>
      <BestRecordDisplayField name="invite-best-record-display" value={draft.best_record_display} onChange={(v) => setDraft({ ...draft, best_record_display: v })} />
      {field("best_record_display")}
      <label className="block text-sm">{L("成績や指導経験")}<Textarea required rows={3} value={draft.achievements} maxLength={500} onChange={(e) => setDraft({ ...draft, achievements: e.target.value })} />{field("achievements")}</label>
      <label className="block text-sm">{L("指導歴の年数（任意）")}<Input inputMode="numeric" value={draft.years} onChange={(e) => setDraft({ ...draft, years: e.target.value })} />{field("years")}</label>
      <label className="block text-sm">{L("SNS・ホームページ")}<Textarea required rows={3} value={draft.sns_urls} onChange={(e) => setDraft({ ...draft, sns_urls: e.target.value })} />{field("sns_urls")}</label>
      <label className="block text-sm">{L("ひとこと")}<Input value={draft.hitokoto} maxLength={100} onChange={(e) => setDraft({ ...draft, hitokoto: e.target.value })} />{field("hitokoto")}</label>
      <label className="block text-sm">{L("国コード")}<Input required value={draft.country_code} maxLength={2} onChange={(e) => setDraft({ ...draft, country_code: e.target.value.toUpperCase() })} />{field("country_code")}</label>
      <label className="block text-sm">{L("希望価格スタンダード（円・任意）")}<Input inputMode="numeric" value={draft.desired_standard_price_yen} onChange={(e) => setDraft({ ...draft, desired_standard_price_yen: e.target.value })} />{field("desired_standard_price_yen")}</label>
      <label className="block text-sm">{L("希望価格プレミアム（円・任意）")}<Input inputMode="numeric" value={draft.desired_premium_price_yen} onChange={(e) => setDraft({ ...draft, desired_premium_price_yen: e.target.value })} />{field("desired_premium_price_yen")}</label>
      <label className="block text-sm">{L("顔写真")}<input type="file" accept="image/jpeg,image/png,image/webp,image/heic,image/heif" onChange={(e) => setPhoto(e.target.files?.[0] ?? null)} />{field("photo_public_id")}</label>
      <Button type="submit" className="w-full" disabled={pending || !photo}>{L("招待コードを発行する")}</Button>
    </form>
    {issued ? <div className="rounded-xl border border-green-400/40 bg-green-500/15 p-4"><p className="text-sm">{L("発行した招待コード")}</p><code className="mt-1 block text-xl font-bold tracking-widest">{issued}</code><Button type="button" className="mt-3" onClick={() => void navigator.clipboard.writeText(issued)}>{L("コードをコピー")}</Button></div> : null}
    {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
    <section className="space-y-3"><h2 className="text-lg font-semibold">{L("発行済みの招待コード")}</h2>{invites.length === 0 ? <p className="text-sm text-slate-200">{L("発行済みのコードはありません")}</p> : <ul className="space-y-2">{invites.map((invite) => <li key={invite.code} className="rounded-xl border border-white/20 p-3 text-sm"><p className="font-semibold">{invite.code} · {invite.name} ({invite.country_code})</p><p className="text-xs text-slate-300">{L("発行 {v0}", { v0: formatDateTime(invite.created_at) })} · {invite.used_at ? L("使用済み {v0}", { v0: formatDateTime(invite.used_at) }) : L("未使用")}{invite.best_record_display === "active_coach" ? <> · {L("記録の表示：『現役コーチ』と表示")}</> : null}</p>{!invite.used_at ? <button type="button" disabled={pending} onClick={() => void remove(invite.code)} className="mt-2 text-red-300 underline">{L("削除")}</button> : null}</li>)}</ul>}</section>
    <Link href="/admin" className="text-sm text-blue-300 underline">{L("管理画面へ")}</Link>
  </div>;
}
