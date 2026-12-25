"use client";
import { validateLength } from "@/lib/validate-length";
import { formatBasePrice } from "@/lib/base-price";
import { L } from "@/lib/i18n";

import { AdminCoachOffers } from "@/components/admin-coach-offers";
import { useAuth } from "@/components/auth-provider";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { apiErrorText, apiFetch } from "@/lib/api";
import { coachPricePlanLabels, type AdminCoachPriceApplication } from "@/lib/coach-price";
import { formatDateTime, formatYen } from "@/lib/format";
import Link from "next/link";
import { useCallback, useEffect, useState } from "react";

// コーチの価格申請の一覧と承認・却下（本体 #1052・#1551）。承認待ちの申請を承認または却下する
// （運営者決定 2026-12-10 で却下できるようにした。却下はコーチに通知され、コーチはすぐに申請し直せる）。
// 承認しても即時には切り替わらず、承認の時点でそのコーチが対応中だった依頼がすべて終わってから有効になる。
const statusLabels: Record<AdminCoachPriceApplication["status"], string> = {
  get pending() { return L("承認待ち"); },
  get approved() { return L("承認済み・切り替え待ち"); },
  get applied() { return L("有効"); },
  get rejected() { return L("却下"); },
};

const rejectionReasonMax = 500;

const sourceLabels: Record<AdminCoachPriceApplication["source"], string> = {
  get price() { return L("コーチ画面から"); },
  get coach_apply() { return L("招待時の希望価格"); },
};

export default function CoachPricesAdmin() {
  const { session, token } = useAuth();
  // 本体 #1108：一覧は「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ出す（#1011 の方式に揃える）。
  const userKey = token ? session?.user?.id ?? token : null;
  const [rowsLoaded, setRowsLoaded] = useState<{ key: string | null; rows: AdminCoachPriceApplication[] | null }>({ key: null, rows: null });
  const [errorLoaded, setErrorLoaded] = useState<{ key: string | null; message: string }>({ key: null, message: "" });
  const rows = userKey && rowsLoaded.key === userKey ? rowsLoaded.rows : null;
  const error = userKey && errorLoaded.key === userKey ? errorLoaded.message : "";
  const [pending, setPending] = useState(false);
  const confirmAction = useConfirm();
  // 却下の確認を開いている申請（誤操作防止の2段階目）と、その理由の入力。
  const [rejecting, setRejecting] = useState<{ id: string; reason: string } | null>(null);

  const fetchRows = useCallback(
    () => apiFetch<{ applications: AdminCoachPriceApplication[] }>("/v1/admin/coaching/coach-prices", { token }).then((d) => d.applications),
    [token],
  );

  useEffect(() => {
    if (!token || !userKey) return;
    let live = true;
    const load = () => {
      fetchRows()
        .then((list) => { if (live) { setRowsLoaded({ key: userKey, rows: list }); setErrorLoaded({ key: userKey, message: "" }); } })
        .catch((e) => { if (live) setErrorLoaded({ key: userKey, message: apiErrorText(e, L("読み込めませんでした")) }); });
    };
    const refresh = () => { if (document.visibilityState === "visible") load(); };
    // 履歴キャッシュ（bfcache）から戻ったときも取り直す（本体 #1011 と同じ契機）。
    const restored = (event: PageTransitionEvent) => { if (event.persisted) load(); };
    load();
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    window.addEventListener("pageshow", restored);
    return () => {
      live = false;
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
      window.removeEventListener("pageshow", restored);
    };
  }, [token, userKey, fetchRows]);

  async function approve(r: AdminCoachPriceApplication) {
    if (pending) return;
    // 承認は取り消せないので、コーチ名・プラン・新旧の価格を出して確かめる（穴調査 8-5）。
    const confirmed = await confirmAction({
      title: L("{name} の価格申請を承認しますか？", { name: r.coach_name || L("名前なし") }),
      body: L("{plan}：{from} → {to}。承認の時点で対応中の依頼がすべて終わると切り替わります。承認は取り消せません。", {
        plan: coachPricePlanLabels[r.plan],
        from: r.current_price_yen != null ? formatYen(r.current_price_yen) : L("未設定"),
        to: r.base_price ? formatBasePrice(r.base_price) : formatYen(r.price_yen),
      }),
      confirmLabel: L("承認する"),
    });
    if (!confirmed) return;
    const id = r.id;
    setPending(true);
    setErrorLoaded({ key: userKey, message: "" });
    try {
      await apiFetch(`/v1/admin/coaching/coach-prices/${id}/approve`, { method: "POST", token });
      setRowsLoaded({ key: userKey, rows: await fetchRows() });
    } catch (e) {
      setErrorLoaded({ key: userKey, message: apiErrorText(e, L("承認できませんでした")) });
    } finally {
      setPending(false);
    }
  }

  async function reject(id: string, reason: string) {
    if (pending || reason.trim() === "") return;
    setPending(true);
    setErrorLoaded({ key: userKey, message: "" });
    try {
      await apiFetch(`/v1/admin/coaching/coach-prices/${id}/reject`, { method: "POST", token, body: JSON.stringify({ reason }) });
      setRejecting(null);
      setRowsLoaded({ key: userKey, rows: await fetchRows() });
    } catch (e) {
      setErrorLoaded({ key: userKey, message: apiErrorText(e, L("却下できませんでした")) });
    } finally {
      setPending(false);
    }
  }

  return (
    <div className="mx-auto max-w-lg space-y-4">
      <h1 className="text-2xl font-bold">{L("コーチの価格申請")}</h1>
      <p className="text-sm">{L("申請を承認または却下します。承認しても、承認の時点でそのコーチが対応中だった依頼がすべて終わるまでは、いまの価格のままです。却下した申請はコーチに通知され、申請し直すことができます。")}</p>
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      {rows?.length === 0 ? <p className="text-sm text-slate-200">{L("申請はありません")}</p> : null}
      <ul className="space-y-3">
        {rows?.map((r) => (
          <li key={r.id} className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
            <p className="font-semibold">
              {r.coach_name || L("名前なし")} · {coachPricePlanLabels[r.plan]} · {r.base_price ? formatBasePrice(r.base_price) : formatYen(r.price_yen)}
            </p>
            <p>
              {statusLabels[r.status]} · {sourceLabels[r.source]} · {L("申請 {v0}", { v0: formatDateTime(r.updated_at) })}
            </p>
            <p className="text-xs text-slate-300">
              {L("いまの価格: {v0}", { v0: r.current_price_yen != null ? formatYen(r.current_price_yen) : L("未設定") })}
            </p>
            {r.approved_at ? (
              <p className="text-xs text-slate-300">
                {L("承認 {v0}（{v1}）", { v0: formatDateTime(r.approved_at), v1: r.approved_by_id ?? L("不明") })}
                {r.applied_at ? ` · ${L("切り替え {v0}", { v0: formatDateTime(r.applied_at) })}` : ""}
              </p>
            ) : null}
            {r.status === "rejected" ? (
              <>
                <p className="text-xs text-slate-300">
                  {L("却下 {v0}（{v1}）", { v0: r.rejected_at ? formatDateTime(r.rejected_at) : L("不明"), v1: r.rejected_by_id ?? L("不明") })}
                </p>
                {r.rejection_reason ? (
                  <p className="whitespace-pre-wrap break-words text-xs text-slate-300">{L("理由：{v0}", { v0: r.rejection_reason })}</p>
                ) : null}
              </>
            ) : null}
            {r.status === "pending" && rejecting?.id !== r.id ? (
              <div className="flex flex-wrap gap-2">
                <Button type="button" disabled={pending} onClick={() => void approve(r)}>{L("承認する")}</Button>
                <Button type="button" variant="secondary" disabled={pending} onClick={() => setRejecting({ id: r.id, reason: "" })}>{L("却下する")}</Button>
              </div>
            ) : null}
            {r.status === "pending" && rejecting?.id === r.id ? (
              <div className="space-y-2">
                <Textarea
                  aria-label={L("却下理由")}
                  rows={3}
                  charLimit={rejectionReasonMax}
                  placeholder={L("却下理由（必須・コーチに表示されます）")}
                  value={rejecting.reason}
                  onChange={(e) => setRejecting({ id: r.id, reason: e.target.value })}
                />
                <div className="flex flex-wrap gap-2">
                  <Button type="button" variant="danger" disabled={pending || rejecting.reason.trim() === ""} onClickCapture={validateLength} onClick={() => void reject(r.id, rejecting.reason)}>{L("却下を確定する")}</Button>
                  <Button type="button" variant="secondary" disabled={pending} onClick={() => setRejecting(null)}>{L("やめる")}</Button>
                </div>
              </div>
            ) : null}
          </li>
        ))}
      </ul>
      {/* 添削項目・見本動画の申請（本体 #1086）。価格とは別のレコードで、同じ流儀で承認する。 */}
      <AdminCoachOffers token={token} />
      <Link href="/admin" className="text-blue-300 underline">{L("管理画面へ")}</Link>
    </div>
  );
}
