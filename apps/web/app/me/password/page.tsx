"use client";
import { L } from "@/lib/i18n";

import { AccountPageShell, PasswordSection, SetPasswordSection } from "@/components/account-forms";
import { safeNextPath } from "@/lib/safe-next";
import { useState } from "react";

export default function PasswordPage() {
  // パスワード設定済みでも印（tt_password_set）が無い人は判定で「未設定」になるため、
  // 本人の申告で変更フォーム（いまのパスワード必須）に切り替えられるようにする（#2267）。
  const [alreadySet, setAlreadySet] = useState(false);
  // メール変更画面から来た人は、設定が終わったらメール変更画面へ戻す。
  // 戻り先はメール変更画面だけに限る（任意の遷移先を受け付けない）。
  const [returnToEmail] = useState(() =>
    typeof window !== "undefined"
    && safeNextPath(new URLSearchParams(window.location.search).get("next")) === "/me/email");
  return (
    <AccountPageShell title={L("パスワードの変更")} subject={L("パスワード")} path="/me/password">
      {(email, _newEmail, hasPassword) =>
        hasPassword || alreadySet ? (
          <PasswordSection />
        ) : (
          <>
            <SetPasswordSection email={email} returnToEmail={returnToEmail} />
            <p className="text-sm">
              <button type="button" onClick={() => setAlreadySet(true)} className="inline-block text-blue-400 transition active:scale-[0.98]">{L("パスワードを設定済みの方はこちら")}</button>
            </p>
          </>
        )
      }
    </AccountPageShell>
  );
}
