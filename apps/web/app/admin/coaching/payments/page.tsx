"use client";

import { validateLength } from "@/lib/validate-length";
import { AdminChargebackDeterminations } from "./chargebacks";
import { useAuth } from "@/components/auth-provider";
import { CoachingGate } from "@/components/coaching-gate";
import { useConfirm } from "@/components/confirm-dialog";
import { PageLoading } from "@/components/page-loading";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { formatDateTime, formatYen } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

// refunded_yen は返金済みの累計。Stripe ダッシュボードで一部だけ返金した支払いは partially_refunded（一部返金）になる。
type Payment = { id: string; source: "review" | "consultation"; amount_yen: number; refunded_yen?: number; status: string; created_at: string; minor?: boolean };
// 18歳未満の本人が自分で払った動画添削・追加質問の返金（自動の返金を含む）。admin_* は管理画面から返金した分。
type MinorRefundCounts = { review_count: number; review_amount_yen: number; consultation_count: number; consultation_amount_yen: number; admin_count: number; admin_amount_yen: number };
type Refund = { id: string; payment_id: string; source: string; amount_yen: number; reason: string; reason_category?: string | null; admin_id: string | null; origin: string; status: string; failure: string | null; stripe_refund_id: string | null; created_at: string };
type Adjustment = { id: string; coach_id: string | null; refund_id: string | null; dispute_id?: string | null; kind?: string; amount_yen: number; applied_yen: number; remaining_yen: number; canceled_yen?: number; compensation?: { amount_yen: number; earning_id: string; payout_id: string | null } | null };
type Data = { payments: Payment[]; refunds: Refund[]; adjustments: Adjustment[]; has_more?: boolean; page?: number; minor_refunds?: { month: MinorRefundCounts; total: MinorRefundCounts } };

function minorRefundLine(label: string, c: MinorRefundCounts) {
 return `${label}：スタンダード ${c.review_count}件 ${formatYen(c.review_amount_yen)} · 追加質問 ${c.consultation_count}件 ${formatYen(c.consultation_amount_yen)}（うち管理画面から ${c.admin_count}件 ${formatYen(c.admin_amount_yen)}）`;
}
const statusLabels: Record<string, string> = { captured: "確定済み", paid: "支払い済み", refund_pending: "返金処理中", partially_refunded: "一部返金", refunded: "返金済み", pending: "処理中", succeeded: "完了", failed: "失敗" };
// 返金の理由区分（本体 #1594）。区分でコーチ報酬の差引きが決まる。
const categoryLabels: Record<string, string> = { coach_or_undelivered: "コーチ起因または未提供（報酬を差し引く）", other: "それ以外（運営者起因・利用者都合・未成年取消し等。提供済み分の報酬は差し引かない）" };

function PaymentAdmin() {
 const { token } = useAuth();
 const [data, setData] = useState<Data | null>(null);
 const [error, setError] = useState("");
 const [message, setMessage] = useState("");
 const [reasons, setReasons] = useState<Record<string, string>>({});
 const [categories, setCategories] = useState<Record<string, string>>({});
 const [page, setPage] = useState(1);
 const [filters, setFilters] = useState({ coach: "", refund: "", unapplied: false });
 const [draft, setDraft] = useState(filters);
 const params = new URLSearchParams();
 if (page > 1) params.set("page", String(page));
 if (filters.coach) params.set("coach_id", filters.coach);
 if (filters.refund) params.set("refund_id", filters.refund);
 if (filters.unapplied) params.set("unapplied", "true");
 const endpoint = "/v1/admin/coaching/payments" + (params.size ? `?${params}` : "");
 const { pending, acquire, release } = useActionLock();
 const confirmDialog = useConfirm();
 const load = useCallback(async () => setData(await apiFetch<Data>(endpoint, { token })), [token, endpoint]);
 useEffect(() => {
  if (!token) return;
  let cancelled = false;
  apiFetch<Data>(endpoint, { token }).then(d => { if (!cancelled) setData(d); }).catch(err => { if (!cancelled) setError(err instanceof ApiRequestError ? err.message : "読み込めませんでした"); });
  return () => { cancelled = true; };
 }, [token, endpoint]);
 async function refund(p: Payment) {
  const key = `${p.source}:${p.id}`;
  const reason = (reasons[key] ?? "").trim();
  if (!reason) { setError("返金理由を入力してください"); return; }
  const category = categories[key] ?? "";
  if (!categoryLabels[category]) { setError("返金の理由区分を選んでください"); return; }
  const remaining = p.amount_yen - (p.refunded_yen ?? 0);
  const partial = p.status === "partially_refunded";
  const ok = partial
   ? await confirmDialog({ title: "残額を返金しますか？", body: `返金済み${formatYen(p.refunded_yen ?? 0)}を除いた残り${formatYen(remaining)}を返金します。理由区分：${categoryLabels[category]}。理由：${reason}`, confirmLabel: "残額を返金する" })
   : await confirmDialog({ title: "全額返金しますか？", body: `${formatYen(p.amount_yen)}を返金します。理由区分：${categoryLabels[category]}。理由：${reason}`, confirmLabel: "全額返金する" });
  if (!ok) return;
  if (!acquire()) return;
  setError(""); setMessage("");
  try {
   const result = await apiFetch<{ message: string }>(`/v1/admin/coaching/payments/${p.id}/refund`, { method: "POST", token, body: JSON.stringify({ source: p.source, reason, reason_category: category }) });
   setMessage(result.message); await load();
  } catch (err) { setError(err instanceof ApiRequestError ? err.message : "返金を受け付けられませんでした"); }
  finally { release(); }
 }
 return <div className="mx-auto max-w-3xl space-y-5">
  <h1 className="text-2xl font-bold">スタンダード・追加質問の返金管理</h1>
  <Link href="/admin" className="text-sm text-blue-300 underline">運営画面に戻る</Link>
  <p className="text-sm">確定済みのカード支払いを全額返金します（一部返金済みの支払いは残額を返金します）。返金の理由区分を選んでください。「コーチ起因または未提供」ではコーチ報酬を差し引き（送金済みは今後の報酬と相殺）、「それ以外」では提供済み分の報酬を差し引きません。コーチ・発生元返金で絞り込み、古い記録までページを送って確認できます。</p>
  {error ? <p role="alert" className="text-red-400">{error}</p> : null}
  {message ? <p role="status">{message}</p> : null}
  <Button disabled={pending} onClick={() => void load().catch(() => setError("読み込めませんでした"))}>再読み込み</Button>
  <form onSubmitCapture={validateLength} className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm" onSubmit={e => { e.preventDefault(); setPage(1); setFilters({ ...draft, coach: draft.coach.trim(), refund: draft.refund.trim() }); }}>
   <label className="block">コーチID<Input className="mt-1" value={draft.coach} onChange={e => setDraft(d => ({ ...d, coach: e.target.value }))} /></label>
   <label className="block">発生元の返金ID<Input className="mt-1" value={draft.refund} onChange={e => setDraft(d => ({ ...d, refund: e.target.value }))} /></label>
   <label className="block"><input type="checkbox" checked={draft.unapplied} onChange={e => setDraft(d => ({ ...d, unapplied: e.target.checked }))} /> 未適用の相殺だけを表示</label>
   <Button type="submit" disabled={pending}>絞り込む</Button>
   <Button type="button" disabled={pending} onClick={() => { const f = { coach: "", refund: "", unapplied: false }; setDraft(f); setFilters(f); setPage(1); }}>条件を解除</Button>
  </form>
  <GuardianLookup token={token} />
  {data ? <>
   {data.minor_refunds ? <section className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm" aria-label="未成年の購入の返金">
    <h2 className="font-bold">未成年の購入の返金</h2>
    <p>{minorRefundLine("今月", data.minor_refunds.month)}</p>
    <p>{minorRefundLine("累計", data.minor_refunds.total)}</p>
    <p className="text-xs text-slate-300">18歳未満の本人が自分で払ったスタンダード・追加質問のうち、返金が済んだもの。期限切れなどの自動の返金も含みます。</p>
   </section> : null}
   <h2 className="font-bold">支払い</h2>
   <ul className="space-y-3">{data.payments.map(p => { const key = `${p.source}:${p.id}`; return <li key={key} className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
    <p>{p.source === "review" ? "スタンダード" : "追加質問"} · {formatYen(p.amount_yen)} · <span className="inline-flex rounded-full border border-white/25 bg-white/10 px-2.5 py-0.5 text-xs font-semibold text-slate-100">{statusLabels[p.status] ?? p.status}</span>{(p.refunded_yen ?? 0) > 0 ? ` · 返金済み ${formatYen(p.refunded_yen ?? 0)}` : ""}{p.minor ? " · 未成年の購入" : ""}</p>
    <p className="break-all text-xs">{p.id} · {formatDateTime(p.created_at)}</p>
    {p.status === "captured" || p.status === "paid" || p.status === "partially_refunded" || p.status === "refund_pending" ? <>
     <fieldset className="space-y-1"><legend>返金の理由区分（必須）</legend>
      {Object.entries(categoryLabels).map(([value, label]) => <label key={value} className="block"><input type="radio" name={`category-${key}`} value={value} checked={categories[key] === value} onChange={() => setCategories(old => ({ ...old, [key]: value }))} /> {label}</label>)}
     </fieldset>
     <label className="block">返金理由<Input className="mt-1 block" charLimit={1000} value={reasons[key] ?? ""} onChange={e => setReasons(old => ({ ...old, [key]: e.target.value }))} /></label>
     <Button disabled={pending || !(reasons[key] ?? "").trim() || !categoryLabels[categories[key] ?? ""]} onClickCapture={validateLength} onClick={() => void refund(p)}>{p.status === "refund_pending" ? "返金状況を照合" : p.status === "partially_refunded" ? "残額を返金する" : "全額返金する"}</Button>
    </> : null}
   </li>; })}</ul>
   <AdminChargebackDeterminations token={token} />
   <h2 className="font-bold">コーチ報酬の相殺台帳</h2>
   {data.adjustments.length === 0 ? <p className="text-sm">相殺の記録はありません</p> : null}
   <ul className="space-y-2">{data.adjustments.map(a => <li key={a.id} className="rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
    <p className="break-all">コーチ：{a.coach_id ?? "退会済み"}</p>
    <p>相殺額 {formatYen(a.amount_yen)} · 適用済み {formatYen(a.applied_yen)} · 取消 {formatYen(a.canceled_yen ?? 0)} · 未適用 {formatYen(a.remaining_yen)}</p>
    {a.compensation ? <p>支払う補償額 {formatYen(a.compensation.amount_yen)} · {a.compensation.payout_id ? "送金に組込み済み" : "月次送金待ち"}</p> : null}
    {a.refund_id ? <>
     <p className="break-all text-xs">発生元の返金：{a.refund_id}</p>
     <Button type="button" disabled={pending} onClick={() => { const f = { ...filters, refund: a.refund_id ?? "", unapplied: false }; setDraft(f); setFilters(f); setPage(1); }}>発生元の返金・監査を確認</Button>
    </> : a.dispute_id ? <p className="break-all text-xs">発生元のチャージバック：{a.dispute_id}</p> : null}
   </li>)}</ul>
   <h2 className="font-bold">返金の監査記録</h2>
   <ul className="space-y-2">{data.refunds.map(f => <li key={f.id} className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
    <p>{formatYen(f.amount_yen)} · <span className="inline-flex rounded-full border border-white/25 bg-white/10 px-2.5 py-0.5 text-xs font-semibold text-slate-100">{statusLabels[f.status] ?? f.status}</span> · {formatDateTime(f.created_at)}</p>
    <p className="break-all">返金：{f.id} · 支払い：{f.payment_id}</p>
    <p>理由区分：{f.reason_category ? categoryLabels[f.reason_category] ?? f.reason_category : "区分なし（従来扱い・報酬を差し引く）"}</p>
    <p>理由：{f.reason}</p><p className="break-all">実行者：{f.origin === "stripe" ? "Stripe ダッシュボード" : f.admin_id ?? "退会済み管理者"}</p>
    {f.stripe_refund_id ? <p className="break-all">Stripe返金：{f.stripe_refund_id}</p> : null}
    {f.failure ? <p role="alert">{f.failure}</p> : null}
   </li>)}</ul>
   <nav aria-label="返金一覧のページ" className="flex items-center gap-3">
    <Button type="button" disabled={pending || page === 1} onClick={() => setPage(p => p - 1)}>前のページ</Button>
    <span>{data.page ?? page}ページ</span>
    <Button type="button" disabled={pending || !data.has_more} onClick={() => setPage(p => p + 1)}>次のページ</Button>
   </nav>
  </> : <PageLoading label="読み込み中..." />}
 </div>;
}
export default function Page() { return <CoachingGate><PaymentAdmin /></CoachingGate>; }

function GuardianLookup({ token }: { token: string | null }) {
 const [id, setId] = useState("");
 const [contact, setContact] = useState<{ email: string; payment_id: string; request_id: string; sent: boolean } | null>(null);
 const [error, setError] = useState("");
 const { pending, acquire, release } = useActionLock();
 async function lookup(retry = false) {
  if (!acquire()) return;
  setError("");
  try {
   const key = retry && contact ? contact.payment_id : id.trim();
   setContact(await apiFetch<NonNullable<typeof contact>>(`/v1/admin/coaching/payments/${encodeURIComponent(key)}/guardian`, { token, method: retry ? "POST" : "GET" }));
  } catch {
   setContact(null);
   setError(retry ? "再送できませんでした。再度照会してください。" : "保護者連絡先が見つからないか、照会できませんでした。");
  } finally { release(); }
 }
 return <details className="space-y-2 rounded-xl border border-white/20 p-3 text-sm" onToggle={e => { if (!e.currentTarget.open) setContact(null); }}>
  <summary>未成年の購入・保護者連絡先</summary>
  <form onSubmitCapture={validateLength} onSubmit={e => { e.preventDefault(); void lookup(); }}>
   <label>依頼ID または 支払いID<Input required value={id} disabled={pending} onChange={e => { setId(e.target.value); setContact(null); }} /></label>
   <Button type="submit" disabled={pending}>照会する</Button>
  </form>
  {error ? <p role="alert">{error}</p> : null}
  {contact ? <div className="break-all">
   <p>依頼ID {contact.request_id}</p><p>保護者 {contact.email}</p>
   {contact.sent ? <p>購入通知送信済み</p> : <Button disabled={pending} onClick={() => void lookup(true)}>未送信の購入通知を再送する</Button>}
  </div> : null}
 </details>;
}
