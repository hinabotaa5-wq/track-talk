"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import type { CoachingGuardian, CoachingMe } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useEffect, useState, type FormEvent } from "react";

const guardianLabels: Record<CoachingGuardian["status"], string> = {
  get pending() { return L("保護者の同意待ち"); },
  get consented() { return L("保護者が同意済み"); },
  get declined() { return L("保護者が同意しませんでした"); },
  get revoked() { return L("保護者が同意を取り消しました"); },
};

// 18歳未満の人が、保護者に同意のリンクをメールで送る。パーソナル指導は、コーチが引き受けたあとのここで初めて聞く。
// リンクは API が保護者のメールあてに送り、本人の画面には出さない（本人だけで同意できないように）。
export function GuardianLinkForm({ token }: { token: string | null }) {
  const [guardian, setGuardian] = useState<CoachingGuardian | null | undefined>(undefined);
  const [loadError, setLoadError] = useState("");
  const [reloadCount, setReloadCount] = useState(0);
  const [email, setEmail] = useState("");
  const [emailError, setEmailError] = useState("");
  const [message, setMessage] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<CoachingMe>("/v1/me/coaching", { token })
      .then((me) => {
        if (!cancelled) setGuardian(me.guardian);
      })
      .catch((err) => {
        // 状態が分からないまま「まだ送っていない」と表示して送信欄を出すと、同意済みでも
        // 別のアドレスへ送れてしまうように見える。エラーと再読み込みだけを出す。
        if (!cancelled) setLoadError(err instanceof ApiRequestError ? err.message : L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token, reloadCount]);

  if (!token) return null;
  if (loadError) {
    return (
      <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4 text-sm">
        <h2 className="font-bold text-white">{L("保護者に知らせる")}</h2>
        <p className="text-red-400">{loadError}</p>
        <Button
          type="button"
          className="w-full"
          onClick={() => {
            setLoadError("");
            setGuardian(undefined);
            setReloadCount((n) => n + 1);
          }}
        >
          {L("再読み込み")}
        </Button>
      </section>
    );
  }
  if (guardian === undefined) return null;

  // 保護者が一度答えたあとは、前と同じアドレスにしか送れない。
  const emailLocked = Boolean(guardian && guardian.status !== "pending" && guardian.guardian_email);

  async function onSend(event: FormEvent) {
    event.preventDefault();
    if (!acquire()) return;
    setMessage("");
    setEmailError("");
    try {
      const next = await apiFetch<CoachingGuardian>("/v1/me/guardian-link", {
        method: "POST",
        token,
        body: JSON.stringify(emailLocked ? {} : { guardian_email: email.trim() }),
      });
      setGuardian(next);
      setEmail("");
      setMessage(
        next.status === "consented"
          ? L("{v0} にメールを送りました。届いたメールのリンク（発行から30日間有効）から、保護者がプランへの同意・お支払いや同意の取り消しをします。", { v0: next.guardian_email ?? L("保護者") })
          : L("{v0} にメールを送りました。届いたメールのリンクから、保護者が同意してお支払いをします。", { v0: next.guardian_email ?? L("保護者") }),
      );
    } catch (err) {
      if (err instanceof ApiRequestError && err.fields?.guardian_email) {
        setEmailError(err.fields.guardian_email);
      } else {
        setMessage(err instanceof ApiRequestError ? err.message : L("メールを送れませんでした"));
      }
    } finally {
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4 text-sm">
      <h2 className="font-bold text-white">{L("保護者に知らせる")}</h2>
      <p className="text-slate-200">
        {guardian ? guardianLabels[guardian.status] : L("まだ保護者にメールを送っていません")}
      </p>
      {guardian?.guardian_email ? <p className="text-slate-300">{L("送り先: {guardian_email}", { guardian_email: guardian.guardian_email })}</p> : null}
      {guardian && guardian.status !== "pending" && !guardian.guardian_email ? (
        <p className="text-xs text-slate-400">{L("送り先のメールアドレスが登録されていないため、ここからは送れません。お問い合わせください。")}</p>
      ) : (
        <form onSubmitCapture={validateLength} onSubmit={onSend} className="space-y-2">
          {guardian?.status === "consented" ? (
            <p className="text-slate-300">{L("同意済みでも、プランへの同意・お支払いや同意の取り消しに使うリンクを、同じメールアドレスへ送り直せます。リンクは発行から30日間有効です。")}</p>
          ) : null}
          {emailLocked ? (
            <p className="text-xs text-slate-400">{L("保護者が一度答えたあとは、送り先のアドレスは変えられません。変えたいときはお問い合わせください。")}</p>
          ) : (
            <>
              <p className="text-slate-300">{L("保護者のメールアドレスに、同意とお支払いのページのリンクを TrackTalk から送ります。自分のアドレスではなく、保護者のアドレスを入力してください。")}</p>
              <Input
                charLimit={254} type="email"
                autoComplete="off"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder={guardian?.guardian_email ?? "parent@example.com"}
                aria-label={L("保護者のメールアドレス")}
              />
              {emailError ? <p className="text-red-400">{emailError}</p> : null}
            </>
          )}
          <Button type="submit" className="w-full" disabled={pending || (!emailLocked && !email.trim())}>
            {guardian?.guardian_email ? L("保護者にメールを送り直す") : L("保護者にメールを送る")}
          </Button>
          {guardian ? <p className="text-xs text-slate-400">{L("送り直すと、前に送ったリンクは使えなくなります。メールは1日5回まで送れます。")}</p> : null}
        </form>
      )}
      {message ? <p className="text-slate-300">{message}</p> : null}
    </section>
  );
}
