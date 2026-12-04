"use client";

import { useSolicitationGuard } from "@/components/contact-notice";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { L } from "@/lib/i18n";
import { reviewClarificationMaxChars, reviewClarifyMaxChars } from "@/lib/review";
import { coachResponseWarningText, looksLikePrivateSolicitation } from "@/lib/solicitation";
import { useActionLock } from "@/lib/use-action-lock";
import { useState, type FormEvent } from "react";

// 返却後の無料の確認質問（選手）と、それへの補足（コーチ）のフォーム（本体 #1181）。
// 選手は返却から7日以内に1回だけ、自由記述で質問でき、コーチは補足を1回だけ返す。スタンダード・プレミアム共通。
// 文字数は API と同じく文字（コードポイント）で数える。上限を超えたら送信できない。

const countChars = (s: string) => Array.from(s.trim()).length;

function fieldError(err: unknown, field: string): string {
  if (err instanceof ApiRequestError) return err.fields?.[field] ?? err.message;
  return L("送信に失敗しました");
}

function Counter({ count, max }: { count: number; max: number }) {
  return <span className={`block text-right text-xs ${count > max ? "text-red-400" : "text-slate-300"}`}>{count}/{max}</span>;
}

// 選手の確認質問のフォーム。出すかどうかは API の clarify_available で決める。
export function ReviewClarifyForm<T>({ requestID, token, onSent }: { requestID: string; token: string | null; onSent: (r: T) => void }) {
  const [body, setBody] = useState("");
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();
  const count = countChars(body);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (count === 0 || count > reviewClarifyMaxChars || !acquire()) return;
    setError("");
    try {
      onSent(await apiFetch<T>(`/v1/coaching/requests/${requestID}/clarify`, { method: "POST", token, body: JSON.stringify({ body: body.trim() }) }));
    } catch (err) {
      setError(fieldError(err, "body"));
    } finally {
      release();
    }
  }

  return (
    <form onSubmit={onSubmit} aria-label={L("回答について質問する")} className="space-y-2 rounded-2xl border border-white/20 glass bg-white/5 p-4">
      <h2 className="text-sm font-semibold">{L("回答について質問する（1回だけ無料）")}</h2>
      <p className="text-xs text-slate-300">{L("返却から7日以内に1回だけ、回答について無料で質問できます。コーチが補足を1回返します。")}</p>
      <Textarea
        aria-label={L("コーチへの質問")}
        rows={4}
        value={body}
        onChange={(e) => setBody(e.target.value)}
        disabled={pending}
        aria-invalid={count > reviewClarifyMaxChars}
      />
      <Counter count={count} max={reviewClarifyMaxChars} />
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      <Button type="submit" className="w-full" disabled={pending || count === 0 || count > reviewClarifyMaxChars}>
        {pending ? L("送信中...") : L("質問を送る")}
      </Button>
    </form>
  );
}

// コーチの添削回答と同じく、公開先への案内は警告せず、私的な誘導だけ初回に止める（本体 #1153）。
const coachClarificationGuard = { detect: looksLikePrivateSolicitation, warningText: coachResponseWarningText };

// コーチの補足のフォーム。clarifying（選手の質問に未回答）の依頼でだけ出す。
export function ReviewClarificationForm<T>({ requestID, token, onSent }: { requestID: string; token: string | null; onSent: (r: T) => void }) {
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();
  const guard = useSolicitationGuard(coachClarificationGuard);
  const count = countChars(text);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (count === 0 || count > reviewClarificationMaxChars) return;
    if (!guard.allow(text)) return;
    if (!acquire()) return;
    setError("");
    try {
      onSent(await apiFetch<T>(`/v1/coaching/requests/${requestID}/clarification`, { method: "POST", token, body: JSON.stringify({ clarification: text.trim() }) }));
    } catch (err) {
      setError(fieldError(err, "clarification"));
    } finally {
      release();
    }
  }

  return (
    <form onSubmit={onSubmit} aria-label={L("補足を書く")} className="space-y-2 rounded-2xl border border-amber-400/40 bg-amber-500/10 p-4">
      <h2 className="text-sm font-semibold">{L("選手から確認質問が届きました")}</h2>
      <p className="text-xs text-slate-300">{L("回答の最後にある確認質問を読んで、補足を1回だけ返してください。")}</p>
      {guard.warning}
      <Textarea
        aria-label={L("補足（1回だけ送れます）")}
        rows={5}
        value={text}
        onChange={(e) => setText(e.target.value)}
        disabled={pending}
        aria-invalid={count > reviewClarificationMaxChars}
      />
      <Counter count={count} max={reviewClarificationMaxChars} />
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      <Button type="submit" className="w-full" disabled={pending || count === 0 || count > reviewClarificationMaxChars}>
        {pending ? L("送信中...") : L("補足を送る")}
      </Button>
    </form>
  );
}
