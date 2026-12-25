"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { authErrorMessage, authUnavailableMessage, captchaNotReadyMessage, genericAuthErrorMessage } from "@/lib/auth-errors";
import { createClient } from "@/lib/supabase";
import { useActionLock } from "@/lib/use-action-lock";
import { resetSchema } from "@/lib/validators";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { useCaptcha } from "@/components/auth-captcha";
import { useState } from "react";
import type { z } from "zod";

export default function ResetPasswordPage() {
  const [message, setMessage] = useState("");
  const { pending, acquire, release } = useActionLock();
  const captcha = useCaptcha();
  const form = useForm<z.infer<typeof resetSchema>>({
    resolver: zodResolver(resetSchema),
    defaultValues: { email: "" },
  });

  async function onSubmit(values: z.infer<typeof resetSchema>) {
    const supabase = createClient();
    if (!supabase) {
      setMessage(authUnavailableMessage());
      return;
    }
    if (!captcha.ready) {
      setMessage(captchaNotReadyMessage());
      return;
    }
    if (!acquire()) return;
    setMessage("");
    try {
      // リンクを開いたら、新しいパスワードを設定する画面に戻す。
      // 戻り先の origin は、ほかの認証導線と同じくいま開いているサイトにそろえる。
      // 別の origin を指すと、申し込んだブラウザの確認情報と合わずに失敗するため。
      const redirectTo = `${window.location.origin}/reset-password/update`;
      const { error } = await supabase.auth.resetPasswordForEmail(values.email, { redirectTo, captchaToken: captcha.captchaToken });
      setMessage(
        error
          ? authErrorMessage(error)
          : L("リセット用メールを送信しました。\n届かない場合は迷惑メールに入っているかアカウントを作成していない可能性があります。リンクには有効期限があるので、届いたら早めに、申し込んだのと同じブラウザで開いてください。"),
      );
    } catch {
      setMessage(genericAuthErrorMessage());
    } finally {
      // 確認のトークンは1回しか使えないので、成否にかかわらず取り直す。
      captcha.reset();
      release();
    }
  }

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{L("パスワードリセット")}</h1>
      <form onSubmitCapture={validateLength} method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("メールアドレス")}</span>
          <Input charLimit={254} type="email" autoComplete="email" aria-label={L("メールアドレス")} placeholder={L("メールアドレス")} {...form.register("email")} />
        </label>
        {captcha.widget}
        {message ? <p className="whitespace-pre-line text-sm">{message}</p> : null}
        <Button type="submit" className="w-full" disabled={pending || !captcha.ready}>{L("送信")}</Button>
      </form>
    </div>
  );
}
