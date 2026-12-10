"use client";
import { L } from "@/lib/i18n";

import { useAuth } from "@/components/auth-provider";
import { CoachOfferSection } from "@/components/coach-offer-form";
import { CoachSubpageShell } from "@/components/coach-subpage";
import { PageLoading } from "@/components/page-loading";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import {
  coachPriceMinYen,
  coachPricePlanDescriptions,
  coachPricePlanLabels,
  convertPriceToYen,
  currencyForCountry,
  parsePriceInput,
  previewYen,
  priceCurrencies,
  priceCurrencyLabels,
  priceCurrencyUnits,
  priceRateNote,
  type CoachPricePlan,
  type CoachPricePlanState,
  type CoachPrices,
  type PriceCurrency,
} from "@/lib/coach-price";
import { coachOfferExtrasHidden } from "@/lib/coach-offer";
import { formatDateTime, formatYen } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";
import { useRouter } from "next/navigation";
import type { CoachApplication } from "@/lib/types";
import { useEffect, useState, type FormEvent } from "react";

// 価格の申請（本体 #1052）。プラン（スタンダード／プレミアム）ごとに、いまの価格と申請の状態を見て、価格を申請する。
// 承認待ちのあいだは金額の上書きと取り下げができる。承認後はコーチからは変えられず、
// 承認の時点で対応中だった依頼がすべて終わってから新しい価格に切り替わる。
// 運営が却下した申請（本体 #1551）は、承認待ちが無いあいだだけ「却下されました」と理由を出す。申請フォームはそのまま使える。
export default function CoachPricePage() {
  const { session, token, loading } = useAuth();
  const router = useRouter();
  // 本体 #1108：価格は「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ出す（#1011 の方式に揃える）。
  const userKey = token ? session?.user?.id ?? token : null;
  const [loaded, setLoaded] = useState<{ key: string | null; data: CoachPrices | null }>({ key: null, data: null });
  const [errorLoaded, setErrorLoaded] = useState<{ key: string | null; message: string }>({ key: null, message: "" });
  const data = userKey && loaded.key === userKey ? loaded.data : null;
  const error = userKey && errorLoaded.key === userKey ? errorLoaded.message : "";
  // 本体 #1251：通貨セレクタの初期値。コーチ本人の国コード（既存の GET /v1/coach/me）から決め、ページで1回だけ取る。
  // 取得失敗・application なし・対象外の国は JPY。決まるまでは読み込み中のまま（フォームの初期値を確定させるため）。
  const [currencyLoaded, setCurrencyLoaded] = useState<{ key: string | null; currency: PriceCurrency }>({ key: null, currency: "JPY" });
  const initialCurrency = userKey && currencyLoaded.key === userKey ? currencyLoaded.currency : null;

  useEffect(() => {
    if (!loading && !session) router.replace(`/login?next=${encodeURIComponent("/coach/price")}`);
  }, [loading, session, router]);

  useEffect(() => {
    if (!token || !userKey) return;
    let alive = true;
    const load = () => {
      apiFetch<CoachPrices>("/v1/coach/me/prices", { token })
        .then((d) => { if (alive) { setLoaded({ key: userKey, data: d }); setErrorLoaded({ key: userKey, message: "" }); } })
        .catch((err) => {
          if (alive) setErrorLoaded({ key: userKey, message: err instanceof ApiRequestError && err.status === 403 ? L("承認されたコーチだけが価格を申請できます") : L("価格を読み込めませんでした") });
        });
    };
    const refresh = () => { if (document.visibilityState === "visible") load(); };
    // 履歴キャッシュ（bfcache）から戻ったときも取り直す（本体 #1011 と同じ契機）。
    const restored = (event: PageTransitionEvent) => { if (event.persisted) load(); };
    load();
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    window.addEventListener("pageshow", restored);
    return () => {
      alive = false;
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
      window.removeEventListener("pageshow", restored);
    };
  }, [token, userKey]);

  useEffect(() => {
    if (!token || !userKey) return;
    let alive = true;
    // API の coachProfileJSON は country_code を返すが、Web の CoachApplication 型には無いので、ここで任意項目として足して読む。
    apiFetch<{ application: (CoachApplication & { country_code?: string }) | null }>("/v1/coach/me", { token })
      .then((d) => { if (alive) setCurrencyLoaded({ key: userKey, currency: currencyForCountry(d?.application?.country_code ?? "") }); })
      .catch(() => { if (alive) setCurrencyLoaded({ key: userKey, currency: "JPY" }); });
    return () => { alive = false; };
  }, [token, userKey]);

  if (loading || !session || ((data === null || initialCurrency === null) && !error)) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <CoachSubpageShell title={L("価格")}>
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      {data ? (
        <>
          <p className="text-sm leading-relaxed text-slate-200">
            {L("プランごとに価格を申請できます（{v0}以上）。運営が承認したあと、承認の時点で対応中だった依頼がすべて終わってから新しい価格に切り替わります。進行中の依頼は申し込まれたときの価格のままです。", { v0: formatYen(data.min_price_yen ?? coachPriceMinYen) })}
          </p>
          {data.plans.map((plan) => (
            <PlanPrice key={plan.plan} state={plan} token={token} initialCurrency={initialCurrency ?? "JPY"} onChange={(d) => setLoaded({ key: userKey, data: d })} />
          ))}
          {/* 添削項目・見本動画の申請（本体 #1086）。価格とは別に出せる。当面は非表示（本体 #1234）。 */}
          {coachOfferExtrasHidden ? null : <CoachOfferSection token={token} />}
        </>
      ) : null}
    </CoachSubpageShell>
  );
}

function PlanPrice({ state, token, initialCurrency, onChange }: { state: CoachPricePlanState; token: string | null | undefined; initialCurrency: PriceCurrency; onChange: (d: CoachPrices) => void }) {
  const [currency, setCurrency] = useState<PriceCurrency>(initialCurrency);
  // 承認待ちの円額を初期値に入れるのは初期通貨が JPY のときだけ（外貨のときに円額を外貨額と誤読させない、本体 #1251）。
  const [value, setValue] = useState(state.pending && initialCurrency === "JPY" ? String(state.pending.price_yen) : "");
  const [fieldError, setFieldError] = useState("");
  const [message, setMessage] = useState("");
  const { pending, acquire, release } = useActionLock();
  const label = coachPricePlanLabels[state.plan];
  const description = coachPricePlanDescriptions[state.plan];

  async function submit(event: FormEvent) {
    event.preventDefault();
    setFieldError("");
    setMessage("");
    const amount = parsePriceInput(value, currency);
    if (amount === null || Number.isNaN(amount)) { setFieldError(currency === "JPY" ? L("金額を整数で入力してください") : L("金額を正しく入力してください")); return; }
    // プレビューと同じ換算関数で円にする（JPY はそのまま）。
    const price = convertPriceToYen(amount, currency);
    if (price < coachPriceMinYen) { setFieldError(L("価格は500円以上で入力してください")); return; }
    if (!acquire()) return;
    try {
      const d = await apiFetch<CoachPrices>(`/v1/coach/me/prices/${state.plan}`, { method: "PUT", token, body: JSON.stringify({ price_yen: price }) });
      onChange(d);
      setMessage(state.pending ? L("申請の金額を変更しました") : L("価格を申請しました。運営の承認をお待ちください。"));
    } catch (err) {
      setFieldError(err instanceof ApiRequestError ? err.fields?.price_yen || err.message : L("申請できませんでした"));
    } finally {
      release();
    }
  }

  async function withdraw(plan: CoachPricePlan) {
    if (!acquire()) return;
    setFieldError("");
    setMessage("");
    try {
      const d = await apiFetch<CoachPrices>(`/v1/coach/me/prices/${plan}/withdraw`, { method: "POST", token });
      onChange(d);
      setValue("");
      setMessage(L("申請を取り下げました"));
    } catch (err) {
      setFieldError(err instanceof ApiRequestError ? err.message : L("取り下げられませんでした"));
    } finally {
      release();
    }
  }

  return (
    <section aria-label={label} className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-3">
      <h2 className="font-semibold text-white">{label}</h2>
      <p className="text-sm leading-relaxed text-slate-200">{description}</p>
      <dl className="space-y-1 text-sm">
        <div className="flex justify-between gap-3">
          <dt className="text-slate-300">{L("いまの価格")}</dt>
          <dd data-testid={`current-price-${state.plan}`}>
            {state.price_yen != null ? formatYen(state.price_yen) : L("未設定")}
            {state.is_default ? L("（共通の価格）") : null}
          </dd>
        </div>
        {state.approved ? (
          <div className="flex justify-between gap-3">
            <dt className="text-slate-300">{L("切り替え待ち")}</dt>
            <dd>{formatYen(state.approved.price_yen)}</dd>
          </div>
        ) : null}
        {state.pending ? (
          <div className="flex justify-between gap-3">
            <dt className="text-slate-300">{L("承認待ち")}</dt>
            <dd>{formatYen(state.pending.price_yen)}</dd>
          </div>
        ) : null}
      </dl>
      {state.rejected && !state.pending ? (
        <div data-testid={`rejected-price-${state.plan}`} className="space-y-1 rounded-lg border border-red-400/40 bg-red-500/10 p-2 text-sm">
          <p className="text-red-200">{L("前回の申請（{v0}）は却下されました", { v0: formatYen(state.rejected.price_yen) })}</p>
          {state.rejected.rejection_reason ? (
            <p className="whitespace-pre-wrap break-words text-xs text-slate-200">{L("理由：{v0}", { v0: state.rejected.rejection_reason })}</p>
          ) : null}
          <p className="text-xs text-slate-300">{L("新しい価格で申請し直すことができます")}</p>
        </div>
      ) : null}
      {state.approved?.approved_at ? (
        <p className="text-xs text-slate-300">
          {L("{v0}に承認されました。承認の時点で対応中だった依頼がすべて終わると切り替わります。", { v0: formatDateTime(state.approved.approved_at) })}
        </p>
      ) : null}
      <form onSubmit={(e) => void submit(e)} className="space-y-2">
        <label className="block space-y-1 text-sm">
          <span>{state.pending ? L("申請の金額を変更する（{v0}）", { v0: priceCurrencyUnits[currency] }) : L("新しい価格を申請する（{v0}）", { v0: priceCurrencyUnits[currency] })}</span>
          <div className="flex gap-2">
            <Input className="flex-1" inputMode={currency === "JPY" ? "numeric" : "decimal"} value={value} onChange={(e) => setValue(e.target.value)} aria-invalid={fieldError ? true : undefined} />
            <select
              aria-label={L("通貨")}
              value={currency}
              onChange={(e) => { setCurrency(e.target.value as PriceCurrency); setFieldError(""); }}
              className="w-36 shrink-0 rounded-md border border-white/25 glass bg-white/10 px-2 py-2 text-sm text-slate-100 outline-none focus:border-blue-400"
            >
              {priceCurrencies.map((c) => <option key={c} value={c} className="text-slate-900">{priceCurrencyLabels[c]}</option>)}
            </select>
          </div>
        </label>
        {currency !== "JPY" ? <PricePreview raw={value} currency={currency} testId={`price-preview-${state.plan}`} /> : null}
        {fieldError ? <p role="alert" className="text-sm text-red-400">{fieldError}</p> : null}
        {message ? <p role="status" className="text-sm text-green-300">{message}</p> : null}
        <Button type="submit" className="w-full" disabled={pending}>
          {state.pending ? L("金額を変更する") : L("申請する")}
        </Button>
        {state.pending ? (
          <Button type="button" className="w-full bg-white/15 hover:bg-white/25" disabled={pending} onClick={() => void withdraw(state.plan)}>
            {L("申請を取り下げる")}
          </Button>
        ) : null}
      </form>
    </section>
  );
}

// 外貨選択時の換算プレビュー（本体 #1251）。送信額と同じ換算関数で計算する。
function PricePreview({ raw, currency, testId }: { raw: string; currency: Exclude<PriceCurrency, "JPY">; testId: string }) {
  const yen = previewYen(raw, currency);
  return (
    <p data-testid={testId} className="text-xs text-slate-300">
      {yen !== null ? <span className="mr-2 text-sm font-semibold text-white">≒ {formatYen(yen)}</span> : null}
      {priceRateNote(currency)}
    </p>
  );
}
