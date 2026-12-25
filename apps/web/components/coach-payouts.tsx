"use client";
import { validateLength } from "@/lib/validate-length";
import { Input } from "@/components/ui/input";
import { WiseRewardsAdmin } from "./wise-rewards-admin";
import { reasonLabel } from "@/app/admin/coaching/coach-matrix/reasons";
import { L } from "@/lib/i18n";

import Link from "next/link";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachStatusLabels } from "@/lib/coach-recruit";
import { formatEarningsYen, formatYen } from "@/lib/format";
import { payoutAccountStatus, payoutAccountStatusLabels } from "@/lib/payout-account-status";
import type { AdminCoachPayout, AdminPayoutCoach, AdminWithdrawnUnpaidCoach, CoachEarnings, CoachPayoutStatus } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useCallback, useEffect, useState } from "react";

// コーチへの報酬。コーチの画面の「報酬」と、運営の「送金」。
// 支払いは TrackTalk が受け取り、月に1回、前の月までの報酬をまとめて Stripe でコーチのアカウントへ送金する。
// 合計が最低送金額に届かない分は1回だけ翌月に繰り越す。

const payoutStatusLabels: Record<CoachPayoutStatus, string> = {
  get pending() { return L("送金待ち"); },
  get paid() { return L("送金済み"); },
  get failed() { return L("送金できませんでした"); },
};

function monthLabel(month: string): string {
  const [y, m] = month.split("-");
  return L("{y}年{v1}月分", { y, v1: Number(m) });
}

// CoachEarningsSection は、コーチの画面の「報酬」。口座の登録と、報酬・送金の記録。
export function CoachEarningsSection({ token, onReady }: { token: string | null; onReady: () => void }) {
  const [data, setData] = useState<CoachEarnings | null>(null);
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<CoachEarnings>("/v1/coach/me/earnings", { token })
      .then((d) => {
        if (cancelled) return;
        setData(d);
        if (d.payouts_enabled) onReady();
      })
      .catch(() => {
        if (!cancelled) setError(L("報酬を読み込めませんでした"));
      });
    return () => {
      cancelled = true;
    };
  }, [token, onReady]);

  async function onboard() {
    if (!acquire()) return;
    setError("");
    try {
      const d = await apiFetch<{ url: string }>("/v1/coach/stripe/onboarding", { method: "POST", token });
      window.location.assign(d.url);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("登録の画面を開けませんでした"));
      release();
    }
  }

  if (!data) return error ? <p className="text-sm text-red-400">{error}</p> : null;
  if (!data.payments) return null;

  const usesWise = (data.country_code ?? "JP") !== "JP";
  const accountStatus = payoutAccountStatus(data);
  const [year, month, day] = data.next_payout_date?.split("-") ?? [];

  return (
    <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
      <h2 className="font-bold">{L("報酬")}</h2>
      {usesWise || accountStatus === "registered" ? (
        <div className="space-y-2 rounded-xl border border-emerald-400/40 bg-emerald-500/15 p-3">
          <p>
            <span className="inline-block rounded-full border border-emerald-300/50 bg-emerald-500/25 px-3 py-1 text-sm font-bold text-white">
              {usesWise ? L("● 受け取り方法: Wise（運営から送金）") : L("● 受け取り口座: {registered}", { registered: payoutAccountStatusLabels.registered })}
            </span>
          </p>
          <p className="text-sm text-white">
            {usesWise
              ? L("報酬は TrackTalk の運営が Wise で送金します。Stripe の口座登録は不要です。送金先の情報は運営から別途ご案内します。")
              : L("報酬は登録済みの口座に振り込まれます。")}
          </p>
        </div>
      ) : (
        <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/15 p-3">
          <p>
            <span className="inline-block rounded-full border border-amber-300/50 bg-amber-500/25 px-3 py-1 text-sm font-bold text-white">{L("● 受け取り口座: {v0}", { v0: payoutAccountStatusLabels[accountStatus] })}</span>
          </p>
          {data.onboarding_allowed && !usesWise ? (
            <p className="text-sm text-white">{data.status === "approved"
              ? L("報酬は Stripe を通して銀行口座に振り込みます。受付を始めたり、パーソナル指導の申し込みを承諾したりする前に、本人確認と口座を登録してください。")
              : L("残りの報酬を受け取るには、Stripe で本人確認と受け取り口座の登録を済ませてください。")}</p>
          ) : null}
          {data.onboarding_allowed && !usesWise && data.stripe_linked ? (
            <p className="text-xs text-slate-200">{L("登録の途中か、Stripe で確認中です。済んでいなければ続きから登録できます。")}</p>
          ) : null}
        </div>
      )}
      {data.onboarding_allowed && !usesWise ? (
        <div className="space-y-2">
          <button
            type="button"
            disabled={pending}
            onClick={() => void onboard()}
            className="min-h-11 w-full rounded-md bg-blue-600 px-4 text-sm font-semibold text-pure-white transition active:scale-[0.98] disabled:opacity-50"
          >
            {usesWise || accountStatus === "registered"
              ? L("Stripe の口座登録を開く")
              : data.stripe_linked ? L("登録を続ける") : L("受け取り口座を登録する")}
          </button>
          {!usesWise && accountStatus !== "registered" ? (
            <Link href="/coach/payout-guide" className="block text-center text-sm text-blue-300 underline">{L("登録の手順を見る（模式図付き・10分ほど）")}</Link>
          ) : null}
        </div>
      ) : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      <div className="grid grid-cols-2 gap-2 text-center">
        <div className="rounded-xl border border-white/15 bg-white/5 p-2">
          <p className="text-xs text-slate-300">{L("今月の報酬")}</p>
          <p className="text-lg font-bold">{formatEarningsYen(data.this_month_yen, usesWise, data.country_code)}</p>
        </div>
        <div className="rounded-xl border border-white/15 bg-white/5 p-2">
          <p className="text-xs text-slate-300">{L("まだ送金していない分")}</p>
          <p className="text-lg font-bold">{formatEarningsYen(data.unpaid_yen, usesWise, data.country_code)}</p>
        </div>
      </div>
      {data.next_payout_date && data.next_payout_yen != null ? (
        <div className="space-y-1 rounded-xl border border-white/15 bg-white/5 p-3 text-sm">
          <p>{L("次回のお支払い予定日：{year}年{v1}月{v2}日", { year, v1: Number(month), v2: Number(day) })}</p>
          <p>{L("お支払い予定額：{v0}", { v0: formatEarningsYen(data.next_payout_yen, usesWise, data.country_code) })}</p>
          <p className="text-xs text-slate-300">{L("金額と日付は予定です。返金の精算や口座の状態によって変わることがあります。")}</p>
        </div>
      ) : null}
      <div className="space-y-2 text-xs text-slate-300">
        <p>{L("スタンダードの報酬は、その依頼の料金（割引前）の70%（税込）です。クーポンが使われた場合も、割引前の料金をもとに計算します。返却した時に報酬が確定します。")}</p>
        <p>{L("プレミアムの報酬も、その依頼の料金（割引前）の70%（税込）です。クーポンが使われた場合も、割引前の料金をもとに計算します。動画ごとの回答を返却した時に報酬が確定します。")}</p>
        {usesWise ? (
          <>
            <p>{L("確定した報酬は、返却した月の翌月15日と返却から30日目の早い方までに、運営が Wise で送金します。最低額や繰り越しはありません。")}</p>
            {data.country_code === "GB" ? (
              <p>{L("報酬の英ポンド換算は表示のみです（1英ポンド=210円で換算）。実際の送金額は円建ての金額をもとに Wise の換算で決まります。")}</p>
            ) : (
              <p>{L("報酬の米ドル換算は表示のみです（1米ドル=160円で換算）。実際の送金額は円建ての金額をもとに Wise の換算で決まります。")}</p>
            )}
          </>
        ) : (
          <p>{L("確定した報酬は月末で締め、翌月15日にStripeを通じて登録済みの銀行口座へ振り込みます。繰り越し分を含む支払対象額が{v0}未満の場合は1回だけ繰り越し、翌々月15日に金額にかかわらず支払います。", { v0: formatYen(data.min_payout_yen) })}</p>
        )}
      </div>
      {data.payouts.length > 0 ? (
        <ul className="space-y-1 text-sm">
          {data.payouts.map((p) => (
            <li key={p.id} className="flex justify-between gap-2 border-t border-white/10 pt-1">
              <span>{L("{v0}まで", { v0: monthLabel(p.month) })}</span>
              <span>
                {formatEarningsYen(p.amount_yen, usesWise, data.country_code)} · {payoutStatusLabels[p.status]}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
    </section>
  );
}

// PayoutsAdmin は、運営の「送金」。月に1回押して前の月までの報酬を送る。
export function PayoutsAdmin({ token }: { token: string | null }) {
  const confirmAction = useConfirm();
  const [payments, setPayments] = useState(true);
  const [coaches, setCoaches] = useState<AdminPayoutCoach[]>([]);
  const [payouts, setPayouts] = useState<AdminCoachPayout[]>([]);
  // 退会済み未送金は人別に精算する（本体 #2406）。参照番号は人ごとに入力する。
  const [withdrawn, setWithdrawn] = useState<AdminWithdrawnUnpaidCoach[]>([]);
  const [withdrawnRefs, setWithdrawnRefs] = useState<Record<string, string>>({});
  const [message, setMessage] = useState("");
  // Wise の送金番号（コーチごと、必須。穴調査 4-7）。
  const [wiseRefs, setWiseRefs] = useState<Record<string, string>>({});
  const { pending, acquire, release } = useActionLock();

  const load = useCallback(async () => {
    try {
      const d = await apiFetch<{ payments: boolean; coaches: AdminPayoutCoach[]; payouts: AdminCoachPayout[]; withdrawn_unpaid_by_coach?: AdminWithdrawnUnpaidCoach[] }>(
        "/v1/admin/coaching/payouts",
        { token },
      );
      setPayments(d.payments);
      setCoaches(d.coaches);
      setPayouts(d.payouts);
      setWithdrawn(d.withdrawn_unpaid_by_coach ?? []);
    } catch {
      setMessage(L("取得に失敗しました"));
    }
  }, [token]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  async function run() {
    // 対象の人数と合計（目安）を確認画面に出す（穴調査 8-5）。実際の送金額はサーバーが前の月までの分で決める。
    const targets = coaches.filter((c) => c.country_code === "JP" && !c.is_test && c.status !== "suspended" && c.unpaid_yen > 0 && c.payouts_enabled);
    const total = targets.reduce((sum, c) => sum + c.unpaid_yen, 0);
    const confirmed = await confirmAction({
      title: L("国内コーチ {count}人に送金しますか？", { count: targets.length }),
      body: L("口座を登録したコーチへ、前の月までの報酬を送金します。未送金の合計は目安で {amount} です（今月分と、最低額に届かず繰り越す分は送られません）。前に失敗した送金もやり直します。", { amount: formatYen(total) }),
      confirmLabel: L("送金する"),
    });
    if (!confirmed || !acquire()) return;
    setMessage("");
    try {
      const d = await apiFetch<{ created: number; paid: number; failed: number }>("/v1/admin/coaching/payouts/run", {
        method: "POST",
        token,
      });
      setMessage(L("送金しました: {paid}件{v1}", { paid: d.paid, v1: d.failed > 0 ? L("、できなかったもの {failed}件（Stripe の残高を確かめて、もう一度押してください）", { failed: d.failed }) : "" }));
      await load();
    } catch (err) {
      setMessage(err instanceof ApiRequestError ? err.message : L("送金できませんでした"));
    } finally {
      release();
    }
  }

  async function recordWisePayout(coach: AdminPayoutCoach) {
    const reference = (wiseRefs[coach.profile_id] ?? "").trim();
    if (!reference) {
      setMessage(L("Wise の送金番号（参照番号）を入力してください"));
      return;
    }
    const amount = formatYen(coach.settleable_yen);
    const body = coach.settleable_yen === coach.unpaid_yen
      ? L("Wise で送金済みの {amount} を記録します。", { amount })
      : L("Wise で送金済みの {amount} を記録します。返金保留中の報酬は精算対象外です。一覧の未払い額は {unpaid} です。", { amount, unpaid: formatYen(coach.unpaid_yen) });
    const confirmed = await confirmAction({
      title: L("{name} の Wise 送金を記録しますか？", { name: coach.name || L("名前なし") }),
      body: `${body} ${L("送金番号：{ref}", { ref: reference })}`,
      confirmLabel: L("Wiseで送金済みにする"),
    });
    if (!confirmed || !acquire()) return;
    setMessage("");
    try {
      await apiFetch("/v1/admin/coaching/payouts/manual", {
        method: "POST",
        token,
        body: JSON.stringify({ coach_id: coach.profile_id, expected_unpaid_yen: coach.settleable_yen, external_reference: reference }),
      });
      setMessage(L("Wise の送金を記録しました"));
      await load();
    } catch (err) {
      if (err instanceof ApiRequestError && err.status === 409) await load();
      if (err instanceof ApiRequestError && err.code === "payout_confirmation_required") {
        setMessage([err.message, err.reasons?.map(reasonLabel).join("、")].filter(Boolean).join(" "));
      } else {
        setMessage(err instanceof ApiRequestError ? err.message : L("Wise の送金を記録できませんでした"));
      }
    } finally {
      release();
    }
  }

  async function recordWithdrawnPayout(coach: AdminWithdrawnUnpaidCoach) {
    // 帰属未特定（元のコーチが分からない分）は、明示した unattributed でまとめてだけ精算する。
    const id = coach.former_coach_id;
    const key = id ?? "unattributed";
    const reference = (withdrawnRefs[key] ?? "").trim();
    if (!reference) {
      setMessage(L("送金の参照番号を入力してください"));
      return;
    }
    const amountYen = coach.settleable_yen + coach.open_payout_yen;
    const confirmed = await confirmAction({
      title: L("退会済みコーチへの送金を記録しますか？"),
      body: id
        ? L("{name} さんに外部で送金済みの {amount}（精算できる報酬 {settleable}・送金待ち／失敗の送金 {open}）を精算済みにします。送金番号：{ref}", {
            name: coach.name || L("名前なし"),
            amount: formatYen(amountYen),
            settleable: formatYen(coach.settleable_yen),
            open: formatYen(coach.open_payout_yen),
            ref: reference,
          })
        : L("元のコーチが分からない分の {amount}（精算できる報酬 {settleable}・送金待ち／失敗の送金 {open}）を、まとめて精算済みにします。誰に送ったかは別に記録を残してください。送金番号：{ref}", {
            amount: formatYen(amountYen),
            settleable: formatYen(coach.settleable_yen),
            open: formatYen(coach.open_payout_yen),
            ref: reference,
          }),
      confirmLabel: L("送金済みにする"),
    });
    if (!confirmed || !acquire()) return;
    setMessage("");
    try {
      await apiFetch("/v1/admin/coaching/payouts/withdrawn-manual", {
        method: "POST",
        token,
        body: JSON.stringify({
          ...(id ? { former_coach_id: id } : { unattributed: true }),
          expected_unpaid_yen: amountYen,
          external_reference: reference,
        }),
      });
      setMessage(L("退会済みコーチへの送金を記録しました"));
      setWithdrawnRefs((refs) => ({ ...refs, [key]: "" }));
      await load();
    } catch (err) {
      if (err instanceof ApiRequestError && err.status === 409) await load();
      setMessage(err instanceof ApiRequestError ? err.message : L("送金を記録できませんでした"));
    } finally {
      release();
    }
  }

  async function toggleTestFlag(coach: AdminPayoutCoach) {
    // テスト用にすると実送金から外れるので、名前と未送金額を出して確かめる（穴調査 8-5）。外すときは確認しない。
    if (!coach.is_test) {
      const confirmed = await confirmAction({
        title: L("{name} をテスト用にしますか？", { name: coach.name || L("名前なし") }),
        body: L("テスト用のコーチは実送金の対象から外れます（未送金 {amount}）。", { amount: formatYen(coach.unpaid_yen) }),
        confirmLabel: L("テスト用にする"),
      });
      if (!confirmed) return;
    }
    if (!acquire()) return;
    setMessage("");
    try {
      await apiFetch(`/v1/admin/coaching/coaches/${coach.profile_id}/test-flag`, {
        method: "POST",
        token,
        body: JSON.stringify({ is_test: !coach.is_test }),
      });
      setMessage(coach.is_test ? L("テスト用を外しました") : L("テスト用にしました。実送金対象から外れます"));
      await load();
    } catch (err) {
      setMessage(err instanceof ApiRequestError ? err.message : L("テスト用の設定を変更できませんでした"));
    } finally {
      release();
    }
  }

  return (
    <div className="space-y-4">
      {payments && token && <WiseRewardsAdmin key={token} token={token} />}
      {!payments ? <p className="text-sm text-slate-200">{L("いまは支払いのないデモ版なので、送金はありません。")}</p> : null}
      <Button
        type="button"
        disabled={pending || !payments}
        onClick={() => void run()}
        className="min-h-11 w-full"
      >{L("前の月までの報酬を送金する")}</Button>
      <p className="text-xs text-slate-300">{L("毎月1日から14日のあいだに押してください。コーチの銀行口座への入金は毎月15日です。前の月までの分が3,000円に届かないコーチは翌月に1回だけ繰り越します（繰り越した翌月と、承認済みでなくなったコーチには、届かなくても送ります）。")}</p>
      {message ? <p role="status" className="text-sm text-slate-100">{message}</p> : null}

      {withdrawn.some((c) => c.unpaid_yen + c.open_payout_yen > 0) ? (
        <section className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/15 p-3">
          <h2 className="text-sm font-semibold">{L("退会済みコーチの未送金（要対応）")}</h2>
          <p className="text-xs text-slate-200">{L("送金先情報が消えているため、通常の送金では払えません。外部で送金したら、人ごとに参照番号を付けて記録してください。")}</p>
          <ul className="space-y-2">
            {withdrawn.filter((c) => c.unpaid_yen + c.open_payout_yen > 0).map((c) => {
              const id = c.former_coach_id;
              const key = id ?? "unattributed";
              const settle = c.settleable_yen + c.open_payout_yen;
              return (
                <li key={key} data-testid="withdrawn-coach" className="space-y-1 rounded-lg border border-white/20 bg-white/10 p-3 text-sm">
                  <p className="font-semibold text-white">
                    {id ? (c.name || L("名前なし")) : L("帰属未特定（元のコーチが分からない分）")}
                    {id && c.country_code ? <span className="ml-2 text-xs text-slate-300">{c.country_code}</span> : null}
                  </p>
                  <p className="text-xs text-slate-200">
                    {L("未送金 {count}件・{amount}（精算できる {settleable}・送金待ち／失敗の送金 {open}）", {
                      count: c.earnings,
                      amount: formatYen(c.unpaid_yen + c.open_payout_yen),
                      settleable: formatYen(c.settleable_yen),
                      open: formatYen(c.open_payout_yen),
                    })}
                  </p>
                  {c.oldest ? <p className="text-xs text-slate-200">{L("最も古い確定: {date}", { date: c.oldest })}</p> : null}
                  {!id ? (
                    <p className="text-xs text-slate-200">{L("誰の分か分からないため、人ごとには分けられません。記録すると、この分をまとめて精算済みにします。")}</p>
                  ) : null}
                  {settle > 0 ? (
                    <div className="flex flex-wrap items-end gap-2">
                      <label className="block text-xs text-slate-200">
                        {L("送金の参照番号（必須）")}
                        <Input
                          data-testid="withdrawn-reference"
                          value={withdrawnRefs[key] ?? ""}
                          charLimit={200}
                          onChange={(e) => setWithdrawnRefs((refs) => ({ ...refs, [key]: e.target.value }))}
                          className="mt-1 block min-h-11 w-56 rounded-lg border border-white/20 bg-white/10 px-3 text-sm text-white"
                        />
                      </label>
                      <Button type="button" disabled={pending || !(withdrawnRefs[key] ?? "").trim()} onClickCapture={validateLength} onClick={() => void recordWithdrawnPayout(c)} className="min-h-11">
                        {L("外部送金を記録する")}
                      </Button>
                    </div>
                  ) : null}
                </li>
              );
            })}
          </ul>
        </section>
      ) : null}
      <section className="space-y-2">
        <h2 className="text-sm font-semibold">{L("コーチ")}</h2>
        <ul className="space-y-2">
          {coaches.map((c) => (
            <li key={c.profile_id} className="space-y-1 rounded-xl border border-white/20 bg-white/10 p-3 text-sm">
              <p className="font-semibold text-white">{c.name || L("名前なし")}{c.is_test ? <span className="ml-2 rounded bg-amber-500/30 px-1.5 py-0.5 text-xs">{L("テスト（送金対象外）")}</span> : null}</p>
              <p className="text-xs text-slate-300">{coachStatusLabels[c.status]}{c.country_code !== "JP" ? " · Wise" : ""}</p>
              <p className="text-xs text-slate-300">
                {c.country_code === "JP"
                  ? L("口座: {v0} · まだ送金していない分: {v1}", { v0: payoutAccountStatusLabels[payoutAccountStatus(c)], v1: formatYen(c.unpaid_yen) })
                  : L("まだ送金していない分: {amount}", { amount: formatYen(c.unpaid_yen) })}
              </p>
              {c.payout_blockers?.length ? <p className="text-sm">{c.payout_blockers.map(reasonLabel).join("、")}</p> : null}
              {c.country_code !== "JP" && !c.is_test && c.settleable_yen > 0 && !c.payout_blockers?.length ? (
                <div className="flex flex-wrap items-end gap-2">
                  <label className="block text-xs text-slate-200">
                    {L("Wise の送金番号（必須）")}
                    <Input
                      data-testid={`wise-reference-${c.profile_id}`}
                      value={wiseRefs[c.profile_id] ?? ""}
                      charLimit={200}
                      onChange={(e) => setWiseRefs((refs) => ({ ...refs, [c.profile_id]: e.target.value }))}
                      className="mt-1 block min-h-11 w-56 rounded-lg border border-white/20 bg-white/10 px-3 text-sm text-white"
                    />
                  </label>
                  <Button type="button" disabled={pending || !(wiseRefs[c.profile_id] ?? "").trim()} onClickCapture={validateLength} onClick={() => void recordWisePayout(c)} className="min-h-11">
                    {L("Wiseで送金済みにする")}
                  </Button>
                </div>
              ) : null}
              <Button type="button" disabled={pending} onClick={() => void toggleTestFlag(c)} className="min-h-11">
                {c.is_test ? L("テスト用を外す") : L("テスト用にする")}
              </Button>
            </li>
          ))}
        </ul>
      </section>
      <section className="space-y-2">
        <h2 className="text-sm font-semibold">{L("送金の記録")}</h2>
        {payouts.length === 0 ? <p className="text-sm text-slate-300">{L("まだありません")}</p> : null}
        <ul className="space-y-2 text-sm">
          {payouts.map((p) => (
            <li key={p.id} className="rounded-xl border border-white/20 glass bg-white/10 p-3">
              <p>{L("{v0} · {v1}まで · {v2} · {v3}", { v0: p.name ?? L("退会したコーチ"), v1: monthLabel(p.month), v2: formatYen(p.amount_yen), v3: payoutStatusLabels[p.status] })}{p.method === "wise" ? " · Wise" : p.method === "manual" ? L(" · 外部送金") : ""}</p>
              {p.failure ? <p className="text-xs text-red-300">{p.failure}</p> : null}
            </li>
          ))}
        </ul>
      </section>
    </div>
  );
}
