"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { passwordAuthError, updatePassword } from "@/lib/password-auth-api";
import { authUnavailableMessage } from "@/lib/auth-errors";
import { createClient } from "@/lib/supabase";
import { useActionLock } from "@/lib/use-action-lock";
import { checkPwnedPassword, pwnedCheckUnavailableMessage, pwnedPasswordMessage } from "@/lib/pwned-password";
import { RevokeOthersNotice } from "@/components/revoke-others-notice";
import { isRecentRecoverySession } from "@/lib/password-recovery";
import { revokeOtherSessions } from "@/lib/revoke-other-sessions";
import { newPasswordSchema } from "@/lib/validators";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { GateSignOutButton } from "@/components/gate-sign-out-button";
import { LeaveGuardArea, useLeaveGuard } from "@/components/leave-guard";
import Link from "next/link";
import { useEffect, useState } from "react";
import type { z } from "zod";

// リセット用メールのリンクから開く画面。リンクの code でログインした状態になるので、新しいパスワードを設定する。
// ふつうのログインのまま開いても設定させない(いまのパスワードの確認なしに変えられてしまうため)。ログイン中の変更はマイページで行う。
export default function UpdatePasswordPage() {
  // Supabase の設定がない環境では、リンクを確かめられない。
  const [ready, setReady] = useState<"checking" | "ok" | "expired">(() =>
    process.env.NEXT_PUBLIC_SUPABASE_URL && process.env.NEXT_PUBLIC_SUPABASE_ANON_KEY ? "checking" : "expired",
  );
  const [message, setMessage] = useState("");
  const [done, setDone] = useState(false);
  const [revokeFailed, setRevokeFailed] = useState(false);
  const { pending, acquire, release } = useActionLock();
  const { confirmLeave } = useLeaveGuard();
  const form = useForm<z.infer<typeof newPasswordSchema>>({
    resolver: zodResolver(newPasswordSchema),
    defaultValues: { password: "", confirm: "" },
  });

  useEffect(() => {
    const supabase = createClient();
    if (!supabase) return;
    let alive = true;
    // URL の code はクライアントが読み込み時にセッションへ交換する。再設定リンクなら PASSWORD_RECOVERY が届き、
    // トークンの amr にも再設定リンクでのログインが残る。どちらもないふつうのログインは期限切れと同じ扱いにする。
    const { data } = supabase.auth.onAuthStateChange((event, session) => {
      if (!alive || !session) return;
      if (event === "PASSWORD_RECOVERY" || isRecentRecoverySession(session.access_token)) setReady("ok");
    });
    void supabase.auth.getSession().then(({ data: { session } }) => {
      if (alive) setReady((current) => (current === "ok" || isRecentRecoverySession(session?.access_token) ? "ok" : "expired"));
    }).catch(() => {
      if (alive) setReady((current) => (current === "ok" ? "ok" : "expired"));
    });
    return () => {
      alive = false;
      data.subscription.unsubscribe();
    };
  }, []);

  async function onSubmit(values: z.infer<typeof newPasswordSchema>) {
    const supabase = createClient();
    if (!supabase) {
      setMessage(authUnavailableMessage());
      return;
    }
    if (ready !== "ok") {
      setReady("expired");
      return;
    }
    if (!acquire()) return;
    setMessage("");
    try {
      const pwned = await checkPwnedPassword(values.password);
      if (pwned !== "clean") {
        setMessage(L(pwned === "pwned" ? pwnedPasswordMessage : pwnedCheckUnavailableMessage));
        return;
      }
      const { data: { session } } = await supabase.auth.getSession();
      if (!session || !isRecentRecoverySession(session.access_token)) {
        setReady("expired");
        return;
      }
      await updatePassword(session.access_token, values.password);
      setRevokeFailed(!(await revokeOtherSessions(supabase)));
      setDone(true);
    } catch (error) {
      setMessage(passwordAuthError(error));
    } finally {
      release();
    }
  }

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{L("新しいパスワード")}</h1>
      {done ? (
        <>
          <p className="text-sm">{L("パスワードを変更しました。")}<Link href="/coaching" className="underline">{L("コーチ一覧へ")}</Link>
          </p>
          <RevokeOthersNotice failed={revokeFailed} />
        </>
      ) : ready === "checking" ? (
        <PageLoading label={L("確認しています…")} />
      ) : ready === "expired" ? (
        <p className="text-sm">{L("リンクの有効期限が切れたか、リセットを申し込んだのとは別のブラウザで開いています。")}<Link href="/reset-password" className="underline">{L("もう一度メールを送ってください")}</Link>{L("。 ログイン中に変えるときは、")}<Link href="/me/password" className="underline">{L("マイページのパスワードの変更")}</Link>{L("から変えられます。")}</p>
      ) : (
        <LeaveGuardArea className="space-y-4">
        <form method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
          <label className="block space-y-1 text-sm">
            <span className="text-slate-300">{L("新しいパスワード(8文字以上)")}</span>
            <Input type="password" autoComplete="new-password" aria-label={L("新しいパスワード(8文字以上)")} placeholder={L("新しいパスワード(8文字以上)")} {...form.register("password")} />
          </label>
          {form.formState.errors.password ? <p className="text-sm text-red-400">{form.formState.errors.password.message}</p> : null}
          <label className="block space-y-1 text-sm">
            <span className="text-slate-300">{L("もう一度")}</span>
            <Input type="password" autoComplete="new-password" aria-label={L("もう一度")} placeholder={L("もう一度")} {...form.register("confirm")} />
          </label>
          {form.formState.errors.confirm ? <p className="text-sm text-red-400">{form.formState.errors.confirm.message}</p> : null}
          {message ? <p className="text-sm text-red-400">{message}</p> : null}
          <Button type="submit" className="w-full" disabled={pending}>{L("変更する")}</Button>
        </form>
        {/* ヘッダーも下のメニューも出ない画面なので、ここに出口を置く（全体監査 #1418）。
            再設定リンクでログインした状態のままでは /login から戻されるため、この端末だけログアウトしてから移る。 */}
        <GateSignOutButton label={L("ログイン画面へ戻る")} beforeLeave={confirmLeave} />
        </LeaveGuardArea>
      )}
    </div>
  );
}
