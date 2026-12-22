# 認証メールテンプレート（Supabase Auth）

日英併記（英語化 R-19）。このフォルダの HTML が正本で、Supabase ダッシュボード側は
手作業で貼り替える（コードからは反映されない）。

## 反映手順（運営者作業・自分の Chrome で。2段階認証のためクラウドブラウザ不可）

1. Supabase ダッシュボード → Authentication → Emails → Templates を開く。
2. 下の対応表の各テンプレートに、対応する HTML の全文を貼り付けて保存する。
3. 件名（Subject）も下の表のとおり日英併記に書き換える。
4. 自分宛てに確認メール・パスワード再設定メール・本人確認コード（パスワード設定画面から送信）を送り、日英併記で届くことと
   ボタン／リンクが開くことを確認する。

| ダッシュボードのテンプレート | ファイル | 件名 |
|---|---|---|
| Confirm signup | confirm-signup.html | メールアドレスの確認 / Confirm your email address |
| Reset password | reset-password.html | パスワードの再設定 / Reset your password |
| Change email address | change-email.html | メールアドレスの変更の確認 / Confirm your email change |
| Reauthentication | reauthentication.html | 本人確認コード / Your verification code |
| Email address changed（通知） | email-address-changed.html | メールアドレスを変更しました / Your email address was changed |
| Password changed（通知） | password-changed.html | パスワードを変更しました / Your password was changed |
| MFA factor enrolled（通知） | mfa-factor-enrolled.html | 二段階認証を設定しました / Two-step verification is on |
| MFA factor unenrolled（通知） | mfa-factor-unenrolled.html | 二段階認証を解除しました / Two-step verification was turned off |

注意: ダッシュボードのテンプレート名・通知メールの有無はプラン／設定で異なる場合がある。
表に無い通知がダッシュボード側で有効になっていたら、同じ形で日英併記にすること。
