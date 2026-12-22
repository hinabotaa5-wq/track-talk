"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { useConfirm } from "@/components/confirm-dialog";
import { MfaEnrollSteps } from "@/components/mfa-enroll-steps";
import { Button } from "@/components/ui/button";
import { isTotpCode, mfaErrorMessage, normalizeTotpCode } from "@/lib/account-security";
import { authUnavailableMessage, genericAuthErrorMessage } from "@/lib/auth-errors";
import { safeNextPath } from "@/lib/safe-next";
import { createClient } from "@/lib/supabase";
import { useActionLock } from "@/lib/use-action-lock";
import { useRouter } from "next/navigation";
import { useCallback, useEffect, useRef, useState } from "react";

type Factor = { id: string; friendly_name?: string; created_at: string };
type Enrolling = { userId: string; factorId: string; qr: string; secret: string };

// マイページの「二段階認証」。認証アプリ(TOTP)を登録・解除する。
export default function SecurityPage() {
  const { session, loading, profile, refreshProfile } = useAuth();
  const router = useRouter();
  const confirm = useConfirm();
  // 読み込んだ設定はアカウントごとに持つ。前のアカウントの古い状態を出さないため（M-15）。
  const [loaded, setLoaded] = useState<{ userId: string; factors: Factor[] } | null>(null);
  // 読み込みの失敗は、操作（設定・解除）の失敗とは分けて持つ。失敗しても読み込み中のままにしない。
  const [loadError, setLoadError] = useState<{ userId: string; message: string } | null>(null);
  const [loadPending, setLoadPending] = useState(false);
  const [enrollingState, setEnrolling] = useState<Enrolling | null>(null);
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (!loading && !session) router.replace("/login?next=/me/security");
  }, [loading, session, router]);

  const userId = session?.user.id;
  const factors = loaded && loaded.userId === userId ? loaded.factors : null;
  const currentLoadError = loadError && loadError.userId === userId ? loadError.message : "";
  const enrolling = enrollingState && enrollingState.userId === userId ? enrollingState : null;

  // 読み込みが重なったら、最後に始めたものの結果だけを使う。
  // 失敗は操作の失敗（error）と分け、読み込み失敗として再試行と一緒に出す（M-15）。
  // 文面は失敗の種類で分ける：設定が無い環境／例外（通信など）／MFA のエラー。
  const loadSeq = useRef(0);
  const load = useCallback(async (forUserId: string) => {
    const seq = ++loadSeq.current;
    setLoadPending(true);
    try {
      const supabase = createClient();
      if (!supabase) {
        if (seq === loadSeq.current) setLoadError({ userId: forUserId, message: authUnavailableMessage() });
        return;
      }
      let data: Awaited<ReturnType<typeof supabase.auth.mfa.listFactors>>["data"];
      let err: Awaited<ReturnType<typeof supabase.auth.mfa.listFactors>>["error"];
      try {
        ({ data, error: err } = await supabase.auth.mfa.listFactors());
      } catch {
        if (seq === loadSeq.current) setLoadError({ userId: forUserId, message: genericAuthErrorMessage() });
        return;
      }
      if (seq !== loadSeq.current) return;
      if (err || !data) {
        // 失敗しても前回読み込めた分は消さない（表示が古いことは画面で伝える）。
        setLoadError({ userId: forUserId, message: mfaErrorMessage(err ?? {}) });
        return;
      }
      setLoaded({ userId: forUserId, factors: data.totp });
      setLoadError((prev) => (prev?.userId === forUserId ? null : prev));
    } finally {
      if (seq === loadSeq.current) setLoadPending(false);
    }
  }, []);

  useEffect(() => {
    if (!userId) return;
    // 読み込みの結果（await の後）で表示を変えるだけで、同期の setState ではない。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load(userId);
  }, [userId, load]);

  async function startEnroll() {
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    setMessage("");
    try {
      // 途中でやめた登録(確認前の設定)は消さずに残す。消すと「二段階認証を解除しました」のメールが飛ぶ。
      // 名前は設定ごとに変える(同じ名前だと作れない)。
      const enroll = () => supabase.auth.mfa.enroll({ factorType: "totp", friendlyName: `TrackTalk ${crypto.randomUUID().slice(0, 8)}` });
      let { data, error: err } = await enroll();
      if (err?.code === "too_many_enrolled_mfa_factors") {
        // 途中でやめた登録がたまって上限に達したときだけ、確認前のものを片づけてやり直す。
        const { data: all } = await supabase.auth.mfa.listFactors();
        let removed = 0;
        for (const f of all?.all ?? []) {
          if (f.status === "unverified") {
            const { error: removeError } = await supabase.auth.mfa.unenroll({ factorId: f.id });
            if (!removeError) removed++;
          }
        }
        if (removed > 0) {
          // 片づけでも「解除しました」のメールが飛ぶことがある。設定済みの解除ではないと伝える。
          setMessage(L("設定途中の登録を片づけたため、「二段階認証を解除しました」というメールが届くことがあります。設定済みの二段階認証を解除したものではありません。"));
        }
        ({ data, error: err } = await enroll());
      }
      if (err || !data) {
        setError(mfaErrorMessage(err ?? {}));
        return;
      }
      setEnrolling({ userId: session?.user.id ?? "", factorId: data.id, qr: data.totp.qr_code, secret: data.totp.secret });
      setCode("");
    } catch {
      setError(genericAuthErrorMessage());
    } finally {
      release();
    }
  }

  async function finishEnroll(e: React.FormEvent) {
    e.preventDefault();
    if (!enrolling) return;
    if (!isTotpCode(code)) {
      setError(L("認証アプリに出ている6桁の数字を入れてください。"));
      return;
    }
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      const { error: err } = await supabase.auth.mfa.challengeAndVerify({ factorId: enrolling.factorId, code: normalizeTotpCode(code) });
      if (err) {
        setCode("");
        setError(mfaErrorMessage(err));
        return;
      }
      setEnrolling(null);
      setMessage(L("二段階認証を設定しました。次からログインのときに、認証アプリのコードも入れます。"));
      if (userId) await load(userId);
      await refreshProfile();
      const next = new URLSearchParams(window.location.search).get("next");
      if (next) router.replace(safeNextPath(next));
    } catch {
      setError(genericAuthErrorMessage());
    } finally {
      release();
    }
  }

  async function remove(factor: Factor) {
    const ok = await confirm({
      title: L("二段階認証を解除しますか？"),
      body: L("解除すると、パスワードや Google でのログインだけで入れるようになります。管理者は、設定し直すまで管理の画面と操作が使えなくなります。"),
      confirmLabel: L("解除する"),
    });
    if (!ok) return;
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    setMessage("");
    try {
      const { error: err } = await supabase.auth.mfa.unenroll({ factorId: factor.id });
      if (err) {
        setError(mfaErrorMessage(err));
        return;
      }
      // 解除しても手元のセッションは aal2 のままなので、取り直して段階を下げる。
      await supabase.auth.refreshSession();
      setMessage(L("二段階認証を解除しました。"));
      if (userId) await load(userId);
    } catch {
      setError(genericAuthErrorMessage());
    } finally {
      release();
    }
  }

  if (loading || !session) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{L("二段階認証")}</h1>
      <p className="text-sm text-slate-300">{L("ログインのときに、パスワードや Google でのログインに加えて、認証アプリ(Google Authenticator・Microsoft Authenticator など)の6桁のコードを入れます。パスワードが漏れても、他人にログインされにくくなります。")}</p>
      {profile?.coach_email_login_code ? (
        <p className="text-sm text-slate-300">{L("コーチは、ログインのたびに登録メールアドレスへ送られる確認コードの入力が必要です。認証アプリの二段階認証は任意のままです（設定した場合は両方が必要です）。")}</p>
      ) : null}
      {profile?.mfa_required ? (
        <p className="rounded-md border border-amber-300/40 bg-amber-400/10 p-3 text-sm text-amber-100">{L("管理の画面と操作は、二段階認証を設定してから使えます。")}</p>
      ) : null}
      <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
        {currentLoadError ? (
          <div className="space-y-2" data-testid="security-load-error">
            <p role="alert" className="text-sm text-red-400">{factors === null
              ? L("二段階認証の設定を読み込めませんでした。{v0}", { v0: currentLoadError })
              : L("最新の状態を読み込めませんでした。表示は前回読み込めたものです。{v0}", { v0: currentLoadError })}</p>
            <Button type="button" variant="secondary" className="w-full" disabled={loadPending} onClick={() => { if (userId) void load(userId); }}>{L("再試行")}</Button>
          </div>
        ) : null}
        {factors === null ? (
          currentLoadError ? null : <PageLoading label={L("読み込み中...")} />
        ) : factors.length > 0 ? (
          <>
            <p className="text-sm font-semibold text-emerald-300">{L("二段階認証は設定済みです")}</p>
            {factors.map((f) => (
              <div key={f.id} className="flex items-center justify-between gap-3">
                <span className="text-sm text-slate-200">{f.friendly_name || L("認証アプリ")}</span>
                <Button type="button" variant="secondary" onClick={() => remove(f)} disabled={pending}>{L("解除する")}</Button>
              </div>
            ))}
          </>
        ) : enrolling ? (
          <MfaEnrollSteps qr={enrolling.qr} secret={enrolling.secret} code={code} onCode={setCode} pending={pending} onSubmit={finishEnroll} />
        ) : (
          <>
            <p className="text-sm text-slate-300">{L("まだ設定していません。")}</p>
            <Button type="button" className="w-full" onClick={startEnroll} disabled={pending}>{L("設定を始める")}</Button>
          </>
        )}
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        {message ? <p className="text-sm text-emerald-300">{message}</p> : null}
      </section>
    </div>
  );
}
