# Stripe webhook 恒久失敗のアラート

Stripe webhook の失敗は2種類ある。

- **一過性失敗**: 通信エラー・429・Stripe側5xx・DB一過性エラーなど。500を返せばStripeが再送し、回復する。GET系の読み直しはアプリ側でもリトライする。
- **恒久失敗**: 金額・通貨不一致、行欠落・不一致など、再送しても直らず運営対応が要るもの。

恒久失敗のときだけ、次の定数メッセージでERRORログが出る。メッセージはコードの定数 `stripeWebhookPermanentLog`（`apps/api/internal/httpx/coaching_payment.go`）で、変えるときはこのアラートも同時に直す。

```
stripe webhook permanent failure
```

## Cloud Logging のログベースのアラート（設定は運営者）

アプリコードのデプロイだけではアラートは設定されない。GCP側で次を設定する。

クエリ例:

```
resource.type="cloud_run_revision"
resource.labels.service_name="track-talk-api"
textPayload:"stripe webhook permanent failure"
```

APIのログはslogの既定（テキスト）で標準エラーに出るため、`textPayload`に入る。条件は1件でも出たら通知、通知先は運営者のメール。

設定手順の例（コンソール）: ログ エクスプローラで上のクエリを実行 →「アラートを作成」→ 名前「stripe webhook permanent failure」→ 通知チャンネルを選ぶ。

アラートが来たら、ログの `event`（StripeイベントID）と `err` を見て、Stripeダッシュボードの該当イベントとDBの支払い行を照合し、手動で是正する。再送で直る種類ではないため、放置すると支払いがpendingのまま残る。
