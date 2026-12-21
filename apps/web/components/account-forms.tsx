"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { authErrorMessage } from "@/lib/auth-errors";
import { passwordAuthError, updatePassword } from "@/lib/password-auth-api";
import { rememberNextPath } from "@/lib/safe-next";
import { confirmCurrentPassword } from "@/lib/confirm-password";
import { createClient } from "@/lib/supabase";
import { checkPwnedPassword, pwnedCheckUnavailableMessage, pwnedPasswordMessage } from "@/lib/pwned-password";
import { RevokeOthersNotice } from "@/components/revoke-others-notice";
import { revokeOtherSessions } from "@/lib/revoke-other-sessions";
import { useCaptcha } from "./auth-captcha";
import { useActionLock } from "@/lib/use-action-lock";
import { changeEmailSchema, changePasswordSchema } from "@/lib/validators";
import { zodResolver } from "@hookform/resolvers/zod";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState, type ReactNode } from "react";
import { useForm } from "react-hook-form";
import type { z } from "zod";

// マイページの「メールアドレスの変更」「パスワードの変更」で使うフォーム。

// いまのパスワードを思い出せない人が、再設定のメールを頼めるようにする。
function ForgotPasswordLink() {
  return (
    <p className="text-sm">
      <Link href="/reset-password" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("パスワードを忘れた方はこちら")}</Link>
    </p>
  );
}

export function EmailSection({ email }: { email: string }) {
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  // メールアドレス変更の確定時に他の端末をログアウトできなかった場合は、
  // コールバックが ?others_revoke=failed を付けて戻す（同種ミス M-3）。
  const [revokeFailed, setRevokeFailed] = useState(false);
  useEffect(() => {
    if (new URLSearchParams(window.location.search).get("others_revoke") === "failed") {
      // eslint-disable-next-line react-hooks/set-state-in-effect -- URL の失敗フラグを初回表示へ反映するため
      setRevokeFailed(true);
      const url = new URL(window.location.href);
      url.searchParams.delete("others_revoke");
      window.history.replaceState(null, "", url);
    }
  }, []);
  const { pending, acquire, release } = useActionLock();
  const captcha = useCaptcha();
  const form = useForm<z.infer<typeof changeEmailSchema>>({
    resolver: zodResolver(changeEmailSchema),
    defaultValues: { email: "", current: "" },
  });

  async function onSubmit(values: z.infer<typeof changeEmailSchema>) {
    const supabase = createClient();
    if (!supabase || !captcha.ready || !acquire()) return;
    setError("");
    setMessage("");
    try {
      if (values.email.toLowerCase() === email.toLowerCase()) {
        setError(L("いまのメールアドレスと同じです。"));
        return;
      }
      // 変える前に、いまのパスワードで本人かどうかを確かめる。
      const wrong = await confirmCurrentPassword(email, values.current, captcha.captchaToken);
      if (wrong) {
        setError(wrong);
        return;
      }
      rememberNextPath("/me/email", 86400);
      const { error: err } = await supabase.auth.updateUser({ email: values.email }, { emailRedirectTo: `${window.location.origin}/auth/callback` });
      if (err) {
        setError(authErrorMessage(err));
        return;
      }
      form.reset();
      setMessage(L("確認メールを送りました。メール内のリンクを開くと、メールアドレスが変わります。届かないときは迷惑メールを確認してください。") + " " + L("変更が確定すると、他の端末ではログアウトされます。"));
    } finally {
      // 確認のトークンは1回しか使えないので、成否にかかわらず取り直す。
      captcha.reset();
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
      <p className="text-sm text-slate-300">{L("いま: {email}", { email })}</p>
      <form method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("新しいメールアドレス")}</span>
          <Input type="email" autoComplete="email" aria-label={L("新しいメールアドレス")} placeholder={L("新しいメールアドレス")} {...form.register("email")} />
        </label>
        {form.formState.errors.email ? <p className="text-sm text-red-400">{form.formState.errors.email.message}</p> : null}
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("いまのパスワード")}</span>
          <Input type="password" autoComplete="current-password" aria-label={L("いまのパスワード")} placeholder={L("いまのパスワード")} {...form.register("current")} />
        </label>
        {form.formState.errors.current ? <p className="text-sm text-red-400">{form.formState.errors.current.message}</p> : null}
        <ForgotPasswordLink />
        {captcha.widget}
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        {message ? <p className="text-sm text-emerald-300">{message}</p> : null}
        <RevokeOthersNotice failed={revokeFailed} />
        <Button type="submit" className="w-full" disabled={pending || !captcha.ready}>{L("変更する")}</Button>
      </form>
    </section>
  );
}

export function PasswordSection() {
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [revokeFailed, setRevokeFailed] = useState(false);
  const { pending, acquire, release } = useActionLock();
  const form = useForm<z.infer<typeof changePasswordSchema>>({
    resolver: zodResolver(changePasswordSchema),
    defaultValues: { current: "", password: "", confirm: "" },
  });

  async function onSubmit(values: z.infer<typeof changePasswordSchema>) {
    const supabase = createClient();
    if (!supabase || !acquire()) return;
    setError("");
    setMessage("");
    setRevokeFailed(false);
    try {
      const pwned = await checkPwnedPassword(values.password);
      if (pwned !== "clean") {
        setError(L(pwned === "pwned" ? pwnedPasswordMessage : pwnedCheckUnavailableMessage));
        return;
      }
      const { data: { session } } = await supabase.auth.getSession();
      if (!session) {
        setError(L("ログインの有効期限が切れました。もう一度ログインしてください。"));
        return;
      }
      await updatePassword(session.access_token, values.password, values.current);
      // 変えたら、他の端末のセッションは失効させる（防御監査 AUT-FULL-09）。
      // 失敗しても変更の成功は妨げないが、警告と再試行を出す（M-3）。
      setRevokeFailed(!(await revokeOtherSessions(supabase)));
      form.reset();
      setMessage(L("パスワードを変更しました。"));
    } catch (error) {
      setError(passwordAuthError(error));
    } finally {
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
      <form method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("いまのパスワード")}</span>
          <Input type="password" autoComplete="current-password" aria-label={L("いまのパスワード")} placeholder={L("いまのパスワード")} {...form.register("current")} />
        </label>
        {form.formState.errors.current ? <p className="text-sm text-red-400">{form.formState.errors.current.message}</p> : null}
        <ForgotPasswordLink />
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
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        {message ? <p className="text-sm text-emerald-300">{message}</p> : null}
        <RevokeOthersNotice failed={revokeFailed} />
        <Button type="submit" className="w-full" disabled={pending}>{L("変更する")}</Button>
      </form>
    </section>
  );
}

// ログインを確かめ、メールアドレスとパスワードでログインしている人にだけフォームを出す。
// Google でログインしている人は、メールアドレスもパスワードも Google 側で管理する。
export function AccountPageShell({ title, subject, path, children }: { title: string; subject: string; path: string; children: (email: string) => ReactNode }) {
  const { session, loading } = useAuth();
  const router = useRouter();

  useEffect(() => {
    if (!loading && !session) router.replace(`/login?next=${path}`);
  }, [loading, session, router, path]);

  if (loading || !session) return <PageLoading label={L("読み込み中...")} />;

  const email = session.user.email ?? "";
  const providers = session.user.app_metadata?.providers as string[] | undefined;
  const hasPassword = providers ? providers.includes("email") : session.user.app_metadata?.provider === "email";

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{title}</h1>
      {hasPassword && email ? (
        children(email)
      ) : (
        <p className="text-sm text-slate-300">{L("Google でログインしているので、{v0}は Google のアカウントで変更してください。", { v0: subject })}</p>
      )}
    </div>
  );
}
