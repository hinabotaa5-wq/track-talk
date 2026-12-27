"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, useState, type ReactNode } from "react";
import { ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { isAccountGateOpenPath, isTotpCode, mfaErrorMessage, mfaGateState, normalizeTotpCode, type AssuranceLevel } from "@/lib/account-security";
import { useActionLock } from "@/lib/use-action-lock";
import { authUnavailableMessage } from "@/lib/auth-errors";
import { useAuth } from "./auth-provider";
import { GateSignOutButton } from "./gate-sign-out-button";

type Levels = { current: AssuranceLevel; next: AssuranceLevel; token: string };

// 二段階認証を設定した人には、ログインのたびに認証アプリのコードを求める(パスワードでも Google でも)。
// 管理者で未設定の人には、管理の画面を開く前に設定を求める(API も拒む)。
export function AccountMfaGate({ children }: { children: ReactNode }) {
  const { session, profile } = useAuth();
  const pathname = usePathname();
  const [levels, setLevels] = useState<Levels | null>(null);
  // 取得に失敗したトークン。失敗を「確認は要らない」と読み替えて素通ししない（M-4）。
  const [failedToken, setFailedToken] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);
  const token = session?.access_token ?? null;

  useEffect(() => {
    if (!token) return;
    let active = true;
    // 認証 SDK は AuthProvider と同じく後から読む(最初の表示を重くしない)。
    void import("@/lib/supabase")
      .then(async ({ createClient }) => {
        const supabase = createClient();
        if (!supabase) throw new Error("supabase client unavailable");
        const result = await supabase.auth.mfa.getAuthenticatorAssuranceLevel();
        if (result.error || !result.data) throw result.error ?? new Error("assurance level unavailable");
        return result.data;
      })
      .then((data) => {
        if (!active) return;
        setLevels({ current: data.currentLevel, next: data.nextLevel, token });
        setFailedToken((failed) => (failed === token ? null : failed));
      })
      .catch(() => {
        if (active) setFailedToken(token);
      });
    return () => {
      active = false;
    };
  }, [token, attempt]);

  if (!token || isAccountGateOpenPath(pathname)) return children;
  // 前のログインの結果は使わない。
  const known = levels?.token === token ? levels : null;
  if (!known) {
    // 取得中は従来どおり中身を出す(API 側でも止める)。取得に失敗したら素通しせず、再試行を出す。
    if (failedToken === token) return <MfaGateLoadError key={attempt} onRetry={() => setAttempt((n) => n + 1)} />;
    return children;
  }
  const state = mfaGateState({ pathname, currentLevel: known.current, nextLevel: known.next, mfaRequired: profile?.mfa_required });
  if (state === "verify") return <MfaVerify onVerified={() => setAttempt((n) => n + 1)} />;
  if (state === "setup") return <MfaSetupRequired pathname={pathname} />;
  return children;
}

// 二段階認証が要るかどうかを確かめられなかったとき。分からないまま開けず、取り直しを案内する。
function MfaGateLoadError({ onRetry }: { onRetry: () => void }) {
  const [retrying, setRetrying] = useState(false);
  return (
    <div className="mx-auto max-w-md space-y-4" data-testid="mfa-gate-load-error">
      <h1 className="flex items-center gap-2 text-2xl font-bold">
        <ShieldCheck className="size-6 text-blue-300" aria-hidden />{L("二段階認証")}</h1>
      <p role="alert" className="text-sm text-red-400">{L("二段階認証の確認に必要な情報を読み込めませんでした。通信を確認して、もう一度試してください。")}</p>
      <Button type="button" className="w-full" disabled={retrying} onClick={() => { setRetrying(true); onRetry(); }}>{L("再試行")}</Button>
      <GateSignOutButton />
    </div>
  );
}

function MfaVerify({ onVerified }: { onVerified: () => void }) {
  const router = useRouter();
  const { refreshProfile } = useAuth();
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  // 照合は通ったが、画面側の読み直しがまだ済んでいない。同じコードを入れ直させない（M-8）。
  const [verified, setVerified] = useState(false);
  const { pending, acquire, release } = useActionLock();

  async function reload() {
    if (!acquire()) return;
    try {
      onVerified();
      await refreshProfile();
      router.refresh();
    } finally {
      release();
    }
  }

  async function verify(e: React.FormEvent) {
    e.preventDefault();
    if (!isTotpCode(code)) {
      setError(L("認証アプリに出ている6桁の数字を入れてください。"));
      return;
    }
    const { createClient } = await import("@/lib/supabase");
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      const { data: factors, error: listError } = await supabase.auth.mfa.listFactors();
      const factor = factors?.totp[0];
      if (listError || !factor) {
        setError(mfaErrorMessage(listError ?? { code: "mfa_factor_not_found" }));
        return;
      }
      const { error: verifyError } = await supabase.auth.mfa.challengeAndVerify({ factorId: factor.id, code: normalizeTotpCode(code) });
      if (verifyError) {
        // 間違えても、新しいコードを入れ直せば何度でも試せる(回数の制限は Supabase 側)。
        setCode("");
        setError(mfaErrorMessage(verifyError));
        return;
      }
      // 確認が済むとセッションが aal2 に変わり、onAuthStateChange でこの画面も外れる。
      // 読み直しに失敗してこの画面が残っても、コードの入れ直しではなく読み直しを案内する。
      setVerified(true);
      onVerified();
      await refreshProfile();
      router.refresh();
    } catch {
      setError(L("確認に失敗しました。もう一度試してください。"));
    } finally {
      release();
    }
  }

  if (verified) {
    return (
      <div className="mx-auto max-w-md space-y-4" data-testid="mfa-verified-reload">
        <h1 className="flex items-center gap-2 text-2xl font-bold">
          <ShieldCheck className="size-6 text-blue-300" aria-hidden />{L("二段階認証")}</h1>
        <p className="text-sm text-emerald-300">{L("確認できました。画面を読み直しています。")}</p>
        <p className="text-sm text-slate-300">{L("この画面のままのときは、下のボタンでもう一度読み込んでください。コードの入れ直しは要りません。")}</p>
        <Button type="button" className="w-full" onClick={reload} disabled={pending}>{L("もう一度読み込む")}</Button>
        <GateSignOutButton />
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="flex items-center gap-2 text-2xl font-bold">
        <ShieldCheck className="size-6 text-blue-300" aria-hidden />{L("二段階認証")}</h1>
      <p className="text-sm text-slate-300">{L("認証アプリに出ている6桁のコードを入れてください。")}</p>
      <form onSubmitCapture={validateLength} method="post" onSubmit={verify} className="space-y-3">
        <Input
          inputMode="numeric"
          autoComplete="one-time-code"
          placeholder="123456"
          aria-label={L("認証コード（6桁）")}
          aria-invalid={error ? true : undefined}
          charLimit={8} hideCounter
          value={code}
          onChange={(e) => setCode(e.target.value)}
          autoFocus
        />
        {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
        <Button type="submit" className="w-full" disabled={pending}>{L("確認する")}</Button>
      </form>
      <p className="text-sm text-slate-300">{L("認証アプリを使えなくなったときは、")}<Link href="/contact" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("お問い合わせ")}</Link>{L("から運営に連絡してください。")}</p>
      <GateSignOutButton />
    </div>
  );
}

function MfaSetupRequired({ pathname }: { pathname: string }) {
  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="flex items-center gap-2 text-2xl font-bold">
        <ShieldCheck className="size-6 text-blue-300" aria-hidden />{L("二段階認証の設定が必要です")}</h1>
      <p className="text-sm text-slate-300">{L("管理者の画面は、アカウントの乗っ取りを防ぐため、二段階認証を設定してから使えます。認証アプリ(Google Authenticator など)を用意して、設定してください。")}</p>
      <Link
        href={`/me/security?next=${encodeURIComponent(pathname)}`}
        className="flex min-h-11 w-full items-center justify-center rounded-md bg-blue-600 px-4 text-sm font-semibold text-pure-white transition active:scale-[0.98]"
      >{L("二段階認証を設定する")}</Link>
    </div>
  );
}
