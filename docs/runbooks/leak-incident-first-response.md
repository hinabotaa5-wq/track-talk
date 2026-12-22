# 情報漏洩が疑われるときの初動

個人情報や内部情報が外に出た、または出た疑いがあるときに、運営者が最初の数時間で行うことの順番。判断（どこまで止めるか、誰に知らせるか）は運営者が行う。この文書には秘密の値・連絡先・検知の閾値を書かない。値と連絡先は運営者の手元の管理表で扱う。

## 0. 最初に決めること（5分）

- 記録係を決め、時刻（日本時間）・見たもの・行った操作を1行ずつ残す。あとで「いつ知ったか」「いつ止めたか」を説明する材料になる。
- 漏れた疑いのあるもの（アカウント情報、未成年・保護者同意、動画・質問・回答、健康情報を含む文章、決済、コーチの送金・本人確認・税務）と、経路の見立て（自社のコード、依存ライブラリ・CI、外部サービス、運営アカウント）を書き出す。分からなければ「不明」と書く。

## 1. 証拠を残す（消さない）

- ログ・DB・外部サービスのデータを消さない、上書きしない。修正のデプロイや設定変更の前に、次を保全する。
  - Cloud Run の API のログ（`http` 行のパス・状態・利用者 ID、`auth rejected`、`admin_action_not_recorded` など）。Cloud Logging の保持期間が切れる前に、対象期間をバケットへ書き出す。
  - 運営操作の履歴（`admin_actions`）と、通報のある契約の閲覧記録（`coaching_access_logs`）。どちらも追記専用（`docs/admin-actions.md`）。
  - 直近の DB バックアップ（`docs/runbooks/db-restore.md`）。復元の予行は別の DB で行い、本番を上書きしない。
  - 外部サービスの監査ログ（Supabase の Auth ログ、Stripe のイベント・API ログ、Cloudinary の利用状況、GitHub の監査ログ、Netlify のデプロイ履歴、GCP の監査ログ）。画面での確認は運営者のブラウザから行う。
- 公開リポジトリの Issue・PR・コミットに、漏洩の詳細や再現手順を書かない（書くこと自体が二次漏洩になる）。

## 2. 遮断する（広げない）

止める範囲は、漏れている経路だけに絞れるならその経路、絞れなければ広めに止めてから戻す。既存の止め方は次のとおり（どれも運営者の操作。設定の変更はデプロイ手順に従う）。

| 止めたいもの | 既存の手段 |
|---|---|
| 新規の販売（日本・米国） | 運営画面の販売停止（POST `/v1/admin/ops/sales-stop`。再開は `/v1/admin/ops/sales-resume`） |
| 米国の購入 | `docs/runbooks/us-exposure.md` の手動遮断、または `US_PURCHASE_ENABLED` を外す |
| コーチング全体・新規受付・コーチ一覧 | `COACHING_ENABLED`・`COACHING_NEW_ACCEPTANCE_ENABLED`・`COACHING_COACH_LIST_ENABLED`（Web は `NEXT_PUBLIC_` 付きの同名） |
| 1対1のやりとり・追加質問 | `COACHING_MESSAGING_ENABLED`・`COACHING_CONSULTATION_ENABLED` |
| 外部の AI への送信（翻訳・要約） | `COACHING_TRANSLATION_ENABLED`・`COACH_PROFILE_TRANSLATION_ENABLED`・`POST_TRANSLATION_ENABLED`・`SENSE_SUMMARY_ENABLED` |
| 特定のコーチ | 運営画面のコーチ停止（`/v1/admin/coaching/coaches/{id}/suspend`） |
| 特定の契約 | 運営画面の契約停止（`/v1/admin/coaching/contracts/{id}/suspend`） |
| API 全体 | Cloud Run のトラフィックを止める、または前のリビジョンへ戻す（`docs/cloud-run-deploy.md` のロールバック） |
| Web 全体 | Netlify で前のデプロイへ戻す（`docs/cloud-run-deploy.md` の Web のロールバック） |
| 定期ジョブ | Cloud Scheduler のジョブを一時停止する（`docs/cloud-run-deploy.md`） |

- 特定の利用者のセッションを切るときは、Supabase の管理画面でその利用者のセッションを無効にする。API は書き込みと機微な読み取り（運営画面・書き出し・やりとり）の前にセッションが有効かを確かめるので、それらはすぐ止まる。ほかの読み取りはアクセストークンの期限まで通る。

## 3. 鍵を失効・交換する

疑われる経路に関わる鍵だけでなく、同じ場所に置かれていた鍵も交換する。値はこの文書に書かない。交換の順番は「新しい鍵を作る → 使う側に入れてデプロイ → 古い鍵を失効」。古い鍵を先に失効すると本番が止まるので、止めてもよい場面（遮断済み）だけ先に失効する。

| サービス | 変数名（API） | 失効・交換の場所 | 交換で止まるもの |
|---|---|---|---|
| Supabase | `SUPABASE_SERVICE_ROLE_KEY`・`SUPABASE_JWT_SECRET`（または署名鍵）・`SUPABASE_ANON_KEY` | Supabase の API 設定 | 署名鍵の交換で全員がログアウトする。公開用キーの交換は Web の再デプロイが要る |
| DB | `DATABASE_URL`（API 用ロール）、各ジョブの接続 | Supabase の DB 設定（パスワード）と Secret Manager | 接続の切り替えまで API・ジョブが止まる |
| Stripe | `STRIPE_SECRET_KEY`・`STRIPE_WEBHOOK_SECRET`・`STRIPE_CONNECT_WEBHOOK_SECRET` | Stripe の開発者設定 | 交換の間は決済の作成・Webhook の受け取りが止まる。Webhook は再送で取り戻せる |
| Cloudinary | `CLOUDINARY_API_SECRET`・`CLOUDINARY_AUTH_TOKEN_KEY` | Cloudinary の設定 | 発行済みの署名付き配信 URL が使えなくなる（API が新しい鍵で出し直す）。漏れた配信 URL を一斉に無効にする手段はこの交換 |
| メール | `RESEND_API_KEY` または `SMTP_PASSWORD` | 送信サービスの設定 | 交換の間はメールが送れない |
| Anthropic | `ANTHROPIC_API_KEY` | Anthropic のコンソール | 感覚メモのふりかえりが止まる |
| OpenAI | `OPENAI_API_KEY` | OpenAI の管理画面 | 翻訳が止まる（未翻訳の項目は鍵を戻した後の遅延再生成で埋まる） |
| Web Push | `VAPID_PRIVATE_KEY` | 再生成して API に入れる | 既存の購読が無効になり、通知の再許可が要る |
| 身元専用サービス | `IDENTITY_*` のトークン、暗号鍵 | Secret Manager | トークンの交換は API と身元専用サービスの両方を揃えるまで照会が止まる。暗号鍵は保存済みの暗号文に関わるので、交換の手順は運営者が別に決める |
| 定期ジョブ | `*_SECRET`（`REMINDER_SECRET`・`STORAGE_CLEANUP_SECRET` など） | Secret Manager と Cloud Scheduler のヘッダー | 両方を揃えるまでジョブが失敗する |
| GitHub | Actions の Environment のシークレット、デプロイ用の連携 | GitHub の設定、GCP の Workload Identity | 交換までデプロイ・取り込みのワークフローが止まる |
| Netlify | ビルドフック | Netlify の設定と GitHub の `NETLIFY_BUILD_HOOK` | 交換まで Deploy Web が失敗する |

運営アカウント（GitHub・GCP・Netlify・Stripe・Supabase・Cloudinary・メール）が疑われるときは、パスワードと二段階認証を作り直し、ほかの端末のセッションを切ってから上の鍵を交換する。

## 4. 知らせる判断の材料

知らせるかどうか、いつ誰に知らせるかは運営者が判断する。判断の材料として次をまとめる。

- 漏れた（または漏れたおそれのある）項目と人数の見積もり。未成年・保護者、健康情報を含む文章、決済・口座の情報が含まれるか。
- 漏れた先が特定できるか、二次利用（なりすまし・詐欺）のおそれがあるか。
- 日本の利用者：個人情報保護法の漏えい等報告（個人情報保護委員会への速報・確報）と本人への通知の要否。要配慮個人情報（健康情報）や、不正の目的によるおそれがあるかで判断が変わる。
- 米国の利用者：州法の通知義務（州ごとに要件・期限が違う）と、決済事業者・カード会社への連絡の要否。
- 外部サービスの側で起きた侵害なら、その事業者の公表・連絡の内容と時刻。
- 利用規約・プライバシーポリシーで約束している連絡の方法。

## 5. 立て直し

- 原因の修正は、公開リポジトリに悪用手順を書かない形で行う（Issue・PR には「足す防御」だけを書く）。
- 遮断を戻す前に、保全した記録で影響範囲が確定していること、鍵の交換が終わっていること、修正が本番で有効なこと（マージ済み・デプロイ済みではなく、本番で読み戻して確かめたこと）を確認する。
- 経緯・判断・時刻の記録を残し、再発防止の項目を起票する。
