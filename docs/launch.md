# 公開チェックリスト

料金・無料枠・商用条件は変動するため、公開直前に各公式ドキュメントを確認してください。

## Supabase

- プロジェクトを作成し、Auth のメール確認と Redirect URLs にサイトURLを登録する
- JWT は非対称鍵（JWT Keys の Current を ECC P-256）で署名し、API はプロジェクトの JWKS で検証する。本番の API には `SUPABASE_JWT_SECRET` を入れない。HS256 の秘密はローカルの `cmd/localauth` とテストだけで使う
- `DATABASE_URL` は Go API のみ。anon key 以外をフロントに置かない
- 全テーブルで RLS 有効（マイグレーション済み）。PostgREST からの直接CRUDは許可しない
- 退会時に Auth ユーザーを削除するため、service_role key を API の `SUPABASE_SERVICE_ROLE_KEY` に入れる。フロントエンドには置かない
- 標準SMTPは低レートのため、公開前にカスタムSMTP（Resend 等）を設定する。コーチングを公開するときは、API の `RESEND_API_KEY` と `MAIL_FROM`（保護者の同意のリンクの送信）も同じ Resend のドメインで設定する
- 無料プランは非アクティブで一時停止する可能性がある

## Cloud Run（Go API）

- 初回は [Cloud Run で動かす手順](cloud-run-deploy.md) の `deploy/cloud-run/setup.sh` で作る。以降は Actions の「Deploy API」を手動で流してデプロイする（マージでは自動デプロイしない）
- 環境変数: `DATABASE_URL`, `SUPABASE_URL`, `SUPABASE_SERVICE_ROLE_KEY`, `CORS_ORIGINS`, `CLOUDINARY_CLOUD_NAME`, `CLOUDINARY_API_KEY`, `CLOUDINARY_API_SECRET`, `CLOUDINARY_AUTH_TOKEN_KEY`(任意。空なら非公開の動画は API シークレットの署名付き URL で配信する。Cloudinary の有料のトークン認証を有効にしたときだけ鍵を入れると、URL が3時間で切れる), `VAPID_PUBLIC_KEY`, `VAPID_PRIVATE_KEY`, `VAPID_SUBJECT`
- `COACHING_ENABLED` はオンラインコーチングを提供するまで設定しない（Web の `NEXT_PUBLIC_COACHING_ENABLED` も同じ）。空のうちは保護者の同意・決済、パーソナル指導、フォーム添削、プッシュ通知、コーチの報酬と送金、運営の送金が 404 になり、コーチの応募と運営の審査だけが残る
- `CORS_ORIGINS` は画面の本番 URL
- ヘルスチェック: `/health`
- 予算（既定は月100円）を超えると API が止まる。再開は手作業

## Stripe（コーチングの支払い・送金）

コーチングを提供するまでは、`COACHING_ENABLED` を空にしたまま準備だけ進められる（購入APIは404）。通常の `/webhooks/stripe` は、通常用署名キーで検証した決済完了・非同期決済成功・不審請求と、返金・送金・入金検知の通知をフラグを閉じたまま受信する。Connect口座状態専用の `/webhooks/stripe/connect` は、専用署名キーで検証した `account.updated` だけを受信する。いずれもStripe APIキーが必要。
API は、Stripe の鍵だけ入れて Webhook の鍵が無いときや、本番の鍵で https でないときは、起動しない（お金だけ動いて期間が始まらない状態を防ぐため）。

- ダッシュボードで本番に切り替え、本番用の鍵を作る（サンドボックスの鍵・Webhook の鍵は本番では使えない）。秘密鍵は `STRIPE_SECRET_KEY`（`sk_live_...`、または必要な権限だけの制限付きキー `rk_live_...`）
- 支払い方法はカード（Apple Pay・Google Pay を含む）と PayPay だけにする。コンビニ払い・銀行振込は有効にしない
  - 動画添削・追加質問の支払い画面は、コードで支払い方法を指定している（添削はカードか PayPay を選んで開く、追加質問は添削と同じ方法）。PayPay を有効にしていないアカウントで `paypay` を指定すると支払い画面を作れずエラーになるので、先に有効にする
  - サポートプラン（パーソナル指導・大会サポート・対面指導）の支払い画面は指定しておらず、ダッシュボードの「支払い方法」で有効にしたものが出る。カードと PayPay 以外はオフにする
  - PayPay の有効化: ダッシュボードの「設定 → 支払い → 支払い方法」で PayPay を有効にする。事業の追加情報（特商法ページの URL など）を求められたら答える。審査に日数がかかる場合があるので、特商法ページ `/legal/commerce` を先に用意しておく
  - 順番: サンドボックスで有効化 → サンドボックスでカード・PayPay の支払いと返金を通す → 本番で有効化
  - PayPayは一回払いで使い、課金は運営のアカウントで行う（separate charges and transfers）。利用可能な金額・決済と返金の制約は、公開前にStripeの現行条件を確認する
- Connect を有効にする（コーチへの送金。コーチは Express アカウントで、国は日本）
  - コーチの銀行口座への入金は、アカウントを作るときに月1回・毎月15日に設定する。運営は毎月1〜14日に「送金」を押す
  - 1回の送金は3,000円以上。前の月までの報酬が届かないコーチは翌月に1回だけ繰り越す（繰り越した翌月と、承認済みでなくなったコーチには届かなくても送る）。報酬の額と支払日はコーチに事前に示す（フリーランス保護法）
- Webhook の送り先を作る。URL は `https://（API の URL）/webhooks/stripe`
  - 自分のアカウント用: `checkout.session.completed`、`checkout.session.async_payment_succeeded`、`charge.dispute.created`、`charge.refunded`、`refund.created`、`refund.updated`、`refund.failed`、`transfer.created`、`transfer.reversed`、`payout.created`、`payment_intent.canceled` の11種類（`payment_intent.canceled` は Stripe 側で失効・取消した円の添削の仮押さえを DB に写すため、#2345）。署名の鍵は `STRIPE_WEBHOOK_SECRET` としてSecret Managerの承認した数値バージョンを参照する
  - 接続アカウント用: `account.updated`。専用URLは `/webhooks/stripe/connect`（通常決済用と分ける）。署名の鍵（別の値）は Secret Manager から `STRIPE_CONNECT_WEBHOOK_SECRET` に参照させる。[本番設定手順と通常Webhookの制約](stripe-connect-webhook.md)を確認する
- `STRIPE_SECRET_KEY` と `STRIPE_WEBHOOK_SECRET` をCloud RunからSecret Managerの数値バージョンへの参照として設定して、「Deploy API」を流す。起動ログの `stripe mode=live` で本番の鍵だと確かめる
- 運営者の決定（2026-10-29）：PayPayの承認が下りるまで、コーチング公開・新規受付のフラグは開けない。承認後、同じ日に「公開フラグを開ける → 手順書C（Connect同期確認）→ 手順書B（実決済テスト）」の順で進める。`COACHING_NEW_ACCEPTANCE_ENABLED` はCが成功するまでオフを維持し、成功後、Bの実施前に開ける。
  - APIの `COACHING_ENABLED` は「Configure Coaching Availability」（`.github/workflows/enable-coaching.yml`）の `operation=configure_availability` と `enabled=true` で開ける（既定の `operation=none` は何も変更しない）。この操作は従来どおり `COACHING_NEW_ACCEPTANCE_ENABLED=0` にし、Cの間は新規受付を停止する。公開を戻す場合は同じ操作で `enabled=false` を選び、`confirm_disable_coaching` に `STOP` と入力する（進行中の依頼が残っていると定期処理・返却・返金が止まるため、先に残りがないことを確かめる）。
  - 同日の手順書Cが成功した後に、同ワークフローを `operation=open_new_acceptance`、`confirm_open_new_acceptance=true` で別途実行し、新規受付だけを開けてから[手順書B](runbooks/stripe-live-20261029.html#rb-b)へ進む。この操作の `enabled` は使わず、`COACHING_NEW_ACCEPTANCE_ENABLED=1` だけを更新する。`COACHING_ENABLED`・`COACHING_MESSAGING_ENABLED`・`REVIEW_RANDOM_ASSIGN_ENABLED` は現在値を維持する。確認入力は既定でfalseで、未確認なら認証・更新前に失敗する。PayPay承認・C成功は運営者が確認する前提で、自動判定ではない。
  - コーチ一覧のフラグ（API の `/v1/coaches`）は、同ワークフローを `operation=configure_coach_list` で実行して `COACHING_COACH_LIST_ENABLED` だけを切り替える。公開は `coach_list_enabled=true` と `confirm_open_coach_list=true`、準備中に戻すのは `coach_list_enabled=false`（確認入力は不要）。この操作は `enabled` を使わず、`COACHING_ENABLED`・`COACHING_NEW_ACCEPTANCE_ENABLED` ほかのフラグは現在値を維持する。逆に、ほかの操作は一覧フラグに触れない。Web 側は `netlify.toml` の `NEXT_PUBLIC_COACHING_COACH_LIST_ENABLED` を同じ値にする（PR のマージと「Deploy Web」が必要）。コーチングが開いている間、特集ページ用の特集コーチのプロフィール取得（`GET /v1/coaches/{id}`）は一覧フラグ OFF でも有効。Web にはいまコーチ一覧を表示する画面がない（`/coaching` は特集ページが入口で、一覧は表示しない。`/coaches` は `/coaching` へリダイレクトし、コーチ詳細ページは廃止済み）ため、一覧フラグを開けても Web の見た目は変わらない。
  - Webの `NEXT_PUBLIC_COACHING_ENABLED` は `netlify.toml` に直書きされているため、同ファイルを変更するPRのマージと「Deploy Web」の実行が必要。API側の切り替えだけではWebは公開されない。
- 公開前の少額の実決済・返金確認は、手順書Bの動画添削テストで行う。テスト1はコーチの辞退によるカードの仮押さえ取消し、テスト3はPayPayの全額返金を確認する。テスト2は確定済みのため返金しない。確定済みの添削を返金する管理画面はなく、Stripe Dashboardで返金するとアプリの記録とずれる。これは未解決の制約であり、返金機能が整備済みとは扱わない。
- 特定商取引法に基づく表記のページ（事業者名・所在地・連絡先・返金の条件など）が公開前に必要。事業者の情報は運営が用意する

## Netlify（Next.js）

- 本番は Actions の「Deploy Web」を手動で流す（`main` をビルドフックでビルド）。`apps/web` をビルドする
- `NEXT_PUBLIC_API_BASE_URL`, `NEXT_PUBLIC_SUPABASE_URL`, `NEXT_PUBLIC_SUPABASE_ANON_KEY`, `NEXT_PUBLIC_SITE_URL`
- `NEXT_PUBLIC_API_BASE_URL` は Cloud Run の API の URL

## 管理者

`profiles.is_admin = true` を SQL で自分のUUIDに設定する。通報一覧は `GET /v1/admin/reports`。問い合わせ一覧は `GET /v1/admin/inquiries`。投稿とコメントの非表示は、`/admin` の通報タブか、管理者で開いた投稿画面から行う（API は `POST /v1/admin/posts/{id}/hide` と `POST /v1/admin/comments/{id}/hide`）。

## コーチング改革の移行・限定公開

既存の契約・決済記録を維持してコーチングを公開する前の手順。ローカル検証の成功だけで本番への適用済みとは扱わない。

### 受付と既存対応の切り替え

| 設定 | 用途 |
|---|---|
| `COACHING_ENABLED=1` | APIの既存契約・会話・手動返金・定期処理を稼働する（Webhookはこのフラグによらず受信） |
| `NEXT_PUBLIC_COACHING_ENABLED=1` | Webのコーチング画面を表示する（ビルド時に設定） |
| `COACHING_NEW_ACCEPTANCE_ENABLED=1` | 新しい動画添削の依頼の送信／支払いを受け付ける。追加質問の新規購入は #984 で販売終了しており、このフラグでは開かない |
| `COACH_IDENTITY_KEY` | コーチの本名・住所・電話番号を暗号化する鍵（`openssl rand -base64 32`）。DB とは別に Secret Manager に置く。変えると登録済みの情報が読めなくなる。空の間はコーチの特商法の登録ができず、プランを公開できない |
| `REVIEW_RANDOM_ASSIGN_ENABLED=1` | 技術的には動画添削のおまかせ（受付中のコーチへの割り当て・再割り当て）を許可する設定。選手がコーチを選ぶ方式だけにしたので、空（停止）のままにする |
| `COACHING_MESSAGING_ENABLED=1` / `NEXT_PUBLIC_COACHING_MESSAGING_ENABLED=1` | 有料の1対1のやりとり（契約のやりとり欄・サポートプランの追加相談・添削の確認質問と補足）の送信を開く。**電気通信事業の届出が受理されてから立てる**。空の間は大会サポート・対面指導のプランを公開できない |
| `COACHING_COACH_LIST_ENABLED=1` / `NEXT_PUBLIC_COACHING_COACH_LIST_ENABLED=1` | コーチ一覧の API（`GET /v1/coaches`）を公開する。Web にはいまコーチ一覧を表示する画面がない（`/coaching` は特集ページが入口で、一覧は表示しない。`/coaches` は `/coaching` へリダイレクトし、コーチ詳細ページは廃止済み）。`COACHING_ENABLED` も立っているときだけ効く。空の間は一覧だけ準備中（API は 404）で、動画添削の申込み（指名候補 `GET /v1/coaching/nominees`）は使える。開ける時期は運営者が決める。コーチングが開いている間、特集ページ用の特集コーチのプロフィール取得（`GET /v1/coaches/{id}`）は一覧フラグ OFF でも有効 |
| `COACHING_CONSULTATION_ENABLED=1` / `NEXT_PUBLIC_COACHING_CONSULTATION_ENABLED=1` | 動画添削のあとの追加質問（質問1回・回答1回の一方通行、1つの添削につき1回、1回500円の都度払いのみ。回答がないまま終わった場合だけ1回買い直せる）の送信・支払い・回答の開閉を制御する。ただし新規購入は #984 で販売終了しており、本番では `ReviewConsultationSales` がつねに false のため、このフラグを立てても新規の送信・支払いは始まらない。購入済みの追加質問の閲覧・受諾・回答・返金と、継続プランの追加相談は従来どおり。`COACHING_MESSAGING_ENABLED` とは別に切り替える |

- 新規受付は既定で停止。APIを更新した後に既存の公開設定だけでは受付が再開しないことに注意する。
- 問題時は `COACHING_NEW_ACCEPTANCE_ENABLED` だけを空にしてAPIを再デプロイする。APIとWebの `COACHING_ENABLED` は維持し、購入済みの履行と返金を続ける。
- 受付停止中も、既に申込済みの指名契約の受諾・基本料金の支払い、既存の添削回答・会話・通話／対面予約、返金、送金、停止前に作成した決済画面への遅延通知を受け付ける。追加質問の新しい送信・支払いは止める。下書きの保存と閲覧は続けられる。
- `COACHING_ENABLED` 自体を切ると既存取引の画面・操作と定期処理が404になるので、取引開始後の受付停止には使わない。署名検証された決済・Connect Webhookは引き続き受信する。

### 移行前の確認

1. DBのバックアップと復元手順を確認し、ステージングへ復元する。旧依頼・旧契約の件数、状態別件数、料金・含有回数・開始終了日時、決済と報酬を保存する。会話本文や保護者の秘密リンクは監査メモへコピーしない。
2. 既存マイグレーションは変更せず、起動時に未適用のものを番号順に適用する。旧契約の移行は `000093`〜`000099`（`000098` の返金理由、`000099` の対面条件）を含み、その後の都度払い・指名制・保護者同意等のマイグレーションも対象コミットまで適用する。旧契約は `fulfillment_version=0`、既存のサービス分類なしはそのまま維持し、新しい条件で上書きしない。
3. 復元したDBで旧契約の料金・回数・終了条件が変わっていないこと、同じ依頼で二重精算されないことを確認する。旧契約の受諾・保護者決済・通常メッセージ・返金も確認する。
4. 新規受付を停止したままAPI/Webを更新する。Webhookの署名、定期処理の認証と実行履歴、管理者以外が会計照合を読めないことを確認する。
5. コーチ誓約第2版を案内する。再同意前も既存プランが表示され、対面の公開にだけ再同意が必要であることを確認する。

### 招待制の試験運用

1. 利用規約の料金・無料確認・返金・保存期間、プライバシーポリシー、事業者情報を確認し、必要な案内を公開する。本番決済・メール・動画の設定を確認する。
2. 初期の対象は動画添削（選手がコーチを選ぶ方式）に絞る。大会サポート・対面のプランは下書きにする。この受付フラグはサービス別制御や招待認証の代わりにはならない。既存の招待コード制の動作も確認する。
3. Stripeのテスト環境で購入→回答→報酬、未回答→返却、部分利用→残りの返金、通知の重複・遅延、保護者支払い、受付停止後の既存対応を確認する。本番はPayPay承認後、上記の公開手順とランブックに従い「API・Web公開（新規受付停止）→C成功→新規受付開始→B」を同日に実施する。参加者を案内してから受付を開け、本番での実決済試験と公開設定の変更は運営が実施する。
4. 日次の会計照合を記録し、不一致や返金の滞留が解消されてから大会サポート、対面の順にプランを公開する。未実施分の返金と双方の実施確認をそれぞれ検証する。

### 紹介クーポンの確認

- 友達2人の定価購入で25%OFFクーポン1枚を付与する。申込価格の25%を最小通貨単位で切り捨て、最低利用額と割引上限は設けない。
- 固定額の発行済みクーポンは元の最低利用額・額面・期限のまま有効。確認時は割合と固定額の両方を使い、割引前価格を基準にコーチ報酬が記録されることを確認する。

### 日次の照合と復旧

本体DBの災害復旧は[復元手順と照合](runbooks/db-restore.md)を参照する。

- 管理画面の「コーチングの会計照合」（`/admin/coaching/reconciliation`）または `GET /v1/admin/coaching/reconciliation` を管理者で開く。一つのDBスナップショットで、返金待ちとコーチへの送金待ちの件数を確認する。
- 不一致は0件を確認する。送金待ちは月次送金まで通常発生する。返金待ちの件数も異常件数とは分け、日付・前日件数・調査した購入IDなどを運用記録へ残す。件数だけでは同じ返金の滞留を特定できないので、個別管理画面で状態を追う。
- 追加質問の返金待ちは管理画面から照合・再試行する。大会サポート・対面は契約の返金状態と定期処理の `support_settled` を確認する。処理件数は返金完了件数ではない。
- Stripe側の支払い・返金・送金を同日のアプリ記録と照合する。この画面は外部への照会や、Stripe側だけに存在する支払い／手動返金の検出を行わない。
- 不一致時は新規受付を停止し、通知・定期処理の失敗ログと対象IDを調べる。付与や報酬を手で追加する前に、既存の操作IDで処理が完了しているか確認する。DBを以前の状態へ戻すと外部決済との食い違いが起きるため、バックアップへの復元やマイグレーションの巻き戻しを取引の復旧手順として実行しない。
