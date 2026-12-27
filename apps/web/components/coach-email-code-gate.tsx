"use client";
import { validateLength } from "@/lib/validate-length";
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
import { useAuth } from "./auth-provider";
import { GateSignOutButton } from "./gate-sign-out-button";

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

// コードの送信の進み具合。送れたかどうか分からないうちに「送りました」と断定しない（M-7）。
// - sending: 送っている最中（自動の送信を済ませたログインで付け直したときは、結果が分からないので unknown）
// - sent: 送信できた
// - too_soon: 少し前に送ったコードがある（再送の間隔内）
// - failed: 送れなかった
type SendState = "sending" | "unknown" | "sent" | "too_soon" | "failed";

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
  // 自動の送信を済ませたログインで付け直したときは、前回の結果が分からない。
  const [sendState, setSendState] = useState<SendState>(() => (autoSent.has(sessionKey(token)) ? "unknown" : "sending"));
  // 照合は通ったが、プロフィールの読み直しがまだ済んでいない。同じコードを入れ直させない（M-8）。
  const [verified, setVerified] = useState(false);
  const { pending, acquire, release } = useActionLock();
  const started = useRef(false);
  const email = session?.user?.email?.trim() ? session.user.email.trim() : null;

  async function issue(manual: boolean) {
    setSendState("sending");
    try {
      const result = await apiFetch<IssueResult>("/v1/me/coach-email-code", { method: "POST", token });
      if (result?.status === "already_verified") {
        setVerified(true);
        await refreshProfile();
        return;
      }
      setSendState("sent");
      if (manual) setNotice(L("新しいコードを送りました。"));
    } catch (err) {
      // 「60秒待って」は、少し前に送ったコードがあるとき。そのコードを入れてもらう。
      if (err instanceof ApiRequestError && err.code === "code_resend_too_soon") {
        setSendState("too_soon");
        if (manual) setError(err.message);
        return;
      }
      setSendState("failed");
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

  async function reload() {
    if (!acquire()) return;
    try {
      await refreshProfile();
      router.refresh();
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
      // 読み直しに失敗してこの画面が残っても、コードの入れ直しではなく読み直しを案内する。
      setVerified(true);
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

  if (verified) {
    return (
      <div className="mx-auto max-w-md space-y-4" data-testid="coach-email-code-verified-reload">
        <h1 className="flex items-center gap-2 text-2xl font-bold">
          <Mail className="size-6 text-blue-300" aria-hidden />{L("ログイン確認コード")}</h1>
        <p className="text-sm text-emerald-300">{L("確認できました。画面を読み直しています。")}</p>
        <p className="text-sm text-slate-300">{L("この画面のままのときは、下のボタンでもう一度読み込んでください。コードの入れ直しは要りません。")}</p>
        <Button type="button" className="w-full" onClick={reload} disabled={pending}>{L("もう一度読み込む")}</Button>
        <GateSignOutButton />
      </div>
    );
  }

  const destination = email ?? L("登録メールアドレス");
  const sendMessage = {
    sending: L("{v0} に確認コードを送っています。少し待ってから、届いた6桁のコードを入力してください。", { v0: destination }),
    unknown: L("{v0} に届いている6桁の確認コードを入力してください。届いていないときは「コードを再送する」を押してください。", { v0: destination }),
    sent: L("{v0} に6桁の確認コードを送りました。コードを入力してください。（有効期限は10分です）", { v0: destination }),
    too_soon: L("少し前に送った確認コードがあります。{v0} に届いたコードを入力してください。届いていない場合は、少し待ってから再送してください。", { v0: destination }),
    failed: L("確認コードを送れませんでした。「コードを再送する」からもう一度送ってください。"),
  }[sendState];

  return (
    <div className="mx-auto max-w-md space-y-4" data-testid="coach-email-code-gate">
      <h1 className="flex items-center gap-2 text-2xl font-bold">
        <Mail className="size-6 text-blue-300" aria-hidden />{L("ログイン確認コード")}</h1>
      <p className="text-sm text-slate-300" aria-live="polite">{sendMessage}</p>
      <form onSubmitCapture={validateLength} method="post" onSubmit={verify} className="space-y-3">
        <Input
          inputMode="numeric"
          autoComplete="one-time-code"
          placeholder="123456"
          charLimit={10} hideCounter
          value={code}
          onChange={(e) => setCode(e.target.value)}
          aria-label={L("ログイン確認コード")}
          autoFocus
        />
        {error ? <p className="text-sm text-red-400" role="alert">{error}</p> : null}
        {notice ? <p className="text-sm text-emerald-300">{notice}</p> : null}
        <Button type="submit" className="w-full" disabled={pending}>{L("確認する")}</Button>
      </form>
      <Button type="button" variant="secondary" className="w-full" onClick={resend} disabled={pending || sendState === "sending"}>{L("コードを再送する")}</Button>
      <p className="text-sm text-slate-300">{L("メールが届かないときは、迷惑メールフォルダを確認してください。それでも届かない場合は")}<Link href="/contact" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("お問い合わせ")}</Link>{L("から運営に連絡してください。")}</p>
      <GateSignOutButton />
    </div>
  );
}
