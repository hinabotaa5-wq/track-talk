"use client";
import { L } from "@/lib/i18n";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Mail } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ApiRequestError, apiFetch } from "@/lib/api";
import { coachEmailGateState, isCoachEmailCode, normalizeCoachEmailCode } from "@/lib/coach-email-code";
import { useActionLock } from "@/lib/use-action-lock";
import { signOutOnThisDevice } from "@/lib/sign-out";
import { gateLoginPath } from "@/lib/safe-next";
import { authUnavailableMessage } from "@/lib/auth-errors";
import { useAuth } from "./auth-provider";

// 自動の送信を済ませたログイン（JWT の session_id。無ければトークン）。部品を付け直しても、同じログインでは二度送らない。
const autoSent = new Set<string>();

function sessionKey(token: string): string {
  try {
    const payload = JSON.parse(atob(token.split(".")[1].replace(/-/g, "+").replace(/_/g, "/"))) as { session_id?: unknown };
    if (typeof payload.session_id === "string" && payload.session_id) return payload.session_id;
  } catch {
    // 読めないトークンは、トークンそのものを鍵にする。
  }
  return token;
}

// テストで、自動の送信の記録を消す。
export function resetCoachEmailCodeAutoSendForTest() {
  autoSent.clear();
}

type IssueResult = { status?: string; expires_in_seconds?: number; resend_after_seconds?: number };

// 承認済みのコーチには、ログインのたびに登録メールへ送る確認コードを求める（本体 #1505）。
// AccountMfaGate の内側に置くので、認証アプリを設定したコーチは、先に認証アプリのコード、そのあとでこの確認になる。
export function CoachEmailCodeGate({ children }: { children: ReactNode }) {
  const { profile, token } = useAuth();
  const pathname = usePathname();
  const state = coachEmailGateState({ pathname, verificationRequired: token ? profile?.coach_email_verification_required : false });
  if (state === "verify" && token) return <CoachEmailCodeVerify token={token} />;
  return children;
}

function CoachEmailCodeVerify({ token }: { token: string }) {
  const router = useRouter();
  const { refreshProfile, session } = useAuth();
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const { pending, acquire, release } = useActionLock();
  const started = useRef(false);

  async function issue(manual: boolean) {
    try {
      const result = await apiFetch<IssueResult>("/v1/me/coach-email-code", { method: "POST", token });
      if (result?.status === "already_verified") {
        await refreshProfile();
        return;
      }
      if (manual) setNotice(L("新しいコードを送りました。"));
    } catch (err) {
      // 自動の送信で「60秒待って」と返るのは、少し前に送ったコードがあるとき。そのコードを入れてもらう。
      if (!manual && err instanceof ApiRequestError && err.code === "code_resend_too_soon") return;
      setError(err instanceof ApiRequestError ? err.message : L("送信できませんでした。もう一度お試しください。"));
    }
  }

  useEffect(() => {
    if (started.current) return;
    started.current = true;
    const key = sessionKey(token);
    if (autoSent.has(key)) return;
    autoSent.add(key);
    // 送信の結果（await の後）で表示を変えるだけで、同期の setState ではない。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void issue(false);
    // 最初の表示の1回だけ送る。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [token]);

  async function resend() {
    if (!acquire()) return;
    setError("");
    setNotice("");
    try {
      await issue(true);
    } finally {
      release();
    }
  }

  async function verify(e: React.FormEvent) {
    e.preventDefault();
    setNotice("");
    if (!isCoachEmailCode(code)) {
      setError(L("メールに届いた6桁の数字を入れてください。"));
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      await apiFetch<void>("/v1/me/coach-email-code/verify", {
        method: "POST",
        token,
        body: JSON.stringify({ code: normalizeCoachEmailCode(code) }),
      });
      // 確認が済むと /v1/me の coach_email_verification_required が false になり、この画面が外れる。
      await refreshProfile();
      router.refresh();
    } catch (err) {
      setCode("");
      if (err instanceof ApiRequestError && err.code === "code_not_requested") {
        setError(L("まず「コードを再送する」からコードを受け取ってください。"));
      } else {
        setError(err instanceof ApiRequestError ? err.message : L("確認に失敗しました。もう一度試してください。"));
      }
    } finally {
      release();
    }
  }

  async function signOut() {
    const { createClient } = await import("@/lib/supabase");
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!session) {
      setError(L("ログインの有効期限が切れました。もう一度ログインしてください。"));
      return;
    }
    if (!acquire()) return;
    try {
      await signOutOnThisDevice(session.user.id, async () => {
        const { error } = await supabase.auth.signOut({ scope: "local" });
        if (error && (await supabase.auth.getSession()).data.session) throw error;
      });
      router.replace(gateLoginPath(window.location));
    } catch {
      setError(L("ログアウトできませんでした。もう一度お試しください。"));
    } finally {
      release();
    }
  }

  return (
    <div className="mx-auto max-w-md space-y-4" data-testid="coach-email-code-gate">
      <h1 className="flex items-center gap-2 text-2xl font-bold">
        <Mail className="size-6 text-blue-300" aria-hidden />{L("ログイン確認コード")}</h1>
      <p className="text-sm text-slate-300">{L("登録メールアドレスに6桁の確認コードを送りました。コードを入力してください。（有効期限は10分です）")}</p>
      <form method="post" onSubmit={verify} className="space-y-3">
        <Input
          inputMode="numeric"
          autoComplete="one-time-code"
          placeholder="123456"
          maxLength={10}
          value={code}
          onChange={(e) => setCode(e.target.value)}
          aria-label={L("ログイン確認コード")}
          autoFocus
        />
        {error ? <p className="text-sm text-red-400" role="alert">{error}</p> : null}
        {notice ? <p className="text-sm text-emerald-300">{notice}</p> : null}
        <Button type="submit" className="w-full" disabled={pending}>{L("確認する")}</Button>
      </form>
      <Button type="button" variant="secondary" className="w-full" onClick={resend} disabled={pending}>{L("コードを再送する")}</Button>
      <p className="text-sm text-slate-300">{L("メールが届かないときは、迷惑メールフォルダを確認してください。それでも届かない場合は")}<Link href="/contact" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("お問い合わせ")}</Link>{L("から運営に連絡してください。")}</p>
      <button type="button" onClick={signOut} className="text-sm text-slate-400 underline transition active:scale-[0.98]">{L("ログアウトする")}</button>
    </div>
  );
}
