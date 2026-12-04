"use client";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { L } from "@/lib/i18n";
import type { CoachApplication } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useState, type FormEvent } from "react";

export function CoachInviteForm({ token, onAccepted }: { token: string | null; onAccepted: (application: CoachApplication) => void }) {
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (!acquire()) return;
    setError("");
    try {
      const data = await apiFetch<{ application: CoachApplication }>("/v1/coach/invite", { method: "POST", token, body: JSON.stringify({ code }) });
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
      <p className="text-xs text-slate-300">{L("コードを入力すると、運営が用意した内容でコーチとして登録されます。登録後、自分のコーチ画面からいつでも変更できます。")}</p>
      <form onSubmit={onSubmit} className="space-y-3">
        <Input value={code} onChange={(e) => setCode(e.target.value)} placeholder={L("招待コード(8文字)")} aria-label={L("招待コード")} autoCapitalize="characters" autoComplete="off" />
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        <Button type="submit" className="w-full" disabled={pending || !code.trim()}>{L("招待コードで登録する")}</Button>
      </form>
    </section>
  );
}
