"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { authErrorMessage, authUnavailableMessage, captchaNotReadyMessage, genericAuthErrorMessage } from "@/lib/auth-errors";
import { passwordAuthError, updatePassword } from "@/lib/password-auth-api";
import { rememberNextPath } from "@/lib/safe-next";
import { confirmCurrentPassword } from "@/lib/confirm-password";
import { createClient } from "@/lib/supabase";
import { checkPwnedPassword, pwnedCheckUnavailableMessage, pwnedPasswordMessage } from "@/lib/pwned-password";
import { RevokeOthersNotice } from "@/components/revoke-others-notice";
import { revokeOtherSessions } from "@/lib/revoke-other-sessions";
import { useCaptcha } from "./auth-captcha";
import { useActionLock } from "@/lib/use-action-lock";
import { changeEmailSchema, changePasswordSchema, newPasswordSchema } from "@/lib/validators";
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

export function EmailSection({ email, newEmail }: { email: string; newEmail?: string }) {
  // 確認リンクから戻った直後は、確定したかどうかを URL の印で知らせる（callback が付ける）。
  const [changeStatus] = useState(() =>
    typeof window === "undefined" ? "" : new URLSearchParams(window.location.search).get("email-change") ?? "");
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
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!captcha.ready) {
      setError(captchaNotReadyMessage());
      return;
    }
    if (!acquire()) return;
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
      // 戻り先はクッキーだけに頼らない。確認リンクを別ブラウザで開いても /me/email に戻れるよう、
      // emailRedirectTo 自体に戻り先を含める（callback 側で同じサイト内のパスだけ許可する）。
      const params = new URLSearchParams({ flow: "email-change", next: "/me/email" });
      const { error: err } = await supabase.auth.updateUser({ email: values.email }, { emailRedirectTo: `${window.location.origin}/auth/callback?${params.toString()}` });
      if (err) {
        setError(authErrorMessage(err));
        return;
      }
      form.reset();
      setMessage(L("新しいメールアドレス宛てに確認メールを送りました。そのメール内のリンクを開くと、メールアドレスの変更が確定します。リンクには有効期限があるので、届いたら早めに、変更を申し込んだのと同じブラウザで開いてください。届かないときは迷惑メールを確認してください。") + " " + L("変更が確定すると、他の端末ではログアウトされます。"));
    } catch {
      setError(genericAuthErrorMessage());
    } finally {
      // 確認のトークンは1回しか使えないので、成否にかかわらず取り直す。
      captcha.reset();
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
      <p className="text-sm text-slate-300">{L("いま: {email}", { email })}</p>
      {newEmail ? (
        <p className="text-sm text-amber-300">{L("変更待ち: {email}（新しいメールアドレス宛ての確認メール内のリンクを開くと確定します）", { email: newEmail })}</p>
      ) : null}
      {changeStatus === "confirmed" && !newEmail ? (
        <p className="text-sm text-emerald-300">{L("メールアドレスの変更が確定しました。")}</p>
      ) : null}
      {changeStatus === "pending" ? (
        <p className="text-sm text-amber-300">{L("メールアドレスの変更はまだ確定していません。新しいメールアドレス宛ての確認メール内のリンクを開いてください。")}</p>
      ) : null}
      <form onSubmitCapture={validateLength} method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("新しいメールアドレス")}</span>
          <Input charLimit={254} type="email" autoComplete="email" aria-label={L("新しいメールアドレス")} placeholder={L("新しいメールアドレス")} {...form.register("email")} />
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
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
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
      <form onSubmitCapture={validateLength} method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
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

// Google ログイン（メール＋パスワードの identity が無い）の人が、パスワードを設定して
// メール＋パスワードでもログインできるようにするフォーム。設定後はメールアドレス変更もできる。
// ログイン済みセッションだけでは設定できないよう、設定前にメール宛ての確認コード
// （Supabase の reauthenticate が送る nonce）で本人確認する。コードは updateUser にも渡すため、
// Supabase 側で Secure password change が有効な場合はサーバーでも検証される。
export function SetPasswordSection({ email, returnToEmail = false }: { email: string; returnToEmail?: boolean }) {
  const router = useRouter();
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [code, setCode] = useState("");
  const [codeSent, setCodeSent] = useState(false);
  // メールアドレス変更へのリンクは、パスワード設定が終わったときだけ出す。
  // コード送信の成功メッセージでも出てしまうと、設定前に変更できると誤解するため。
  const [done, setDone] = useState(false);
  const { pending, acquire, release } = useActionLock();
  const form = useForm<z.infer<typeof newPasswordSchema>>({
    resolver: zodResolver(newPasswordSchema),
    defaultValues: { password: "", confirm: "" },
  });

  async function sendCode() {
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    setMessage("");
    try {
      const { error: err } = await supabase.auth.reauthenticate();
      if (err) {
        setError(authErrorMessage(err));
        return;
      }
      setCodeSent(true);
      setMessage(L("{email} 宛てに確認コードを送りました。メール内のコードを入力してください。コードには有効期限があるので、届いたら早めに入力してください。届かないときは迷惑メールを確認してください。", { email }));
    } catch {
      setError(genericAuthErrorMessage());
    } finally {
      release();
    }
  }

  async function onSubmit(values: z.infer<typeof newPasswordSchema>) {
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    setMessage("");
    try {
      // 本人確認（確認コード）なしでは設定できない。
      if (!codeSent || !code.trim()) {
        setError(L("先に確認コードを送り、メール内のコードを入力してください。"));
        return;
      }
      const pwned = await checkPwnedPassword(values.password);
      if (pwned !== "clean") {
        setError(L(pwned === "pwned" ? pwnedPasswordMessage : pwnedCheckUnavailableMessage));
        return;
      }
      // Supabase はパスワードを設定しても email provider を追加しないため、
      // 設定済みである印を user_metadata に付けて画面判定に使う（#2267）。
      const { error: err } = await supabase.auth.updateUser({ password: values.password, nonce: code.trim(), data: { tt_password_set: true } });
      if (err) {
        setError(authErrorMessage(err));
        return;
      }
      // 設定できたら、他の端末のセッションは失効させる（パスワード変更時と同じ扱い）。
      // 失敗しても設定自体は完了しているので、成功表示は妨げない。
      await revokeOtherSessions(supabase);
      // providers 判定（email identity の有無）が画面に追随するようセッションを取り直す。
      // 失敗しても設定自体は完了しているので、成功表示は出す。
      await supabase.auth.refreshSession().catch(() => undefined);
      form.reset();
      setCode("");
      setCodeSent(false);
      setDone(true);
      setMessage(L("パスワードを設定しました。これからは {email} とパスワードでもログインできます。メールアドレスの変更もできるようになりました。他の端末ではログアウトされます。", { email }));
      // メール変更のために設定した人は、パスワード変更フォームに留めず
      // メール変更画面へ戻す。セッション更新でこの画面が切り替わった後でも
      // 遷移できるよう、更新の後に呼ぶ。
      if (returnToEmail) router.replace("/me/email?password-set=1");
    } catch {
      setError(genericAuthErrorMessage());
    } finally {
      release();
    }
  }

  return (
    <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
      <p className="text-sm text-slate-300">{L("いまは Google でログインしています。パスワードを設定すると、{email} とパスワードでもログインできるようになります。設定の前に、本人確認のため {email} 宛てに確認コードを送ります。設定すると、他の端末ではログアウトされます。", { email })}</p>
      <form onSubmitCapture={validateLength} method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <Button type="button" variant="secondary" className="w-full" disabled={pending} onClick={sendCode}>{L("確認コードを送る")}</Button>
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("確認コード")}</span>
          <Input type="text" inputMode="numeric" charLimit={8} hideCounter autoComplete="one-time-code" aria-label={L("確認コード")} placeholder={L("確認コード")} value={code} onChange={(e) => setCode(e.target.value)} />
        </label>
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("パスワード(8文字以上)")}</span>
          <Input type="password" autoComplete="new-password" aria-label={L("パスワード(8文字以上)")} placeholder={L("パスワード(8文字以上)")} {...form.register("password")} />
        </label>
        {form.formState.errors.password ? <p className="text-sm text-red-400">{form.formState.errors.password.message}</p> : null}
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("もう一度")}</span>
          <Input type="password" autoComplete="new-password" aria-label={L("もう一度")} placeholder={L("もう一度")} {...form.register("confirm")} />
        </label>
        {form.formState.errors.confirm ? <p className="text-sm text-red-400">{form.formState.errors.confirm.message}</p> : null}
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        {message ? <p className="text-sm text-emerald-300">{message}</p> : null}
        {done ? (
          <p className="text-sm">
            <Link href="/me/email" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("メールアドレスを変更する")}</Link>
          </p>
        ) : null}
        <Button type="submit" className="w-full" disabled={pending}>{L("パスワードを設定する")}</Button>
      </form>
    </section>
  );
}

// ログインを確かめ、フォームを出す。Google ログインの人にはパスワード設定が先であることを案内する。
export function AccountPageShell({ title, subject, path, children }: { title: string; subject: string; path: string; children: (email: string, newEmail: string | undefined, hasPassword: boolean) => ReactNode }) {
  const { session, loading } = useAuth();
  const router = useRouter();

  useEffect(() => {
    if (!loading && !session) router.replace(`/login?next=${path}`);
  }, [loading, session, router, path]);

  if (loading || !session) return <PageLoading label={L("読み込み中...")} />;

  const email = session.user.email ?? "";
  const providers = session.user.app_metadata?.providers as string[] | undefined;
  // Google起点の人がパスワードを設定しても providers に email は増えない（#2267）。
  // 設定時に付けた印（user_metadata.tt_password_set）もパスワード有りとして扱う。
  // 印は本人が書き換え可能なので、フォーム側のいまのパスワード確認は必須のままにする。
  const hasPassword = (providers ? providers.includes("email") : session.user.app_metadata?.provider === "email")
    || session.user.user_metadata?.tt_password_set === true;

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{title}</h1>
      {email ? (
        children(email, session.user.new_email ?? undefined, hasPassword)
      ) : (
        <p className="text-sm text-slate-300">{L("Google でログインしているので、{v0}は Google のアカウントで変更してください。", { v0: subject })}</p>
      )}
    </div>
  );
}
