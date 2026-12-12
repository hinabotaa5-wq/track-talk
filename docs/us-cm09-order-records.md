# CM-09 支払い・返金・取引記録の通貨スキーマと記録捕捉

Issue #1690。注文ID単位記録・計上式・前受金・TTM換算の土台。
英国要件の回答ファイル90日保持は米国では適用しない（矛盾C-13は米国側確定）。

## スキーマ（migration 000240、暫定番号）

マージ順は CM-02 → CM-04 → CM-09 を想定し、000237（CM-01）・000238（CM-02）・
000239（CM-04）の次として 000240 を使う。番号確定はマージ直前に一本化する。
payment-counts の `EXPECTED_MIGRATION` は 240 へ同期済み。

- `order_records`：注文1件1行。契約日時・申告居住国／州・コーチ・商品・
  請求通貨・P（price_minor）・C（coupon_minor）・税率（bps）・税額・
  A（charged_minor、CHECK で A = P − C + T）・クーポンID・決済ID・
  チェックアウトID・状態・保持期限（retain_until）。
- `order_record_units`：プレミアムの単位ごとの前受金。重みと配分額
  （税抜売上 P − C の配分）、状態 pending／delivered／expired／refunded、
  売上振替日時。
- `order_record_events`：追記専用台帳。payment／delivery／expiry／refund／
  coupon_return／tax_adjustment／coach_reward／stripe_fee／fx_difference／
  payout を分離し、相殺しない。各行に計上日・通貨・額・適用TTMレート・
  円換算額・StripeオブジェクトID・受領円額を持つ。payment／refund は
  StripeオブジェクトID必須で、(kind, stripe_object_id) の一意索引により
  二重記録を防ぎ、Stripe明細と照合できる。

金額は全て請求通貨の最小単位の整数（JPYは円、USD／GBPはセント／ペンス）。

## 計上式（internal/orderrecord）

- 分離：粗売上 P、クーポン値引き C、税抜売上 P − C、税預り金 T、請求 A。
  クーポン値引きは一度だけ引く。コーチ報酬は別費用（coach_reward）で、
  売上・税・手数料と相殺しない。
- 前受金：プレミアムは単位配分（重み＝グループ本数、まとめ＝1、分母7が
  標準形）を累積 round-half-up で分け、合計が税抜売上に一致する。提供・
  失効確定で売上へ振り替え、返金は前受金残高から取り崩す（振替済み単位の
  返金は売上から戻す）。
- 円換算：計上日のTTMのみ。`rate_source = 'ttm'` をDBのCHECKとドメイン
  検証の両方で強制し、月次レート（CM-01、価格決定用）は会計レートとして
  記録できない。換算は整数演算の round-half-up。
- 照合：`Reconcile` が台帳の payment／refund 行と Stripe 明細行を
  オブジェクトID・種別・通貨・額で突き合わせ、不一致IDを返す。

## 保持期間（§9）

注文・決済・返金・クーポン・会計記録は取引日から少なくとも6年。
米国税記録は課税期間終了後2か月経過日から7年で、長い方を
`retain_until` に記録する（`orderrecord.RetentionUntil`）。
削除実行時は実行者・対象・方法・完了日時を別途記録する（運用側）。

## スコープ外・後続

- 既存の決済・返金フローへの捕捉配線（Stripeドル課金 US-04、sales tax
  US-02／US-03 の確定後にアダプタとして接続する）。本Issueはスキーマと
  計上基盤まで。
- 返金配分そのものは CM-06、報酬額の確定は CM-07 が正。
- 英国向け実装はしない。
