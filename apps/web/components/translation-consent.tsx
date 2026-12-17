"use client";

import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";

// 翻訳同意（#1955）: 言語が異なる相手とのやり取りを外部翻訳（Anthropic）へ
// 送ることへの同意。2026-12-18 運営者決定で形を変えた：
// - 申込み画面（coachID あり）: 言語が異なるコーチのときだけ表示し、同意を必須にする。
//   同じ言語のコーチではチェックを表示しない（翻訳しないため聞かない）。
// - 設定画面（coachID なし）: いつでも同意・撤回できる。撤回後は原文のみ表示する。
type TranslationConsentState = { consented: boolean; required?: boolean };
// 読み込んだ結果がどのコーチ向けか（コーチを選び直したら前の結果は使わない）。
type LoadedState = TranslationConsentState & { key: string };

export function TranslationConsentCheckbox({
  coachID,
  onReadyChange,
  disabled,
}: {
  coachID?: string;
  // 申込みを送ってよい状態か（同意が不要、または同意済み）を親へ伝える。
  onReadyChange?: (ready: boolean) => void;
  disabled?: boolean;
}) {
  const { token } = useAuth();
  const [loaded, setLoaded] = useState<LoadedState>();
  const key = coachID ?? "";
  const state = loaded?.key === key ? loaded : undefined;
  const [pending, setPending] = useState(false);
  const forApplication = coachID !== undefined;

  useEffect(() => {
    if (!token || (forApplication && !coachID)) return;
    const controller = new AbortController();
    const query = coachID ? `?coach_id=${encodeURIComponent(coachID)}` : "";
    apiFetch<TranslationConsentState>(`/v1/me/translation-consent${query}`, {
      token,
      signal: controller.signal,
    }).then(
      (res) => {
        if (!controller.signal.aborted) setLoaded({ key, consented: res?.consented === true, required: res?.required === true });
      },
      // 読めないときは送信を止めず、申込み時のサーバー判定（欄エラー）に任せる。
      () => {
        if (!controller.signal.aborted) setLoaded({ key, consented: false, required: false });
      },
    );
    return () => controller.abort();
  }, [token, coachID, forApplication, key]);

  const required = forApplication && state?.required === true;
  // 未ログイン（申込みフォームはログイン前でも書ける）の間は送信を止めない。送信時はサーバーが判定する。
  const ready = !forApplication || !token || (state !== undefined && (!required || state.consented));
  useEffect(() => {
    onReadyChange?.(ready);
  }, [ready, onReadyChange]);

  async function toggle(next: boolean) {
    if (!token || pending) return;
    setPending(true);
    const prev = loaded;
    setLoaded((s) => (s ? { ...s, consented: next } : s));
    try {
      const res = await apiFetch<TranslationConsentState>("/v1/me/translation-consent", {
        token,
        method: "POST",
        body: JSON.stringify({ consented: next }),
      });
      setLoaded((s) => (s ? { ...s, consented: res.consented } : s));
    } catch {
      setLoaded(prev);
    } finally {
      setPending(false);
    }
  }

  // 申込み画面で同じ言語のコーチ（または判定前）ならチェックを出さない。
  if (forApplication && !required) return null;

  return (
    <label className="flex items-start gap-2 text-sm text-slate-200" data-testid="translation-consent">
      <input
        type="checkbox"
        className="mt-1"
        checked={state?.consented ?? false}
        disabled={!token || state === undefined || pending || disabled}
        onChange={(event) => void toggle(event.target.checked)}
      />
      <span>
        {forApplication
          ? L("このコーチとは使う言語が異なるため、やり取りを翻訳して表示します。そのために文面を外部の翻訳サービス（Anthropic）へ送ることに同意します。このコーチへのお申し込みには同意が必要です。同意は設定画面からいつでも撤回でき、撤回後は原文のみ表示されます。")
          : L("言語が異なるコーチとのやり取りを翻訳するため、文面を外部の翻訳サービス（Anthropic）へ送ることに同意します。言語が異なるコーチへの新しいお申し込みには同意が必要です。撤回すると、その後は翻訳せず原文のみ表示します。")}
      </span>
    </label>
  );
}
