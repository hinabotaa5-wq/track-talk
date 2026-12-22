"use client";
import { L } from "@/lib/i18n";

import { AccountPageShell, EmailSection } from "@/components/account-forms";
import Link from "next/link";

export default function EmailPage() {
  return (
    <AccountPageShell title={L("メールアドレスの変更")} subject={L("メールアドレス")} path="/me/email">
      {(email, newEmail, hasPassword) =>
        hasPassword ? (
          <EmailSection email={email} newEmail={newEmail} />
        ) : (
          <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4">
            <p className="text-sm text-slate-300">{L("いま: {email}", { email })}</p>
            <p className="text-sm text-slate-300">{L("いまは Google でログインしています。メールアドレスを変更するには、先にパスワードを設定してください。")}</p>
            <p className="text-sm">
              <Link href="/me/password" className="inline-block text-blue-400 transition active:scale-[0.98]">{L("パスワードを設定する")}</Link>
            </p>
          </section>
        )
      }
    </AccountPageShell>
  );
}
