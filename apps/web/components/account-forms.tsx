"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { authErrorMessage } from "@/lib/auth-errors";
import { rememberNextPath } from "@/lib/safe-next";
import { confirmCurrentPassword } from "@/lib/confirm-password";
import { createClient } from "@/lib/supabase";
import { isPwnedPassword, pwnedPasswordMessage } from "@/lib/pwned-password";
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
      setMessage(L("確認メールを送りました。メール内のリンクを開くと、メールアドレスが変わります。届かないときは迷惑メールを確認してください。"));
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
        <Input type="email" autoComplete="email" placeholder={L("新しいメールアドレス")} {...form.register("email")} />
        {form.formState.errors.email ? <p className="text-sm text-red-400">{form.formState.errors.email.message}</p> : null}
        <Input type="password" autoComplete="current-password" placeholder={L("いまのパスワード")} {...form.register("current")} />
        {form.formState.errors.current ? <p className="text-sm text-red-400">{form.formState.errors.current.message}</p> : null}
        <ForgotPasswordLink />
        {captcha.widget}
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        {message ? <p className="text-sm text-emerald-300">{message}</p> : null}
        <Button type="submit" className="w-full" disabled={pending || !captcha.ready}>{L("変更する")}</Button>
      </form>
    </section>
  );
}

export function PasswordSection({ email }: { email: string }) {
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();
  const captcha = useCaptcha();
  const form = useForm<z.infer<typeof changePasswordSchema>>({
    resolver: zodResolver(changePasswordSchema),
    defaultValues: { current: "", password: "", confirm: "" },
  });

  async function onSubmit(values: z.infer<typeof changePasswordSchema>) {
    const supabase = createClient();
    if (!supabase || !captcha.ready || !acquire()) return;
    setError("");
    setMessage("");
    try {
      // 変える前に、いまのパスワードで本人かどうかを確かめる。
      const wrong = await confirmCurrentPassword(email, values.current, captcha.captchaToken);
      if (wrong) {
        setError(wrong);
        return;
      }
      // Supabase の「Require current password when updating」が有効なときは、サーバーもいまのパスワードを確かめる。
      // 漏洩済みパスワードは Supabase に送らずここで止める（本体 #429）。HIBP に届かなくても通す。
      if (await isPwnedPassword(values.password)) {
        setError(L(pwnedPasswordMessage));
        return;
      }
      const { error: err } = await supabase.auth.updateUser({ password: values.password, current_password: values.current });
      if (err) {
        setError(authErrorMessage(err));
        return;
      }
      // 変えたら、他の端末のセッションは失効させる（防御監査 AUT-FULL-09）。
      await revokeOtherSessions(supabase);
      form.reset();
      setMessage(L("パスワードを変更しました。"));
    } finally {
      // 確認のトークンは1回しか使えないので、成否にかかわらず取り直す。
      captcha.reset();
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
      <form method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <Input type="password" autoComplete="current-password" placeholder={L("いまのパスワード")} {...form.register("current")} />
        {form.formState.errors.current ? <p className="text-sm text-red-400">{form.formState.errors.current.message}</p> : null}
        <ForgotPasswordLink />
        <Input type="password" autoComplete="new-password" placeholder={L("新しいパスワード(8文字以上)")} {...form.register("password")} />
        {form.formState.errors.password ? <p className="text-sm text-red-400">{form.formState.errors.password.message}</p> : null}
        <Input type="password" autoComplete="new-password" placeholder={L("もう一度")} {...form.register("confirm")} />
        {form.formState.errors.confirm ? <p className="text-sm text-red-400">{form.formState.errors.confirm.message}</p> : null}
        {captcha.widget}
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        {message ? <p className="text-sm text-emerald-300">{message}</p> : null}
        <Button type="submit" className="w-full" disabled={pending || !captcha.ready}>{L("変更する")}</Button>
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
