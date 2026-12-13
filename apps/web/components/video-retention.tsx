"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";
import { useConfirm } from "@/components/confirm-dialog";
import { useLocale } from "@/components/locale-provider";
import { Button } from "@/components/ui/button";
import { apiDownloadBlob, apiErrorText, apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";

const consentVersion = "video-retention-2026-12-13";
export type VideoRetentionKind = "review" | "contract" | "consultation";

type Asset = {
  id: string;
  owner: "player" | "coach";
  state: "active" | "deletion_pending" | "deleted" | "shared_retained";
  download: boolean;
};

type Retention = {
  role: "player" | "coach" | "buyer";
  status: string;
  assets: Asset[];
  policy: "legacy" | "default30" | "extended";
  player_until: string | null;
  coach_until: string | null;
  clarification_due: string | null;
  selection_deadline: string | null;
  extension_limit: string | null;
  coach_consented: boolean;
  can_extend: boolean;
  can_revoke: boolean;
  can_export_text: boolean;
  deletable: boolean;
  access_closed: boolean;
  purged?: boolean;
};

export function VideoRetentionPurchaseNotice() {
  return <p className="rounded-xl border border-white/15 bg-white/5 p-3 text-sm leading-relaxed text-slate-200">
    {L("動画は、やりとりが終わってから30日間見返せます。その後は削除され、回答の文章だけが残ります。消える前にお知らせし、ダウンロードや最大180日までの延長を選べます。コーチの見本動画は、コーチの同意がない場合はやりとり終了から30日で削除されます。")}
  </p>;
}

export function retentionDateTime(value: string, locale: "ja" | "en") {
  return new Intl.DateTimeFormat(locale === "en" ? "en" : "ja-JP", {
    year: "numeric", month: "long", day: "numeric", hour: "numeric", minute: "2-digit", timeZoneName: "short",
    ...(locale === "ja" ? { timeZone: "Asia/Tokyo" } : {}),
  }).format(new Date(value));
}

function downloadLocal(blob: Blob, filename: string) {
  const href = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = href;
  link.download = filename;
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(href), 30_000);
}

function assetName(asset: Asset, index: number) {
  if (asset.owner === "coach") return L("コーチの動画 {number}", { number: index + 1 });
  return L("選手の動画 {number}", { number: index + 1 });
}

export function VideoRetentionPanel({ kind, id, token, onChange, revision }: {
  kind: VideoRetentionKind;
  id: string;
  token: string | null;
  onChange?: (videosChanging?: boolean) => void;
  revision?: string | number;
}) {
  const locale = useLocale();
  const confirm = useConfirm();
  const path = `/v1/me/video-retention/${kind}/${id}`;
  const [retention, setRetention] = useState<Retention | null>(null);
  const [pending, setPending] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState("");
  const [showSelection, setShowSelection] = useState(false);
  const [days, setDays] = useState(180);
  const [agreed, setAgreed] = useState(false);
  const [now] = useState(() => Date.now());

  const get = useCallback(() => apiFetch<Retention>(path, { token }), [path, token]);
  useEffect(() => {
    if (!token) return;
    let active = true;
    void get().then((value) => {
      if (active && value && Array.isArray(value.assets)) setRetention(value);
    }).catch(() => {
      if (active) setError(L("動画の保持情報を取得できませんでした"));
    });
    return () => { active = false; };
  }, [get, token, revision]);

  async function change(method: "PUT" | "DELETE", suffix: string, data?: object) {
    if (pending) return;
    setPending(true);
    setError("");
    const deleteNow = method === "DELETE";
    if (deleteNow) {
      setDeleting(true);
      onChange?.(true);
    }
    try {
      await apiFetch<void>(path + suffix, { method, token, body: data ? JSON.stringify(data) : undefined });
      setRetention(await get());
      setShowSelection(false);
      setAgreed(false);
    } catch (err) {
      setError(apiErrorText(err, L("動画の保持設定を変更できませんでした")));
    } finally {
      if (deleteNow) setDeleting(false);
      setPending(false);
      onChange?.();
    }
  }

  async function download(asset?: Asset) {
    setError("");
    try {
      const file = asset ? `/videos/${encodeURIComponent(asset.id)}` : "/response.txt";
      const blob = await apiDownloadBlob(path + file, token);
      downloadLocal(blob, asset ? "tracktalk-video.mp4" : "tracktalk-response.txt");
    } catch (err) {
      setError(apiErrorText(err, L("ダウンロードできませんでした")));
    }
  }

  async function remove() {
    if (!await confirm({
      title: L("今すぐ動画を削除しますか？"),
      body: L("回答の文章は残ります。動画は戻せません。完全消去まで最大60日程度かかる場合があります。発行済みの再生URLは、動画の削除とキャッシュの無効化が反映されるまで使える場合があります。共用の見本動画はファイルが残り、発行済みURLから再生できる場合があります。"),
      confirmLabel: L("今すぐ削除する"),
    })) return;
    await change("DELETE", "/videos");
  }

  if (!retention || (retention.assets.length === 0 && !retention.clarification_due && !retention.purged)) {
    return error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null;
  }
  const active = retention.assets.some((asset) => asset.state === "active");
  const distinctDeadlines = retention.player_until !== retention.coach_until && retention.assets.some((asset) => asset.owner === "coach");
  const pendingDeletion = deleting || retention.assets.some((asset) => asset.state === "deletion_pending");
  const defaultOrExtended = retention.role !== "coach" && active && !retention.access_closed && !deleting;
  const format = (value: string) => retentionDateTime(value, locale);
  return (
    <section className="space-y-3 rounded-2xl border border-white/20 bg-white/5 p-4" aria-label={L("動画の保持管理")}>
      <h2 className="font-semibold">{L("動画の保持管理")}</h2>
      {retention.clarification_due && Date.parse(retention.clarification_due) > now ? (
        <p className="text-sm text-slate-200">{L("確認質問の補足期限は{date}です。", { date: format(retention.clarification_due) })}</p>
      ) : null}
      {retention.access_closed ? <p className="text-sm text-slate-300">{L("このやりとりの閲覧期間は終了しました。")}</p> : null}
      {defaultOrExtended ? (
        <div className="space-y-1 text-sm text-slate-200">
          {retention.player_until
            ? <p>{L(distinctDeadlines ? "選手の動画は{date}まで見返せます（その後、順次削除されます）。" : "この動画は{date}まで見返せます（その後、順次削除されます）。", { date: format(retention.player_until) })}</p>
            : <p>{L(retention.status === "returned" || retention.status === "clarifying" ? "確認質問のやりとりが終わってから30日間見返せます。" : "やりとりが終わってから30日間見返せます。")}</p>}
          {distinctDeadlines && retention.coach_until ? <p>{L("コーチの動画は{date}まで見返せます（その後、順次削除されます）。", { date: format(retention.coach_until) })}</p> : null}
          {!retention.coach_consented && retention.assets.some((asset) => asset.owner === "coach")
            ? <p>{L("コーチの同意がない場合、コーチ素材は延長の対象外です。")}</p> : null}
          {retention.selection_deadline ? <p>{L("既存注文の選択期限は{date}です。選択しなければ選択期限後に削除されます。", { date: format(retention.selection_deadline) })}</p> : null}
        </div>
      ) : null}
      {pendingDeletion ? <p role="status" className="text-sm">{L("削除手続き中")}</p> : null}
      {!active && !pendingDeletion && retention.role !== "coach" ? (
        <p className="text-sm">{L("動画は削除済みです。回答の文章は引き続き見られます。動画は復元できません。")}</p>
      ) : null}
      <ul className="space-y-2">
        {retention.assets.map((asset, index) => (
          asset.state === "shared_retained"
            ? <li className="text-sm" key={asset.id}>{L("この注文からは削除されました")}</li>
            : asset.download && !deleting
              ? <li key={asset.id}><Button type="button" variant="secondary" onClick={() => void download(asset)}>{L("{video}をダウンロード", { video: assetName(asset, retention.assets.slice(0, index).filter((item) => item.owner === asset.owner).length) })}</Button></li>
              : null
        ))}
      </ul>
      {retention.assets.some((asset) => asset.download) ? <p className="text-xs leading-relaxed text-slate-300">
        {L("ダウンロードできる動画は、長辺最大1280px・最長60秒のMP4縮小版です。元のファイルは取得できません。本人の練習の見返しと比較にだけ使用できます。投稿・配布・販売・指導内容への再利用はできません。他の人が写っている場合は許可なく公開しないでください。ダウンロード後の保管は本人の責任です。")}
      </p> : null}
      <div className="flex flex-wrap gap-2">
        {retention.can_export_text ? <Button type="button" variant="secondary" onClick={() => void download()}>{L("回答の文章をダウンロード")}</Button> : null}
        {retention.can_extend && !showSelection ? <Button type="button" variant="secondary" onClick={() => setShowSelection(true)}>{L("保持を延ばす")}</Button> : null}
        {retention.can_revoke ? <Button type="button" variant="secondary" disabled={pending} onClick={() => void change("PUT", "/selection", { revoke: true })}>{L("保持延長を取り消す")}</Button> : null}
        {retention.deletable ? <Button type="button" variant="secondary" disabled={pending} onClick={() => void remove()}>{L("今すぐ削除する")}</Button> : null}
      </div>
      {showSelection && retention.can_extend ? (
        <form className="space-y-3" onSubmit={(event) => {
          event.preventDefault();
          if (agreed) void change("PUT", "/selection", { days, version: consentVersion });
        }}>
          <label className="block text-sm">
            {L("やりとり終了からの保持日数")}
            <input className="ml-2 w-20 rounded border border-white/25 bg-slate-900 p-2" type="number" min={retention.selection_deadline ? 30 : 31} max={180} value={days} onChange={(event) => setDays(event.target.valueAsNumber)} required />
          </label>
          {retention.extension_limit ? <p className="text-xs text-slate-300">{L("延長の上限は{date}です。", { date: format(retention.extension_limit) })}</p> : null}
          <label className="flex gap-2 text-sm leading-relaxed">
            <input type="checkbox" className="mt-1 self-start" checked={agreed} onChange={(event) => setAgreed(event.target.checked)} />
            <span>{L("保持延長に同意します。動画は米国に保存され、CDNで配信されます。保存先とDPA（データ処理契約）は結んでいません。保持中はいつでも削除でき、完全消去まで最大60日程度かかる場合があります。コーチの通常閲覧はやりとりの終了までです。追加相談、補足確認、通報、紛争、返金に必要な対応では閲覧する場合があります。")}</span>
          </label>
          <Button type="submit" disabled={pending || !agreed}>{L("選んだ期間で保持する")}</Button>
          <Button type="button" variant="secondary" onClick={() => setShowSelection(false)}>{L("キャンセル")}</Button>
        </form>
      ) : null}
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
    </section>
  );
}

export function CoachVideoRetentionConsent({ token }: { token: string | null }) {
  const path = "/v1/coach/me/video-retention-consent";
  const confirm = useConfirm();
  const [consented, setConsented] = useState<boolean | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!token) return;
    let active = true;
    void apiFetch<{ consented: boolean }>(path, { token }).then((r) => {
      if (active) setConsented(r.consented);
    }).catch(() => {});
    return () => { active = false; };
  }, [token]);

  async function change() {
    const consent = !consented;
    const title = L(consent ? "コーチ素材の保持延長に同意しますか？" : "コーチ素材の保持延長への同意を撤回しますか？");
    const body = L(consent ? "選手が保持延長を選んだ場合、見本・回答動画もやりとり終了から最大180日まで保持します。自分の投稿動画はいつでも削除できます。" : "撤回は今後の注文に適用されます。すでに受けた注文の素材は個別に削除できます。");
    if (!await confirm({ title, body, confirmLabel: L(consent ? "同意する" : "同意を撤回する") })) return;
    setError("");
    setPending(true);
    try {
      await apiFetch<void>(path, { method: "PUT", token, body: JSON.stringify({ consent, version: consentVersion }) });
      setConsented(consent);
    } catch (err) {
      setError(apiErrorText(err, L("動画の保持設定を変更できませんでした")));
    } finally {
      setPending(false);
    }
  }

  if (consented === null) return null;
  return <section className="space-y-3 rounded-xl border border-white/20 bg-white/5 p-4">
    <h2 className="font-semibold">{L("コーチ素材の保持延長")}</h2>
    <p className="text-sm">{L("選手が保持延長を選んだ場合、見本・回答動画もやりとり終了から最大180日まで保持します。自分の投稿動画はいつでも削除できます。")}</p>
    <Link href="/legal/coach-terms" className="text-sm text-blue-300 underline">{L("コーチ利用条件")}</Link>
    <div><Button type="button" variant="secondary" disabled={pending} onClick={() => void change()}>{L(consented ? "同意を撤回する" : "同意する")}</Button></div>
    {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
  </section>;
}
