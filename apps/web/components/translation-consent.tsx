"use client";

import { useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";
import { translationConsentLabel, translationConsentVersion } from "@/lib/translation-consent";

// 翻訳同意（本体 #2023、#1955 の置き換え）。言語が異なるコーチへの申込みごとに、黄色枠の
// 必須チェックとして出す（海外コーチへの提供同意 ForeignCoachConsent と同じ形）。同じ言語の
// コーチでは出さない。チェックは毎回未チェックから始め、前の申込みの同意は引き継がない。
// 撤回機能は無い（設定画面の同意・撤回は撤去した）。版とチェック文言は lib/translation-consent.ts。

export type TranslationConsentKind = "standard" | "premium" | "contract" | "consultation";

function itemsText(kind: TranslationConsentKind): string {
  return kind === "contract" ? L("メッセージ・メニューなど") : L("質問文・回答文など");
}

function ConsentText({ coachName, kind }: { coachName: string; kind: TranslationConsentKind }) {
  return (
    <>
      <p className="font-semibold text-slate-100">{L("やり取りの翻訳について")}</p>
      <p className="leading-6 text-slate-200">
        {L("{name}さんとは使う言語が異なるため、この申込みのやり取り（{items}）を翻訳して表示します。翻訳のため、文面を外部の翻訳サービス（Anthropic、米国）へ送ります。", {
          name: coachName,
          items: itemsText(kind),
        })}
      </p>
    </>
  );
}

// 申込み画面の黄色枠。show が false なら何も出さない（同じ言語のコーチ）。
export function TranslationConsent({ show, coachName, kind, checked, onChange, disabled }: {
  show: boolean;
  coachName: string;
  kind: TranslationConsentKind;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  if (!show) return null;
  return (
    <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/10 p-3 text-sm" data-testid="translation-consent">
      <ConsentText coachName={coachName} kind={kind} />
      <label className="flex items-start gap-2 font-semibold text-slate-100">
        <input
          type="checkbox"
          className="mt-1 size-4 shrink-0"
          checked={checked}
          disabled={disabled}
          onChange={(e) => onChange(e.target.checked)}
        />
        <span>{L(translationConsentLabel)}</span>
      </label>
    </div>
  );
}

export type TranslationConsentPrompt = {
  ref_type: "review" | "contract" | "consultation";
  ref_id: string;
};

// 進行中の申込み（同意の記録が無いまま言語が異なる相手と続いているもの）で、申込者に出す黄色枠。
// 同意すると POST /v1/coaching/translation-consent で記録し、翻訳を始めるため画面を読み直す。
// 同意しなければ原文のまま続けられる。
export function TranslationConsentPromptBox({ prompt, coachName, kind, onAgreed }: {
  prompt: TranslationConsentPrompt | null | undefined;
  coachName: string;
  kind: TranslationConsentKind;
  onAgreed?: () => void;
}) {
  const { token } = useAuth();
  const [checked, setChecked] = useState(false);
  const [pending, setPending] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState(false);
  if (!prompt || done) return null;

  async function agree() {
    if (!token || !prompt || !checked || pending) return;
    setPending(true);
    setError(false);
    try {
      await apiFetch("/v1/coaching/translation-consent", {
        token,
        method: "POST",
        body: JSON.stringify({
          ref_type: prompt.ref_type,
          ref_id: prompt.ref_id,
          translation_consent: true,
          translation_consent_version: translationConsentVersion,
        }),
      });
      setDone(true);
      if (onAgreed) onAgreed();
      else window.location.reload();
    } catch {
      setError(true);
    } finally {
      setPending(false);
    }
  }

  return (
    <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/10 p-3 text-sm" data-testid="translation-consent-prompt">
      <ConsentText coachName={coachName} kind={kind} />
      <p className="leading-6 text-slate-200">{L("同意しない場合は、翻訳せず原文のまま表示します。")}</p>
      <label className="flex items-start gap-2 font-semibold text-slate-100">
        <input
          type="checkbox"
          className="mt-1 size-4 shrink-0"
          checked={checked}
          disabled={pending}
          onChange={(e) => setChecked(e.target.checked)}
        />
        <span>{L(translationConsentLabel)}</span>
      </label>
      <button
        type="button"
        className="rounded-lg bg-[#0d3d8f] px-3 py-2 text-sm font-semibold text-white disabled:opacity-50"
        disabled={!checked || pending || !token}
        onClick={() => void agree()}
      >
        {L("同意して翻訳を始める")}
      </button>
      {error ? <p className="text-red-300">{L("同意を記録できませんでした。時間をおいてもう一度お試しください。")}</p> : null}
    </div>
  );
}
