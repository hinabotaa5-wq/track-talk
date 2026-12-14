# TTM（仲値）手動取込と円換算イベント記録

Issue #1754 §5-2。会計円換算は計上日の TTM（三菱UFJ銀行公表の仲値）
のみを使い、表示用月次レート（日銀、docs/us-cm01-monthly-rate.md）は
会計に使わない。

## 運営者判断（2026-12-14、推奨案で確定）

- 取得方式: 運営者が公表値を CSV で手動取込する。自動取得
  （スクレイピング）と課金 API は使わない（無料前提、利用条件未確認の
  自動取得をしない）。
- 出力形態: 管理 API（JSON）と CSV の両方。
- CSV 範囲: 個人情報を含めない。取込・出力とも通貨・公表日・仲値・
  出典のみで、氏名・住所・決済IDは含めない。

## 取込手順（週1回程度、米国販売開始後は公表日に合わせて）

1. 三菱UFJ銀行の公表仲値を確認し、USD / GBP の値を CSV にする。

   ```csv
   currency,published_on,rate
   USD,2026-12-11,155.50
   GBP,2026-12-11,207.13
   ```

2. 管理者トークンで取り込む。

   ```text
   POST /v1/admin/ttm-rates/import   (Content-Type: text/csv、本文が CSV)
   ```

   - 同一公表日の同値は冪等（duplicates として数える）。
   - 既存値と異なる値は上書きせず 409 で取込全体を止める。公表値の
     訂正が必要な場合は、値を確認してから運営者が判断する。
   - 未来日の公表日、USD/GBP 以外、範囲外レート（1円以下・1000円以上）
     は受け付けない。
3. 未記録イベントを再記録する。

   ```text
   POST /v1/admin/ttm-rates/backfill
   GET  /v1/admin/ttm-rates          (一覧と missing_events 件数)
   GET  /v1/admin/ttm-rates/export   (CSV 出力)
   ```

## 適用規則

- 計上日は JST の暦日。公表日が計上日以前で最も新しい値を適用し、
  休日・公表なし日は直近公表日値を使う。適用した公表日は
  order_record_events.ttm_published_on に残る。
- 直近公表日が計上日の14日より古い場合は適用しない（古い値を黙って
  使わない）。その間のイベントは記録されず、payment-counts の孤児検出と
  GET /v1/admin/ttm-rates の missing_events で漏れとして見える。
  取込後に backfill で payment / delivery / expiry を再記録できる。
- 返金系イベント（refund / coupon_return / tax_adjustment）は台帳外から
  一意に再構成できないため backfill 対象外。TTM 取込後の新規返金は
  通常どおり記録される。
- JPY イベントはレート1固定で、公表日は記録しない。

## 残件（Issue #1754 の他項目）

月次・暦年集計出力、記録項目の残り補完、証拠欠落検出、月次照合の
実装は本接続の範囲外で、Issue #1754 に残る。
