"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { createClient, type SupabaseClient } from "@supabase/supabase-js";
import { MfaEnrollSteps } from "@/components/mfa-enroll-steps";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { normalizeTotpCode } from "@/lib/account-security";
import { useActionLock } from "@/lib/use-action-lock";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";

const api = process.env.NEXT_PUBLIC_IDENTITY_API_URL;
const issuer = process.env.NEXT_PUBLIC_IDENTITY_AUTH_URL;
const key = process.env.NEXT_PUBLIC_IDENTITY_AUTH_PUBLIC_KEY;

export async function identityFetch<T>(path: string, token: string, method = "GET", body?: object): Promise<T> {
  if (!api) throw new Error(L("専用画面は準備中です"));
  const res = await fetch(new URL(path, api), {
    method, headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: body && JSON.stringify(body), cache: "no-store", credentials: "omit", redirect: "error",
  });
  if (!res.ok) {
    if (res.status === 401) throw new Error(L("専用画面にログインし直してください"));
    if (res.status === 403) throw new Error(L("この操作を行う権限がありません"));
    if (res.status === 404) throw new Error(L("対象の登録情報が見つかりません"));
    if (res.status === 409 || res.status === 422) throw new Error(L("入力内容と公開条件を確かめてください"));
    throw new Error(L("専用画面に接続できません。時間をおいてもう一度お試しください"));
  }
  return res.status === 204 ? undefined as T : await res.json() as T;
}

// 専用セッションの保存先。同一タブ内での再読み込み・画面遷移で復元するためのもので、
// localStorage・Cookie・URL・ログには置かない。別タブでは再認証になる。
// 本体アプリの保存キーと衝突しない専用の名前にする。
const TAB_SESSION_KEY = "tt-identity-tab-session";

// sessionStorage を裏付けにした Supabase 用の保存アダプタ。SSR 時は保存なし。
function tabSessionStorage() {
  if (typeof window === "undefined") return null;
  try {
    const backing = window.sessionStorage;
    return {
      getItem: (key: string) => backing.getItem(key),
      setItem: (key: string, value: string) => backing.setItem(key, value),
      removeItem: (key: string) => backing.removeItem(key),
    };
  } catch {
    return null;
  }
}

export function IdentitySession({ children }: { children: (token: string) => ReactNode }) {
  const [client] = useState<SupabaseClient | null>(() => {
    if (!api || !issuer || !key) return null;
    try {
      const vaultAPI = new URL(api);
      const vaultIssuer = new URL(issuer);
      const mainAPI = new URL(process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:8080");
      const mainIssuer = process.env.NEXT_PUBLIC_SUPABASE_URL;
      if (vaultAPI.protocol !== "https:" || vaultIssuer.protocol !== "https:" ||
          vaultAPI.origin === mainAPI.origin || (mainIssuer && vaultIssuer.origin === new URL(mainIssuer).origin)) return null;
      const storage = tabSessionStorage();
      if (!storage) return createClient(issuer, key, { auth: { persistSession: false, autoRefreshToken: false, detectSessionInUrl: false } });
      return createClient(issuer, key, {
        auth: { persistSession: true, autoRefreshToken: true, detectSessionInUrl: false, storageKey: TAB_SESSION_KEY, storage },
      });
    } catch {
      return null;
    }
  });
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [factor, setFactor] = useState<{ id: string; setupKey?: string; qrCode?: string }>();
  const [code, setCode] = useState("");
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [restored, setRestored] = useState(false);
  const { pending, acquire, release } = useActionLock();

  // 起動時の復元と認証状態の購読。aal2 の保存だけを復元し、aal1・期限切れ・無効な
  // 保存は消してログインフォームへ倒す。金庫 API 側の aal2・セッション有効性検査は変わらない。
  useEffect(() => {
    if (!client) return;
    const authClient = client;
    let active = true;
    async function clearSaved() {
      try {
        await authClient.auth.signOut({ scope: "local" });
      } catch {
        // 端末の保存の削除を優先し、通信失敗は無視する。
      }
      try {
        window.sessionStorage.removeItem(TAB_SESSION_KEY);
      } catch {
        // 保存自体が無いか使えない場合は何もしない。
      }
    }
    (async () => {
      try {
        const { data, error: sessionError } = await authClient.auth.getSession();
        if (!active) return;
        if (sessionError || !data.session?.access_token) {
          // 期限切れ・無効な保存は消してログインフォームへ。
          if (sessionError) await clearSaved();
          return;
        }
        const { data: aal, error: aalError } = await authClient.auth.mfa.getAuthenticatorAssuranceLevel();
        if (!active) return;
        if (!aalError && aal?.currentLevel === "aal2") {
          setToken(data.session.access_token);
        } else {
          await clearSaved();
        }
      } catch {
        await clearSaved();
      } finally {
        if (active) setRestored(true);
      }
    })();
    const { data: listener } = authClient.auth.onAuthStateChange((event, session) => {
      if (!active) return;
      if (event === "TOKEN_REFRESHED" && session?.access_token) setToken(session.access_token);
      else if (event === "SIGNED_OUT") {
        setToken("");
        setFactor(undefined);
        setError("");
      }
    });
    return () => {
      active = false;
      listener?.subscription.unsubscribe();
    };
  }, [client]);

  async function login(event: FormEvent) {
    event.preventDefault();
    if (!client || !acquire()) return;
    setError("");
    try {
      const login = await client.auth.signInWithPassword({ email, password });
      if (login.error) throw login.error;
      const factors = await client.auth.mfa.listFactors();
      if (factors.error) throw factors.error;
      const totp = factors.data.totp[0];
      if (totp) {
        setFactor({ id: totp.id });
        return;
      }
      const enrollment = await client.auth.mfa.enroll({ factorType: "totp", friendlyName: `TrackTalk ${crypto.randomUUID().slice(0, 8)}` });
      if (enrollment.error) throw enrollment.error;
      setFactor({ id: enrollment.data.id, setupKey: enrollment.data.totp.secret, qrCode: enrollment.data.totp.qr_code || undefined });
    } catch {
      setError(L("専用アカウントでログインできませんでした"));
    } finally {
      setPassword("");
      release();
    }
  }

  async function verify(event: FormEvent) {
    event.preventDefault();
    if (!client || !factor || !acquire()) return;
    setError("");
    try {
      const verified = await client.auth.mfa.challengeAndVerify({ factorId: factor.id, code: normalizeTotpCode(code) });
      if (verified.error) throw verified.error;
      setToken(verified.data.access_token);
      setFactor(undefined);
    } catch {
      setError(L("認証アプリのコードを確かめてください"));
    } finally {
      setCode("");
      release();
    }
  }

  function signOut() {
    setToken("");
    setFactor(undefined);
    setError("");
    void (async () => {
      try {
        await client?.auth.signOut({ scope: "local" });
      } catch {
        // 端末の保存の削除を優先し、通信失敗は無視する。
      }
      try {
        window.sessionStorage.removeItem(TAB_SESSION_KEY);
      } catch {
        // 保存自体が無いか使えない場合は何もしない。
      }
    })();
  }

  if (!client) return <p>{L("身元情報の専用画面は準備中です。")}</p>;
  // 復元が終わるまで何も出さない。保存済みのはずの利用者にログインフォームを一瞬見せない。
  if (!restored) return null;
  if (token) return <>{children(token)}<Button type="button" variant="secondary" onClick={signOut}>{L("専用画面からログアウト")}</Button></>;
  if (factor) {
    // 登録時は既存の MfaEnrollSteps（自前の form を返す）へ置き換える。入れ子 form にしない。
    // エラーメッセージと「最初に戻る」は form の外側に残す。qr が無い応答では従来表示に倒す。
    if (factor.setupKey && factor.qrCode) return (
      <div className="space-y-2">
        <MfaEnrollSteps qr={factor.qrCode} secret={factor.setupKey} code={code} onCode={setCode} pending={pending} onSubmit={verify} />
        <Button type="button" variant="secondary" onClick={signOut}>{L("最初に戻る")}</Button>
        {error && <p role="alert">{error}</p>}
      </div>
    );
    return (
      <form onSubmitCapture={validateLength} method="post" className="space-y-2" onSubmit={verify}>
        {factor.setupKey && <p>{L("認証アプリに次の設定キーを登録してください。")}<code className="block break-all">{factor.setupKey}</code></p>}
        <label className="block">{L("認証アプリのコード")}<Input charLimit={8} hideCounter autoComplete="one-time-code" inputMode="numeric" value={code} onChange={(e) => setCode(e.target.value)} required /></label>
        <Button disabled={pending}>{L("認証する")}</Button>
        <Button type="button" variant="secondary" onClick={signOut}>{L("最初に戻る")}</Button>
        {error && <p role="alert">{error}</p>}
      </form>
    );
  }
  return (
    <form onSubmitCapture={validateLength} method="post" className="space-y-2" onSubmit={login}>
      <p>{L("運営から案内された身元情報専用アカウントでログインしてください。")}</p>
      <label className="block">{L("メールアドレス")}<Input charLimit={254} type="email" autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} required /></label>
      <label className="block">{L("パスワード")}<Input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required /></label>
      <Button disabled={pending}>{L("専用画面にログイン")}</Button>
      {error && <p role="alert">{error}</p>}
    </form>
  );
}
