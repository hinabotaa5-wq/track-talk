"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { IdentitySession, identityFetch } from "@/components/identity-session";
import { formatDateTime } from "@/lib/format";
import type { CoachCommerce, CoachIdentity, PublicCommerce } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useEffect, useState, type FormEvent } from "react";

// 身元情報（本名・住所・電話番号）の登録画面（本体 #1593）。
// 海外コーチについては個人情報保護法第29条の提供記録のために保持する用途を主とし、
// 継続プランの特定商取引法の表記（サポートプランはコーチが販売者）の用途とは分けて説明する。

const emptyIdentity: CoachIdentity = { legal_name: "", address: "", phone: "" };

function StepChip({ children }: { children: string }) {
  return <span className="ml-1 rounded bg-amber-500/20 px-1.5 py-0.5 text-xs text-amber-200">{children}</span>;
}

export function CoachCommerceSection() {
  return <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
    <h2 className="font-bold">{L("身元情報の登録")}</h2>
    <IdentitySession>{(token) => <CoachCommerceEditor token={token} />}</IdentitySession>
  </section>;
}

function CoachCommerceEditor({ token }: { token: string }) {
  const [data, setData] = useState<CoachCommerce | null>(null);
  const [identity, setIdentity] = useState<CoachIdentity>(emptyIdentity);
  const [checked, setChecked] = useState<boolean[]>([]);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [planID, setPlanID] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [bulkConfirmed, setBulkConfirmed] = useState(false);
  const { pending, acquire, release } = useActionLock();

  function apply(d: CoachCommerce) {
    setData(d);
    setIdentity(d.identity ? { ...d.identity, phone: d.identity.phone ?? "" } : emptyIdentity);
    setChecked(d.checklist.map(() => !d.required));
    setPlanID((prev) => (d.plans.length === 1 ? d.plans[0].id : d.plans.some((plan) => plan.id === prev) ? prev : ""));
  }

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    identityFetch<CoachCommerce>("/v1/coach", token)
      .then((d) => { if (!cancelled) apply(d); })
      .catch((e) => { if (!cancelled) setError(e instanceof Error ? e.message : L("表記を読み込めませんでした")); });
    return () => { cancelled = true; };
  }, [token]);

  async function send(path: string, body: object | undefined, done: string, method = "PUT") {
    if (!acquire()) return;
    setError(""); setMessage("");
    try {
      await identityFetch(path, token, method, body);
      apply(await identityFetch<CoachCommerce>("/v1/coach", token));
      setConfirmed(false);
      setBulkConfirmed(false);
      setMessage(done);
    } catch (e) {
      setError(e instanceof Error ? e.message : L("保存できませんでした"));
    } finally {
      release();
    }
  }

  function onSaveIdentity(e: FormEvent) {
    e.preventDefault();
    void send("/v1/coach/identity", identity, L("登録しました"));
  }

  if (!data) return error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null;
  const nameDone = (data.identity?.legal_name ?? "").trim() !== "";
  const addressDone = (data.identity?.address ?? "").trim() !== "";
  const phoneDone = (data.identity?.phone ?? "").trim() !== "";
  // 身元登録の完了は氏名・住所のみで判定する。電話番号は特商法表記を公開する場合のみ必須（本体 #1593）。
  const identityDone = data.identity !== null && nameDone && addressDone;
  const phoneNeededForDisclosure = identityDone && data.required && !phoneDone;
  const unauthorized = data.plans.filter((plan) => !plan.authorized).length;
  const step3Chip = data.plans.length === 0 ? L("待ち") : unauthorized === 0 ? L("完了") : L("あと{v0}件", { v0: unauthorized });
  const nextAction = !identityDone
    ? L("身元情報を登録してください")
    : unauthorized > 0
      ? L("未承認のプランの公開設定をしてください")
      : data.plans.length === 0
        ? L("プランがまだありません（継続プランは受付をONにするとプランが作れます）")
        : L("完了：公開設定まで終わっています");
  const step2Detail = data.required
    ? data.forced
      ? <>{L("表記する")} ({L("運営指定")})</>
      : L("表記する")
    : <>{L("表記しない（申告済み）")}{data.exempt_declared_at ? L("{at} に申告しました。", { at: formatDateTime(data.exempt_declared_at) }) : null}</>;
  return (
    <div className="space-y-3">
      <div className="space-y-1 border-b border-white/15 pb-3">
        <p className="text-sm font-semibold">{L("次にやること：{v0}", { v0: nextAction })}</p>
        <ol className="space-y-1 text-sm">
          <li>{L("ステップ1 身元情報の登録")}<StepChip>{identityDone ? L("完了") : L("次はこれ")}</StepChip>
            {phoneNeededForDisclosure ? <span className="ml-2 text-xs text-amber-200">{L("特定商取引法の表記を公開する場合は、電話番号の登録が必要です")}</span> : null}</li>
          <li>{L("ステップ2 表記の要否")}<StepChip>{L("完了")}</StepChip><span className="ml-2 text-xs text-slate-300">{step2Detail}</span></li>
          <li>{L("ステップ3 プランの公開設定")}<StepChip>{step3Chip}</StepChip></li>
        </ol>
      </div>
      <p className="text-sm text-slate-300">{L("海外コーチの本名・住所は、個人情報保護法第29条に基づく提供記録のために保持します。選手のデータを海外コーチへ渡すとき、提供先を特定できるよう記録するもので、選手や一般には表示しません。ただし、法令に基づく開示請求等により開示され得ます。住所は、実際に機能する事業拠点の業務用住所でもかまいません。私書箱単独は使えません。")}</p>
      <p className="text-sm text-slate-300">{L("これとは別に、継続プランで特定商取引法の表記を公開する場合は、本人が確認したプランに氏名・住所・電話番号が表示されます。電話番号はその場合にのみ必須で、身元情報の登録だけでは任意です。")}</p>
      <p className="text-sm font-semibold">{L("ステップ1 身元情報の登録")}<StepChip>{identityDone ? L("完了") : L("次はこれ")}</StepChip></p>
      <form onSubmitCapture={validateLength} method="post" onSubmit={onSaveIdentity} className="space-y-2">
        <label className="block text-sm">{L("氏名（本名）")}<Input value={identity.legal_name} charLimit={80} onChange={(e) => setIdentity({ ...identity, legal_name: e.target.value })} aria-label={L("氏名")} /></label>
        <label className="block text-sm">{L("住所")}<Input value={identity.address} charLimit={200} onChange={(e) => setIdentity({ ...identity, address: e.target.value })} aria-label={L("住所")} /></label>
        <label className="block text-sm">{L("電話番号（任意）")}<Input value={identity.phone} inputMode="tel" charLimit={20} onChange={(e) => setIdentity({ ...identity, phone: e.target.value })} aria-label={L("電話番号")} /></label>
        <p className="text-xs text-slate-300">{L("暗号化して保存します。表記を公開しない場合は表示せず、提供記録・開示請求・紛争の対応にだけ使います。電話番号を登録した場合は、このほか重大な緊急の連絡にだけ使い、ふだんの連絡には使いません。コーチをやめたり退会したりしても、最後の取引とやめた時の遅いほうから5年間は保管し、提供記録の保存期間が終わるまでは保持する場合があります。その後に削除します。")}</p>
        <Button type="submit" disabled={pending}>{data.identity ? L("登録内容を更新する") : L("登録する")}</Button>
      </form>

      <div className="space-y-2 border-t border-white/15 pt-3">
        <p className="text-sm font-semibold">{L("ステップ2 表記の要否：{v0}", { v0: data.required ? L("表記する") : L("表記しない（申告済み）") })}<StepChip>{L("完了")}</StepChip></p>
        {data.forced ? (
          <p className="text-xs text-amber-200">{L("運営が表記要にしました。変える場合はお問い合わせください。")}</p>
        ) : data.required ? (
          <>
            <p className="text-xs text-slate-300">{L("事業としての販売にあたらない場合だけ、表記を不要にできます。次のすべてに当てはまるときにチェックしてください。")}</p>
            {data.checklist.map((item, i) => (
              <label key={item} className="flex items-start gap-2 text-sm">
                <input type="checkbox" className="mt-1" checked={checked[i] ?? false} onChange={(e) => setChecked(checked.map((c, j) => (j === i ? e.target.checked : c)))} />
                <span>{L(item)}</span>
              </label>
            ))}
            <Button type="button" disabled={pending || !checked.every(Boolean)} onClick={() => void send("/v1/coach/exemption", { exempt: true, checklist_version: data.checklist_version, checked }, L("表記不要と申告しました"))}>{L("表記不要と申告する")}</Button>
          </>
        ) : (
          <>
            <p className="text-xs text-slate-300">{L("{v0}事業の実態があると運営が判断した場合は、表記要に戻します。", { v0: data.exempt_declared_at ? L("{at} に申告しました。", { at: formatDateTime(data.exempt_declared_at) }) : null })}</p>
            <Button type="button" disabled={pending} onClick={() => void send("/v1/coach/exemption", { exempt: false }, L("表記する設定に戻しました"))}>{L("表記する設定に戻す")}</Button>
          </>
        )}
      </div>
      {data.identity && unauthorized >= 2 && (
        <form onSubmitCapture={validateLength} method="post" className="space-y-2 border-t border-white/15 pt-3" onSubmit={(e) => {
          e.preventDefault();
          void send("/v1/coach/disclosures", { confirm: bulkConfirmed, identity_revision: data.identity_revision }, L("公開設定を保存しました"));
        }}>
          <p className="text-sm font-semibold">{L("未承認のプランを一括で承認する")}</p>
          <ul className="list-disc space-y-1 pl-5 text-sm">
            {data.plans.map((plan) => <li key={plan.id}>{plan.title}{plan.authorized ? L("（設定済み）") : ""}</li>)}
          </ul>
          <label className="flex gap-2"><input type="checkbox" checked={bulkConfirmed} onChange={(e) => setBulkConfirmed(e.target.checked)} required />
            {data.required ? L("上のプランすべてに、登録した氏名・住所と表示用電話番号を公開する") : L("上のプランすべてを、身元情報の表記なしで公開する")}
          </label>
          <Button disabled={pending || !bulkConfirmed}>{L("一括で公開設定を保存する")}</Button>
        </form>
      )}
      {data.identity && data.plans.length > 0 && (
        <form onSubmitCapture={validateLength} method="post" className="space-y-2 border-t border-white/15 pt-3" onSubmit={(e) => {
          e.preventDefault();
          void send(`/v1/coach/disclosures/${planID}`, { confirm: confirmed, identity_revision: data.identity_revision }, L("公開設定を保存しました"));
        }}>
          <p className="text-sm font-semibold">{L("ステップ3 プランの公開設定")}<StepChip>{step3Chip}</StepChip></p>
          <label className="block">{L("表示を設定するプラン")}<select className="mt-1 w-full rounded-md border border-white/25 glass bg-white/10 px-3 py-2 text-base text-slate-100 outline-none focus:border-blue-400" required value={planID} onChange={(e) => {
              setPlanID(e.target.value); setConfirmed(false);
            }}>
              <option value="">{L("プランを選択")}</option>
              {data.plans.map((plan) => <option key={plan.id} value={plan.id}>{plan.title}{plan.authorized ? L("（設定済み）") : ""}</option>)}
            </select>
          </label>
          <label className="flex gap-2"><input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} required />
            {data.required ? L("このプランのページに登録した氏名・住所と表示用電話番号を公開する") : L("このプランを身元情報の表記なしで公開する")}
          </label>
          <Button disabled={pending || !planID || !confirmed}>{L("公開設定を保存する")}</Button>
          {data.plans.some((plan) => plan.id === planID && plan.authorized) && <Button type="button" variant="secondary" disabled={pending} onClick={() => void send(`/v1/coach/disclosures/${planID}`, undefined, L("公開を取り消しました"), "DELETE")}>{L("公開を取り消す")}</Button>}
        </form>
      )}
      {data.identity && data.plans.length === 0 && (
        <div className="space-y-1 border-t border-white/15 pt-3">
          <p className="text-sm font-semibold">{L("ステップ3 プランの公開設定")}<StepChip>{step3Chip}</StepChip></p>
          <p className="text-sm">{L("プランの編集画面で公開に設定すると、ここで表示を確認できます。")}</p>
        </div>
      )}
      {message ? <p role="status" className="text-sm text-blue-200">{message}</p> : null}
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
    </div>
  );
}

// プランのページに出すコーチの表記。価格・期間・返金の条件はプランの内容をそのまま使う。
export function CoachCommerceDisclosure({ commerce }: { commerce: PublicCommerce }) {
  if (!commerce.required) {
    return <p className="text-xs leading-5 text-slate-300">{L("このコーチは、事業としての販売にあたらないと申告しているため、特定商取引法に基づく表記はありません。")}</p>;
  }
  if (!commerce.registered) {
    return <p className="text-xs text-slate-300">{L("このコーチの特定商取引法に基づく表記は準備中です。")}</p>;
  }
  return (
    <details className="rounded-lg border border-white/20 bg-white/5 p-2 text-sm">
      <summary className="cursor-pointer font-semibold">{L("特定商取引法に基づく表記（販売者: コーチ）")}</summary>
      <dl className="mt-2 space-y-1">
        <div><dt className="text-xs text-slate-300">{L("販売者")}</dt><dd>{commerce.legal_name}</dd></div>
        <div><dt className="text-xs text-slate-300">{L("住所")}</dt><dd>{commerce.address}</dd></div>
        <div><dt className="text-xs text-slate-300">{L("電話番号")}</dt><dd>{commerce.phone}</dd></div>
        <div><dt className="text-xs text-slate-300">{L("販売価格・提供期間・返金の条件")}</dt><dd>{L("このページのプランの内容のとおりです。")}</dd></div>
        <div><dt className="text-xs text-slate-300">{L("支払方法・支払時期")}</dt><dd>{L("コーチが申し込みを承諾したあと、TrackTalk の決済画面でクレジットカード決済を行います。")}</dd></div>
      </dl>
    </details>
  );
}
