"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { FieldBlock } from "@/components/consult-fields";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { ApiRequestError, apiFetch } from "@/lib/api";
import { coachEventLabels } from "@/lib/coach-recruit";
import type { SupportConsultSettings } from "@/lib/support-consult";
import type { CoachApplication, CoachEvent } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useEffect, useState } from "react";

// 1ヶ月プランの「相談の受付設定」。固定期間のプランを出品する代わりに、受付中かどうか、担当できる種目、
// 相談で聞きたいこと・サポートできる内容、価格の目安を設定する。期間・内容・価格は、相談のあとの提案で決める。
// 受け入れ状況は、ここで手で切り替える「受付中／受付停止中」だけ（人数の上限は置かない）。
// 担当サービスの選択欄は廃止したので、1ヶ月プランを未登録のコーチが受付中で保存したときは、既存の
// PATCH /v1/coach/me/services で1ヶ月プランを担当サービスに足してから受付設定を保存する。
// 動画添削（コーチ画面トップの受付中トグル）とは別物で、ここでは触らない。
export function CoachConsultSettings({ coach, token, onCoachChange }: { coach: CoachApplication; token: string | null; onCoachChange?: (c: CoachApplication) => void }) {
  const [s, setS] = useState<SupportConsultSettings | null>(null);
  const [approved, setApproved] = useState(true);
  const [min, setMin] = useState("");
  const [max, setMax] = useState("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const { pending, acquire, release } = useActionLock();
  const canServe = (coach.service_types ?? []).includes("competition_support");

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ settings: SupportConsultSettings; disclosure_approved?: boolean }>("/v1/coach/me/support-consult", { token })
      .then((d) => {
        if (cancelled) return;
        setS(d.settings);
        setMin(d.settings.price_min_yen?.toString() ?? "");
        setMax(d.settings.price_max_yen?.toString() ?? "");
        setApproved(d.disclosure_approved !== false);
      })
      .catch(() => { if (!cancelled) setError(L("相談の受付設定を読み込めませんでした")); });
    return () => { cancelled = true; };
  }, [token]);

  async function save() {
    if (!s || !acquire()) return;
    setError("");
    setFields({});
    setSaved(false);
    const num = (v: string) => (v.trim() === "" ? null : Number(v.replace(/[,，円\s]/g, "")));
    try {
      if (s.accepting && !canServe) {
        const services = [...(coach.service_types ?? []), "competition_support"];
        const c = await apiFetch<{ application: CoachApplication }>("/v1/coach/me/services", { method: "PATCH", token, body: JSON.stringify({ service_types: services }) });
        onCoachChange?.(c.application);
      }
      const d = await apiFetch<{ settings: SupportConsultSettings }>("/v1/coach/me/support-consult", {
        method: "PUT", token, body: JSON.stringify({ ...s, price_min_yen: num(min), price_max_yen: num(max) }),
      });
      setS(d.settings);
      setSaved(true);
    } catch (e) {
      if (e instanceof ApiRequestError && e.fields?.service_types) setError(e.fields.service_types);
      else if (e instanceof ApiRequestError && e.fields) setFields(e.fields);
      else setError(e instanceof ApiRequestError ? e.message : L("保存できませんでした"));
    } finally {
      release();
    }
  }

  return (
    <section aria-label={L("受付設定")} className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
      <div className="space-y-1">
        <h2 className="font-bold">{L("受付設定")}</h2>
        <p className="text-xs text-slate-300">{L("受付中にすると、コーチ一覧に出て相談を受け付けます。")}</p>
      </div>
      {s ? (
        <form onSubmitCapture={validateLength} className="space-y-3" onSubmit={(e) => { e.preventDefault(); void save(); }}>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={s.accepting} onChange={(e) => setS({ ...s, accepting: e.target.checked })} />
            <span className="font-semibold">{L("受付中にする")}</span>
          </label>
          {fields.accepting ? <p className="text-sm text-red-400">{fields.accepting}</p> : null}
          <FieldBlock label={L("相談を受ける種目")} error={fields.events}>
            <div className="flex flex-wrap gap-2">
              {(coach.events ?? []).map((ev: CoachEvent) => {
                const on = s.events.includes(ev);
                return (
                  <button key={ev} type="button" aria-pressed={on}
                    className={`rounded-full border px-3 py-1.5 text-sm ${on ? "border-blue-400 bg-blue-500/30 text-pure-white" : "border-white/25 bg-white/10 text-slate-200"}`}
                    onClick={() => setS({ ...s, events: on ? s.events.filter((x) => x !== ev) : [...s.events, ev] })}>{coachEventLabels[ev]}</button>
                );
              })}
            </div>
          </FieldBlock>
          <FieldBlock label={L("相談で聞きたいこと・サポートできる内容（1000文字まで）")} error={fields.description}>
            <Textarea aria-label={L("相談で聞きたいこと・サポートできる内容")} rows={4} charLimit={1000} value={s.description} onChange={(e) => setS({ ...s, description: e.target.value })} />
          </FieldBlock>
          <FieldBlock label={L("価格の目安（任意・円）。選手は相談の前に見られます。実際の価格は提案で決めます")} error={fields.price_min_yen}>
            <div className="flex items-center gap-2">
              <Input aria-label={L("価格の目安の下限")} inputMode="numeric" value={min} onChange={(e) => setMin(e.target.value)} />
              <span>{L("〜")}</span>
              <Input aria-label={L("価格の目安の上限")} inputMode="numeric" value={max} onChange={(e) => setMax(e.target.value)} />
            </div>
          </FieldBlock>
          {s.accepting && !approved ? <p className="text-xs text-amber-300">{L("特商法の表記が承認されるまで、選手側には公開されません。")}<Link href="/coach/commerce" className="underline">{L("特商法・身元")}</Link>{L("で、このサービスの表記を承認してください。")}</p> : null}
          {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
          {saved ? <p role="status" className="text-sm text-emerald-300">{L("保存しました")}</p> : null}
          <Button type="submit" disabled={pending}>{L("保存する")}</Button>
        </form>
      ) : error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      <Link href="/coach/support-consults" className="block text-blue-300 underline">{L("届いた相談を見る")}</Link>
    </section>
  );
}
