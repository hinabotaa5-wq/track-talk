# アカウントの守り(二段階認証・自動操作対策・変更通知メール)

二段階認証・自動操作対策・変更通知メールの実装と、有効にする順番。外部サービス側の設定や環境変数が必要な対策は、コードだけでは有効になりません。

## 1. 変更通知メール(Supabase の設定だけ)

Supabase の Authentication → Emails → Security notifications で、次を有効にして本文を貼る(件名は h1 と同じ)。

| 通知 | テンプレート |
| --- | --- |
| Password changed | `apps/web/emails/password-changed.html` |
| Email address changed | `apps/web/emails/email-address-changed.html` |
| MFA factor enrolled | `apps/web/emails/mfa-factor-enrolled.html` |
| MFA factor unenrolled | `apps/web/emails/mfa-factor-unenrolled.html` |

## 2. 二段階認証(認証アプリ)

認証アプリのTOTPを使います。入口は `/me/security` です。

- 利用者は マイページ → 二段階認証(`/me/security`)で設定・解除する。設定した人は、ログインのたびに6桁のコードを求められる(パスワードでも Google でも)。
- API も、設定済みの人(Supabase の `auth.mfa_factors` に `verified` がある人)がコードを入れる前のログイン(JWT の `aal` が `aal1`)で呼んだら、ログインが要る操作を 403 `mfa_required` で断る。ログインなしで読めるものは、ログインしていない人として返す。画面で止めるだけだと、パスワードだけ知った人がトークンで直に API を呼べてしまうため(`apps/api/internal/httpx/mfa_enforce.go`)。
  - 設定済みかどうかは1人1分だけ覚えて、毎回は DB に聞かない。
  - `auth.mfa_factors` が無い・読めない DB(手元やテストの素の Postgres)では調べない。本番の API がそうなっていたら、ログに `mfa enforcement disabled` が出る(正しく動いていれば最初の利用で `mfa enforcement enabled`)。
- `STAFF_MFA_REQUIRED=1` の API は、管理者の操作を、二段階認証を済ませたログイン(`aal2`)でしか受け付けない(403 `mfa_required`)。画面は `/v1/me` の `mfa_required` を見て、管理の画面の前に設定・確認を求める。
  - コーチには認証アプリを必ずは求めない(外部のコーチに認証アプリの登録を強いると、始めるときの負担になるため。2026-11-02 運営者決定)。コーチも自分で設定でき、設定した人は上のとおりコードを入れたログインで使う。コーチの必須の確認は、登録の要らないメールの確認コードで行う(4. を参照、2026-12-10 運営者決定)。

管理者に必須にする順番:

1. Supabase の Authentication → Multi-Factor で TOTP が有効なことを確かめる(既定で有効)。
2. Web を出し直し、管理者全員が `/me/security` で設定する。
3. API の `STAFF_MFA_REQUIRED` を `1` にする。

## 3. 自動操作対策(Cloudflare Turnstile)

登録・ログイン・パスワード再設定・メールアドレス/パスワードの変更で、Turnstile の確認を出し、トークンを Supabase に渡す。

ウィジェットのホスト名には `track-talk.netlify.app` を登録します。公開用の鍵はWebのビルド設定、秘密の鍵はSupabaseに保存します。ホスト名を変更するときは、先にCloudflareのウィジェットの許可ホストを更新します。

本番で有効にする順番(逆にすると、全員がログインできなくなる):

1. Cloudflare で Turnstile のウィジェットを作り、ホスト名に本番のドメインを入れる。
2. Web のビルド環境に `NEXT_PUBLIC_TURNSTILE_SITE_KEY` を入れて出し直す。確認が出ることを確かめる。
3. Supabase の Authentication → Attack Protection で CAPTCHA protection を有効にし、Turnstile とシークレットキーを入れる。

## 4. コーチのログイン確認コード(メール)

承認済みのコーチは、ログインのたびに登録メールアドレスへ送る6桁の確認コードを入れるまで、ログインが要る API を使えない(本体 #1505、2026-12-10 運営者決定)。Supabase の MFA にはメールの要素が無いので、**自前のゲート**で行う。確認しても JWT の `aal` は上がらない(身元保管庫など `aal2` を求める所は、従来どおり認証アプリが要る)。将来 Supabase のパスキーへ移るときは、このゲートを外せば移れる形にしてある(Supabase の factor としては記録しない)。

- 対象:`coach_profiles.status = 'approved'` で、`profiles.is_admin` でない人。管理者・選手・応募中・停止中・却下・退会・終了は対象外(停止中は再開して承認済みに戻ると対象になる)。
- 単位:ログインのセッション(JWT の `session_id`)ごと。トークンの更新では変わらないので確認済みが続く。ログインし直し・別の端末は新たに確認が要る。確認の有効期間は確認から30日(セッションの寿命に対する上限)。`session_id` の無いトークンは確認できないので止める。
- 遮断の範囲(`apps/api/internal/httpx/middleware.go` の `requireAuth`、`coach_email_gate.go`):確認前は、ログインが要る API をすべて 403 `coach_email_verification_required` で断る(コーチの操作も選手としての操作も)。ログインなしで読めるものは、ログインしていない人として返す。確認前でも呼べるのは `POST /v1/me/coach-email-code`(発行・再送)、`POST /v1/me/coach-email-code/verify`(照合)、`GET /v1/me` だけ(メソッドとパスの完全一致)。DB で調べられないときは通さない(503)。
- 画面:`/v1/me` の `coach_email_verification_required` が true のとき、`CoachEmailCodeGate`(`AccountMfaGate` の内側)が入力画面を出す。ログイン・登録・規約・お問い合わせ(`/contact`)などは止めない。`coach_email_login_code` は対象のコーチなら(確認の有無によらず)true で、`/me/security` の説明に使う。
- 認証アプリ(TOTP)を設定済みのコーチは**併用**:先に TOTP(`mfa_required`)、そのあとでメールの確認コード。本人が `/me/security` で TOTP を解除すれば、以後はメールの確認コードだけになる。
- 記録:表 `coach_email_login_codes`(migration 000224)。1行が1回の発行。コードの平文は持たず、`SHA-256(コード || user_id || session_id)` だけを持つ。
- 数値:コードは6桁(`crypto/rand`)・有効期限10分・照合の失敗は5回まで(5回目でそのコードは無効)・再送は60秒あける・発行は成功分で1人1時間に5回まで(制限は表で数えるので、API の再起動で消えない)。メール送信に失敗した発行は60秒の間隔にも1時間5回にも数えず(`send_failed_at`、migration 000260)、失敗込みの試行は1人1時間に20回まで。有効なコードはそのセッションの最新の1つだけ。
- メール:API の `internal/mail`(Resend か SMTP)から送る。Supabase のメールテンプレートは使わない。件名・本文は API の固定文(日本語/英語は表示言語で選ぶ)。送れない設定・送信の失敗は 503 で、届かなかったコードは無効にする。
- ログ:`coach email code` に `user_id` と `result`(issued / verified / invalid / not_requested / send_failed など)だけを残す。コード・ダイジェスト・本文は残さない(`MAIL_DEV_LOG` は本番で立てない)。
- フラグ:API の `COACH_EMAIL_2FA_REQUIRED`。既定は空(無効)で、無効の間は DB も引かず、発行・照合は 403。メールが届かないなど全体の問題が出たら、空に戻すと従来の動きに戻る。個別のコーチのロックアウトを解く運営の機能は作っていない(連絡は `/contact` から受け、必要ならフラグで全体を戻す)。

有効にする順番(デプロイ後の運営作業):

1. 本番のメール送信(`internal/mail`)が届いていることを、保護者同意のメールなどの既存の実績で確かめる。
2. db-migrate(000224)→ API → Web をデプロイする(フラグは空のまま)。
3. テスト用のコーチのアカウントで、フラグを立てた環境でコードの受信→入力→通常の利用までを通す。
4. 本番の API に `COACH_EMAIL_2FA_REQUIRED=1` を設定して出し直し、承認済みのコーチ全員が対象になることを確かめる。
5. 問題があれば、フラグを空に戻して出し直す。
