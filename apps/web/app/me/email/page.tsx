"use client";
import { L } from "@/lib/i18n";

import { AccountPageShell, EmailSection } from "@/components/account-forms";
import Link from "next/link";
import { useState } from "react";

export default function EmailPage() {
  // パスワード設定済みでも印（tt_password_set）が無い人は判定で「未設定」になるため、
  // 本人の申告でフォームを開けるようにする。フォームはいまのパスワード確認必須なので、
  // 未設定の人が開いても変更はできない（#2267）。
  const [alreadySet, setAlreadySet] = useState(false);
  return (
    <AccountPageShell title={L("メールアドレスの変更")} subject={L("メールアドレス")} path="/me/email">
      {(email, newEmail, hasPassword) =>
        hasPassword || alreadySet ? (
          <EmailSection email={email} newEmail={newEmail} />
        ) : (
          <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
            <p className="text-sm text-slate-300">{L("いま: {email}", { email })}</p>
            <p className="text-sm text-slate-300">{L("いまは Google でログインしています。メールアドレスを変更するには、先にパスワードを設定してください。")}</p>
            <p className="text-sm">
              <Link href="/me/password" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("パスワードを設定する")}</Link>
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
