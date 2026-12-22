# 運営操作の履歴（admin_actions）

運営が状態を変える操作（`/v1/admin` 配下の書き込み）と、1件の詳細・書き出しの読み取りを、誰が・何を・どれに・いつ行ったかを `admin_actions` に残す（本体 #1379、migration 000216。追記専用で、変更・削除はトリガーで止める）。

## 記録の2通り

| source | 書くところ | 対象 | 前後の状態 | 書けなかったとき |
|---|---|---|---|---|
| `handler` | 操作と同じトランザクションの中（`recordAdminAction` / `recordAdminActionKey`） | 操作した行・作った行の ID | あり | 操作ごと取り消す（500）。運営はやり直す |
| `request` | 成功応答（2xx）のあと、`adminAudit` ミドルウェア | URL の最初の `{param}` | なし | 操作は成功のまま、ERROR ログ `admin action not recorded` |

リクエスト本文は残さない（お知らせの文面・問い合わせの回答・コーチの名前などを履歴に複製しない）。

## 読み取りの記録

運営画面での読み取り（GET）のうち、次の2つも `source=request` で残す（`action` は `GET /v1/admin/ops/orders/{id}` のようにメソッドとルート）。誰がどの記録を開いたかを後から追えるようにするため。

- 1件を開く詳細（URL に対象の `{param}` があるもの）。例: 注文の詳細、異議の証拠一式、パーソナル指導の契約・相談を開く（契約・相談はこれまでどおり `coaching_access_logs` にも残る）
- 書き出し（パスが `/export` で終わるもの）。いまの書き出し（注文・為替レート・会計集計）はハンドラが `ops.orders_export` などで自分で記録しているので重ねない。ハンドラが記録を書かない書き出しを足したときの受け皿

一覧・検索・集計・監視の表示は残さない（再読み込みのたびに行が増え、どの人の記録を見たかの手がかりにもならないため）。404 など成功しなかった読み取りも残さない。書けなかったときは書き込みと同じく ERROR ログ `admin action not recorded` が出る。

## URL に ID を持たないルート（本体 #1420 OBS-1）

`source=request` では対象が NULL になるので、作成系は `handler` で作ったものを対象に記録する。一覧は `apps/api/internal/httpx/admin_audit_routes_test.go` が router から機械的に出して固定している（ルートを足すとテストが落ちるので、そこで扱いを決める）。

| ルート | 記録 | action / target_type |
|---|---|---|
| `POST /v1/admin/coaching/invite-codes` | handler | `coach_invite.create` / `coach_invite`（コード） |
| `POST /v1/admin/products` | handler | `product.create` / `product` |
| `POST /v1/admin/announcements` | handler | `announcement.send`（同じ id の送り直しは `announcement.resend`）/ `announcement` |
| `POST /v1/admin/coaching/retention-hold` | handler | `review_request.retention_hold` / `…retention_release`（契約は `coaching_contract.…`） |
| `PUT /v1/admin/meet-sessions`、`PUT /v1/admin/meet-resources` | request（対象 NULL） | 丸ごと置き換える一括操作 |
| `POST /v1/admin/*-translations/backfill`（3本） | request（対象 NULL） | まとめて翻訳する一括処理 |
| `POST /v1/admin/announcements/test` | request（対象 NULL） | 運営者自身にだけ届く試し送信 |
| `POST /v1/admin/ops/alert-test` | request（対象 NULL） | 設定済みの宛先への警告メールの試験送信（本体 #2177） |
| `POST /v1/admin/coaching/payouts/run` | request（対象 NULL） | 送金の一括実行（外部への送金は巻き戻せない。送金ごとの記録は `coach_payouts`） |

添削デモの招待コード（`POST /v1/admin/coaching/demo-codes`）は本体 #1546 で撤去した。発行時に書いた過去の `demo_code.create` 行はそのまま残る（追記専用で消さない）。`action` は自由文字列で、履歴を読む側（SQL での確認）は知らない action があっても壊れない。

## 記録失敗のアラート（本体 #1420 OBS-2）

`source=request` の記録が書けなかったときは、操作は成功のまま、次の ERROR ログだけが残る。メッセージはコードの定数 `adminActionNotRecordedLog`（`apps/api/internal/httpx/admin_audit.go`）で、変えるときはこのアラートも同時に直す。

```
admin action not recorded
```

ログには `actor_id`・`action`・`target_type`・`target_id`・`params`・`err` が付くので、ここから履歴を手で補える。

### Cloud Logging のログベースのアラート（設定は運営者）

- 対象: Cloud Run サービス `track-talk-api`（asia-northeast1）
- クエリ:

  ```
  resource.type="cloud_run_revision"
  resource.labels.service_name="track-talk-api"
  textPayload:"admin action not recorded"
  ```

  API のログは slog の既定（テキスト）で標準エラーに出るため、`textPayload` に入る。JSON 化した場合は `jsonPayload.msg="admin action not recorded"` に読み替える。
- 条件: 1件でも出たら通知（通知の間隔は 5 分程度、自動クローズは 1 日程度で十分）。
- 通知先: 運営者のメール。
- 設定手順の例（コンソール）: ログ エクスプローラで上のクエリを実行 →「アラートを作成」→ 名前「admin action not recorded」→ 通知チャンネルを選ぶ。

`source=handler` の記録失敗は操作ごと 500 で返るので、このアラートの対象ではない（運営者の画面にエラーが出る）。
