"use client";
import { validateLength } from "@/lib/validate-length";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachTermsConsentBody } from "@/lib/coach-terms";
import { detectBrowserLocale, L } from "@/lib/i18n";
import type { CoachApplication } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useState, type FormEvent } from "react";

export function CoachInviteForm({ token, onAccepted }: { token: string | null; onAccepted: (application: CoachApplication) => void }) {
  const [code, setCode] = useState("");
  const [agreed, setAgreed] = useState(false);
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (!agreed || !acquire()) return;
    setError("");
    try {
      const data = await apiFetch<{ application: CoachApplication }>("/v1/coach/invite", {
        method: "POST",
        token,
        body: JSON.stringify({ code, ...coachTermsConsentBody(detectBrowserLocale()) }),
      });
      onAccepted(data.application);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.fields?.code || err.message : L("送信に失敗しました"));
    } finally {
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-xl border border-white/20 bg-white/10 p-4">
      <h2 className="font-semibold">{L("招待コードでコーチ登録")}</h2>
      <p className="text-sm text-slate-200">{L("運営から受け取った招待コードを入力すると、用意されたプロフィールでコーチ登録が完了します")}</p>
      <p className="text-sm text-slate-200">{L("コーチ登録は国内外とも18歳以上の方のみです。")}</p>
      <p className="text-xs text-slate-300">{L("コードを入力すると、運営が用意した内容でコーチとして登録されます。登録後、自分のコーチ画面からいつでも変更できます。")}</p>
      <form onSubmitCapture={validateLength} onSubmit={onSubmit} className="space-y-3">
        <Input charLimit={8} hideCounter value={code} onChange={(e) => setCode(e.target.value)} placeholder={L("招待コード(8文字)")} aria-label={L("招待コード")} autoCapitalize="characters" autoComplete="off" />
        <p className="text-xs leading-6 text-slate-300">
          {L("コーチ向けの条件を確認してください。海外コーチは")}{" "}
          <Link href="/legal/coach-terms" className="text-blue-300 underline">Terms of Engagement for Overseas Coaches</Link>
          {L("と、米国居住の顧客からの依頼に適用される")}{" "}
          <Link href="/legal/coach-addendum" className="text-blue-300 underline">Coach Contract Addendum (United States orders)</Link>
          {L("、国内コーチは")}{" "}
          <Link href="/terms?document=ja" className="text-blue-300 underline">{L("利用規約")}</Link>
          {L("のコーチに関する定めによります。")}
        </p>
        <label className="flex cursor-pointer items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1 size-4 shrink-0 accent-blue-600"
            checked={agreed}
            disabled={pending}
            onChange={(e) => setAgreed(e.target.checked)}
          />
          <span>{L("上記のコーチ向け条件を確認し、同意します")}</span>
        </label>
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        <Button type="submit" className="w-full" disabled={pending || !code.trim() || !agreed}>{L("招待コードで登録する")}</Button>
      </form>
    </section>
  );
}
