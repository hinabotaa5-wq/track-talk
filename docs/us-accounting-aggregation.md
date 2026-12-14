# 会計集計・管理出力（US-12b / A26）

Issue #1754。記録済み台帳（`order_records` / `order_record_units` /
`order_record_events`、クーポン台帳）の集計・出力・証拠欠落検出・
月次照合。金額の確定ロジック（返金配分・報酬額・税額）は変更しない。
TTM の取得・保存は `docs/us-ttm-rates.md`（PR #1794、migration 000258）
が正本で、ここでは再実装しない。月次締めの手順は
`docs/us-monthly-reconciliation.md`。

## 集計式の定義

- 境界: JST 固定。月次は対象月の JST 00:00〜翌月 JST 00:00、
  暦年は JST 暦年。イベントは `occurred_at`、注文は `contracted_at`
  基準。州の DST 等で境界はぶれない。
- 通貨別に集計し、通貨を混ぜて合計しない。JPY 換算額は記録済み
  `jpy_amount` の合計で、集計時に再換算しない。表示用月次レート
  （日銀）は会計集計に混入しない。
- テスト注文（`order_records.is_test`、捕捉時に `commerce_orders` から
  複写）は本体・州別・コーチ別から除外し、件数と請求額だけ分離表示。
- 前受残高: 単位配分（基礎は現行台帳どおり **P−C**、
  `units.allocation_minor`）から導出する。
  期首＋増加（期間内契約の配分）−認識（期間内 `recognized_at`）
  −返金取崩し（未認識単位の期間内 `refunded_at`）＝期末。
  認識後に返金された単位は売上戻しとして別掲する。
  **正本 §7.1 の「前受金 P・売上は P 基準の粗配分」と基礎が食い違う
  点は運営者判断の残件**で、本集計は台帳集計に徹し基礎を変更しない。
  応答の `deferred_basis` にも明示する。
- 売上: `delivery`＋`expiry` イベント合計から売上戻しを引いた純額。
  現金返金（`refund`、税・クーポン分を含む）とは別掲する。
- クーポン負債: 発行・活性化・失効・無効化は `commerce_coupon_events`
  （既存国内系は `coaching_coupons` の付与・終了）から計上する。
  期末導出値＝累計（活性化−注文充当 C＋`coupon_return`−失効−無効化）。
  現在残高スナップショットと並べて出し、差異は照合材料にする。
- sales tax 預り金: 期末＝累計（注文 T−`tax_adjustment`−`tax_payment`）。
  州別は申告州・請求先州の材料出力のみで、nexus 判定・申告集計・
  50%/80% 通知は A19/A20 の所有（二重実装・二重通知しない）。
  全額返金注文は件数から除いた値も並べ、部分返金・chargeback・
  クーポン全額充当は件数に含める（§7.4 材料）。
- コーチ報酬: `coach_reward`（発生）・`payout`（支払）の期間合計と
  期末未払累計、コーチ別内訳（暦年集計では年間支払明細の材料）。
- 為替差損益: `fx_difference` の `sign`（損は −1）で向きを表す。
  `amount_minor` / `jpy_amount` は絶対値のまま。

## 管理 API（管理者認可の内側、操作は admin_actions に記録）

```text
GET  /v1/admin/accounting/summary?period=2026-12        （暦年は period=2026）
GET  /v1/admin/accounting/summary/export?period=2026-12 （CSV、個人情報なし）
GET  /v1/admin/accounting/evidence-missing?period=2026-12
POST /v1/admin/accounting/reconcile?period=2026-12
     本文 JSON {"lines":[{"object_id","kind","currency","amount_minor"}]}
     または ?format=csv で object_id,kind,currency,amount_minor の CSV
POST の kind は payment / refund / stripe_fee / chargeback / payout。
GET  /v1/admin/accounting/reconciliations               （照合実行記録）
```

照合差異の分類は `missing_in_ledger`（記録漏れ）/
`missing_in_statement`（明細に無い台帳行）/ `amount_mismatch` /
`currency_mismatch` / `timing_difference`（期間外に記録あり）。
実行記録（`accounting_reconciliation_runs`）には期間・件数・分類別
件数だけを残し、明細の中身は保存しない。

## 証拠欠落検出

米国注文について、申告州・請求先州・決済ID・注文IDつき同意ログ
（規約版を含む）・スクリーニング記録の有無を判定し、欠落注文を
一覧する。氏名・米国住所・カード発行国・購入時IP履歴は注文記録に
参照が未実装のため「未判定」として区別し、欠落と混同しない
（収集・参照形の確定は後続の所有）。JP 注文とテスト注文は対象外。
欠落時の販売可否は判断しない（検出のみ）。

## 7年保持と削除除外

- `retain_until`（`orderrecord.RetentionUntil`: 取引から6年と、米国は
  課税期間末＋2か月から7年の遅い方）が保持期限の正本。
  正本 §11 の式との差異: JP 注文にも6年が付き、米国式は
  「課税期間末日の翌日から2か月を経過した日を開始日とし7年」と
  実装の「2月末日から7年」で開始日の数え方が数日ずれるが、
  実装側が遅い側に倒れる範囲で保持は短くならない。
- migration 000261 のトリガで、`retain_until` 到来前の
  `order_records` 削除・保持期限の短縮・単位/イベントの直接削除を
  DB で止める。期限到来後の削除は通常どおり可能。
  `tracktalk.retention_delete='on'` はテスト後始末と期限到来後の
  運用削除専用の明示迂回で、本番コードは設定しない。
- 削除経路の棚卸し: 退会（`account.sql`）は投稿・プロフィール等のみで
  取引記録に触れない。権利行使削除伝播（A21、`privacyops`）は
  税務証拠を対象外とし、同意ログ定期削除（A24）も取引記録を消さない。
  管理削除経路に取引記録の削除はない。いずれもトリガが最終防衛になる。

## 記録補完（migration 000261、追加型のみ）

- `order_records`: `is_test` / `coupon_face_currency` / `base_currency` /
  `base_price_minor` / `display_rate_micros` / `display_rate_month` /
  `billing_state`。捕捉配線は `is_test`・請求先州・クーポン額面通貨を
  書く。基準通貨・表示レートは捕捉側に正本が無いため NULL のまま
  （遡及不能、未判定として扱う）。
- `order_record_units.refunded_at`: 返金確定時に単位を `refunded` へ
  進めて時刻を残す（従来は単位へ反映されていなかった）。
- `order_record_events`: `reason_code` / `sign` / `coach_id` /
  `basis_minor` / `due_on` と kind 追加（`chargeback` / `seller_tax` /
  `wise_fee` / `tax_payment`）。書き込み経路の新設は後続で、
  集計・照合は記録があれば拾う。
- クーポン発行・失効は注文に紐づかないため、既存の
  `commerce_coupon_events` / `coaching_coupons` を集計源とする
  （注文台帳へ無理に寄せない）。
