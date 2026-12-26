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
  priceCurrencyLabels,
  priceCurrencyUnits,
  type CoachPricePlan,
  type CoachPricePlanState,
  type CoachPrices,
} from "@/lib/coach-price";
import { baseCurrencies, baseCurrencyForCountry, parseBasePrice, basePriceError, baseAmountText, formatBasePrice, type BaseCurrency, type PriceQuote } from "@/lib/base-price";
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
  const [currencyLoaded, setCurrencyLoaded] = useState<{ key: string | null; currency: BaseCurrency }>({ key: null, currency: "JPY" });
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
      .then((d) => { if (alive) setCurrencyLoaded({ key: userKey, currency: baseCurrencyForCountry(d?.application?.country_code ?? "") }); })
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

function PlanPrice({ state, token, initialCurrency, onChange }: { state: CoachPricePlanState; token: string | null | undefined; initialCurrency: BaseCurrency; onChange: (d: CoachPrices) => void }) {
  const [currency, setCurrency] = useState<BaseCurrency>(state.pending?.base_price?.currency ?? state.base_price?.currency ?? initialCurrency);
  // 承認待ちの円額を初期値に入れるのは初期通貨が JPY のときだけ（外貨のときに円額を外貨額と誤読させない、本体 #1251）。
  const [value, setValue] = useState(state.pending?.base_price ? baseAmountText(state.pending.base_price) : state.pending && initialCurrency === "JPY" ? String(state.pending.price_yen) : "");
  const [fieldError, setFieldError] = useState("");
  const [message, setMessage] = useState("");
  // A15: 申請候補の他通貨プレビュー。換算はサーバ (coachonboarding.Preview) が正本。
  const [preview, setPreview] = useState<{ key: string; jp: PriceQuote; us: PriceQuote } | null>(null);
  useEffect(() => {
    const price = parseBasePrice(value, currency);
    if (!price || !token) {
      // eslint-disable-next-line react-hooks/set-state-in-effect -- 入力が無効ならプレビューを消すため
      setPreview(null);
      return;
    }
    const key = `${state.plan}:${currency}:${value}`;
    let alive = true;
    const timer = setTimeout(() => {
      apiFetch<{ quotes: { JP: PriceQuote; US: PriceQuote } }>("/v1/coach/me/prices/preview", {
        method: "POST", token,
        body: JSON.stringify({ plan: state.plan, base_currency: currency, base_amount: baseAmountText(price) }),
      }).then((d) => { if (alive) setPreview({ key, jp: d.quotes.JP, us: d.quotes.US }); })
        .catch(() => { if (alive) setPreview(null); });
    }, 300);
    return () => { alive = false; clearTimeout(timer); };
  }, [value, currency, token, state.plan]);
  const previewKey = `${state.plan}:${currency}:${value}`;
  const { pending, acquire, release } = useActionLock();
  const label = coachPricePlanLabels[state.plan];
  const description = coachPricePlanDescriptions[state.plan];

  async function submit(event: FormEvent) {
    event.preventDefault();
    setFieldError("");
    setMessage("");
    const price = parseBasePrice(value, currency);
    if (!price) { setFieldError(basePriceError(value,currency)); return; }
    if (!acquire()) return;
    try {
      const d = await apiFetch<CoachPrices>(`/v1/coach/me/prices/${state.plan}`, { method: "PUT", token, body: JSON.stringify(currency === "JPY" ? { price_yen: price.amount_minor } : { base_currency: price.currency, base_amount: baseAmountText(price) }) });
      onChange(d);
      setMessage(state.pending ? L("申請の金額を変更しました") : L("価格を申請しました。運営の承認をお待ちください。"));
    } catch (err) {
      setFieldError(err instanceof ApiRequestError ? err.fields?.base_amount || err.fields?.price_yen || err.message : L("申請できませんでした"));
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
            {state.base_price ? formatBasePrice(state.base_price) : state.price_yen != null ? formatYen(state.price_yen) : L("未設定")}
            {state.is_default ? L("（共通の価格）") : null}
          </dd>
        </div>
        {state.approved ? (
          <div className="flex justify-between gap-3">
            <dt className="text-slate-300">{L("切り替え待ち")}</dt>
            <dd>{(state.approved.base_price ? formatBasePrice(state.approved.base_price) : formatYen(state.approved.price_yen))}</dd>
          </div>
        ) : null}
        {state.pending ? (
          <div className="flex justify-between gap-3">
            <dt className="text-slate-300">{L("承認待ち")}</dt>
            <dd>{(state.pending.base_price ? formatBasePrice(state.pending.base_price) : formatYen(state.pending.price_yen))}</dd>
          </div>
        ) : null}
      </dl>
      {state.rejected && !state.pending ? (
        <div data-testid={`rejected-price-${state.plan}`} className="space-y-1 rounded-lg border border-red-400/40 bg-red-500/10 p-2 text-sm">
          <p className="text-red-200">{L("前回の申請（{v0}）は却下されました", { v0: (state.rejected.base_price ? formatBasePrice(state.rejected.base_price) : formatYen(state.rejected.price_yen)) })}</p>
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
        <div className="space-y-1 text-sm">
          <label htmlFor={`price-${state.plan}`}>{state.pending ? L("申請の金額を変更する（{v0}）", { v0: priceCurrencyUnits[currency] }) : L("新しい価格を申請する（{v0}）", { v0: priceCurrencyUnits[currency] })}</label>
          <div className="flex gap-2">
            <Input id={`price-${state.plan}`} className="flex-1" inputMode={currency === "JPY" ? "numeric" : "decimal"} value={value} onChange={(e) => setValue(e.target.value)} aria-invalid={fieldError ? true : undefined} />
            <select
              aria-label={L("通貨")}
              value={currency}
              onChange={(e) => { setCurrency(e.target.value as BaseCurrency); setFieldError(""); }}
              className="w-36 shrink-0 rounded-md border border-white/25 glass bg-white/10 px-2 py-2 text-sm text-slate-100 outline-none focus:border-blue-400"
            >
              {baseCurrencies.map((c) => <option key={c} value={c} className="text-slate-900">{priceCurrencyLabels[c]}</option>)}
            </select>
          </div>
        </div>
        <p className="text-xs text-slate-300">{L("基準通貨と基準額を保存します。他通貨の表示価格には月次レートが適用されます。")}</p>
        {preview && preview.key === previewKey ? (
          <p data-testid={`price-preview-${state.plan}`} className="text-xs text-slate-200">
            {L("他通貨プレビュー：日本 {v0}／米国 {v1}", {
              v0: formatBasePrice({ currency: preview.jp.currency, amount_minor: preview.jp.amount_minor }),
              v1: formatBasePrice({ currency: preview.us.currency, amount_minor: preview.us.amount_minor }),
            })}
          </p>
        ) : null}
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
