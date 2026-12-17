"use client";

import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";

// 翻訳同意（#1955）: 言語が異なる相手とのやり取りを外部翻訳（Anthropic）へ
// 送ることへの同意。同意しなくても申込み・購入・回答受領はでき、原文のみ表示になる。
// 設定画面（プライバシー）からいつでも撤回できる。
export function TranslationConsentCheckbox() {
  const { token } = useAuth();
  const [consented, setConsented] = useState<boolean>();
  const [pending, setPending] = useState(false);

  useEffect(() => {
    if (!token) return;
    const controller = new AbortController();
    apiFetch<{ consented: boolean }>("/v1/me/translation-consent", {
      token,
      signal: controller.signal,
    }).then(
      (res) => {
        if (!controller.signal.aborted) setConsented(res.consented);
      },
      () => undefined,
    );
    return () => controller.abort();
  }, [token]);

  async function toggle(next: boolean) {
    if (!token || pending) return;
    setPending(true);
    const prev = consented;
    setConsented(next);
    try {
      const res = await apiFetch<{ consented: boolean }>("/v1/me/translation-consent", {
        token,
        method: "POST",
        body: JSON.stringify({ consented: next }),
      });
      setConsented(res.consented);
    } catch {
      setConsented(prev);
    } finally {
      setPending(false);
    }
  }

  return (
    <label className="flex items-start gap-2 text-sm text-slate-200">
      <input
        type="checkbox"
        className="mt-1"
        checked={consented ?? false}
        disabled={!token || consented === undefined || pending}
        onChange={(event) => void toggle(event.target.checked)}
      />
      <span>
        {L("言語が異なるコーチとのやり取りを翻訳するため、文面を外部の翻訳サービス（Anthropic）へ送ることに同意します。同意しなくても申し込めます。その場合は原文のみ表示されます。同意は設定画面からいつでも撤回できます。")}
      </span>
    </label>
  );
}
