"use client";
import { L } from "@/lib/i18n";

import { AccountPageShell, PasswordSection, SetPasswordSection } from "@/components/account-forms";
import { useState } from "react";

export default function PasswordPage() {
  // パスワード設定済みでも印（tt_password_set）が無い人は判定で「未設定」になるため、
  // 本人の申告で変更フォーム（いまのパスワード必須）に切り替えられるようにする（#2267）。
  const [alreadySet, setAlreadySet] = useState(false);
  return (
    <AccountPageShell title={L("パスワードの変更")} subject={L("パスワード")} path="/me/password">
      {(email, _newEmail, hasPassword) =>
        hasPassword || alreadySet ? (
          <PasswordSection />
        ) : (
          <>
            <SetPasswordSection email={email} />
            <p className="text-sm">
              <button type="button" onClick={() => setAlreadySet(true)} className="inline-block text-blue-400 transition active:scale-[0.98]">{L("パスワードを設定済みの方はこちら")}</button>
            </p>
          </>
        )
      }
    </AccountPageShell>
  );
}
