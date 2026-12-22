"use client";
import { L } from "@/lib/i18n";

import { AccountPageShell, PasswordSection, SetPasswordSection } from "@/components/account-forms";

export default function PasswordPage() {
  return (
    <AccountPageShell title={L("パスワードの変更")} subject={L("パスワード")} path="/me/password">
      {(email, _newEmail, hasPassword) => (hasPassword ? <PasswordSection /> : <SetPasswordSection email={email} />)}
    </AccountPageShell>
  );
}
