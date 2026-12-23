"use client";
import { L } from "@/lib/i18n";

import { AccountPageShell, EmailSection } from "@/components/account-forms";
import Link from "next/link";
import { useEffect, useState } from "react";

export default function EmailPage() {
  // パスワード設定済みでも印（tt_password_set）が無い人は判定で「未設定」になるため、
  // 本人の申告でフォームを開けるようにする。フォームはいまのパスワード確認必須なので、
  // 未設定の人が開いても変更はできない（#2267）。
  const [alreadySet, setAlreadySet] = useState(false);
  // メール変更のためにパスワードを設定した直後は、セッション更新が遅れても
  // 変更フォームを開き、設定できたことを知らせる（フォームはいまのパスワード確認必須）。
  const [passwordSet] = useState(() =>
    typeof window === "undefined" ? false : new URLSearchParams(window.location.search).get("password-set") === "1");
  useEffect(() => {
    if (!passwordSet) return;
    const url = new URL(window.location.href);
    url.searchParams.delete("password-set");
    window.history.replaceState(null, "", url);
  }, [passwordSet]);
  return (
    <AccountPageShell title={L("メールアドレスの変更")} subject={L("メールアドレス")} path="/me/email">
      {(email, newEmail, hasPassword) =>
        hasPassword || alreadySet || passwordSet ? (
          <>
            {passwordSet ? (
              <p className="text-sm text-emerald-300">{L("パスワードを設定しました。これからは {email} とパスワードでもログインできます。メールアドレスの変更もできるようになりました。他の端末ではログアウトされます。", { email })}</p>
            ) : null}
            <EmailSection email={email} newEmail={newEmail} />
          </>
        ) : (
          <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
            <p className="text-sm text-slate-300">{L("いま: {email}", { email })}</p>
            <p className="text-sm text-slate-300">{L("いまは Google でログインしています。メールアドレスを変更するには、先にパスワードを設定してください。")}</p>
            <p className="text-sm">
              <Link href="/me/password?next=/me/email" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("パスワードを設定する")}</Link>
            </p>
            <p className="text-sm">
              <button type="button" onClick={() => setAlreadySet(true)} className="inline-block text-blue-400 transition active:scale-[0.98]">{L("パスワードを設定済みの方はこちら")}</button>
            </p>
          </section>
        )
      }
    </AccountPageShell>
  );
}
