# CM-05 クーポン基盤

正本: [Issue #1686](https://github.com/hinabotaa5-wq/track-talk/issues/1686) の埋め込み仕様（§5.3 クーポン骨格、§11.2 米国実値）と2026-12-12運営者決定。英国向け分岐は定義しない（英国開放は後回し）。

## 着手時の前提チェック

- 基準main: `346ef30`（起票時点）。着手時のmainは `c2c7538`（PR #1711 公開ページ、Web 15ファイル）で、クーポン対象ファイル（`internal/httpx/coaching_coupon.go`、`coaching_referral.go`、migration 000235/000236）は不変のため続行した。
- 依存: CM-00 #1681（PR #1708、`internal/commerce` 界面契約）、CM-01 #1682（PR #1709、月次レート）、CM-02 #1683（PR #1712、基準価格）。いずれも未マージのため、本ブランチは CM-02 ブランチを土台に CM-00 ブランチをマージした stacked 構成。PRのbaseは CM-02 ブランチとし、差分には CM-00 の9ファイルが含まれる。#1708 マージ後に付け替えると差分は本Issue分だけになる。
- 既存の国内クーポン（¥1,000×2、最低¥3,000、期限6か月、本人のみ、1申込1枚、既存¥2,000×1枚はそのまま有効）は `internal/httpx` と DB 関数 `coaching_grant_referral` で稼働中。本Issueでは既存経路を変更せず、米国フローと将来の国内移行が共有する判定層を `internal/commerce/referral_coupon.go` に実装した。migrationはなし（先行PRの 000237/000238/000239 と衝突なし）。新規依存なし。

## 実装した判定

| 仕様 | 実装 |
|---|---|
| 紹介帰属90日 | `Attribution.CountsPurchase`。登録から90日以内（境界ちょうどは内）、自己紹介は数えない。新規アカウントのみ帰属を記録するのはアダプタの責務 |
| ペア成立・pending発行の冪等 | `ReferralProgram.AddCount`。カウントID・注文IDの再送は既存ペアを返し二重発行しない。冪等キーは「紹介者ID＋ペア連番」。3人目以降は次ペア、余りは12か月繰越し（超過分は失効しペアしない）。クーポン利用注文はカウント拒否 |
| 使用可能化 | `EvaluatePair`。2件とも提供完了＋品質申告14日経過＋提供済み単位1つ以上で2枚同時。取消し・提供0件の注文はカウントから外してペア解消、残り1件は当初の購入日から12か月期限のまま繰越しへ戻り、次カウントと即ペアする |
| 米国額面式 | `USCouponTerms(rate)`。合計 = max($2, min($1単位half-up(¥2,000÷記録レート), $20))、1枚は半額。初期レート160で $6.50×2。最低利用 P≥$20.00 固定（$19.99不可/$20.00可）。整数演算のみ |
| 国内額面 | `JapanCouponTerms` ¥1,000×2・P≥¥3,000。`LegacyJapanCouponTerms` 既存¥2,000×1枚・P≥¥3,000・期限は発行時条件のまま |
| 見積・利用条件 | `Coupon.EstimateUse`。1注文1枚、本人のみ、同通貨のみ、最低額は税Tを含まないPで判定。割引 C = min(残高, P)、超過分は残高に残る。請求総額 A=P−C+T は呼び出し側 |
| 仮確保30分 | `Reserve` / `Commit` / `Release` / `ExpireReservation`。確保ID・注文・金額の再送は冪等、競合する確保は拒否。30分境界ちょうどは確保中、超過で自動解放。確保中に失効した残高は復活しない |
| 有効期限 | 使用可能化から6暦月、応当日がない月は月末日、失効時刻はJST 23:59:59（`AddCalendarMonths`）。期限ちょうどは有効 |
| 居住国変更の時計停止 | `StartClockStop` / `EndClockStop` / `EffectiveExpiry`。通貨不一致期間は時計停止、通算上限12か月（往復してもリセットしない）。上限到達後は国外居住中でも時計が進む。州別制限が未確定の間は `ExpirySuspended` で失効・相殺を止める |
| 相殺・戻し | `RestoreOffset`。返金エンジン（CM-06）が確定したクーポン原資分を残高へ戻す。額面を超えず、既存¥2,000を減額も増額もしない。失効後の戻しは失効として返し、出し直し（運営者・コーチ都合）は `ReissueExpired` が同額面・6か月で発行 |
| 使用可能化後の紹介元返金 | `OnSourceRefundAfterActivation`。未使用クーポン1枚を失効させる（§11.2）。使用済みは回収しない（不正はアダプタ側） |
| アカウント閉鎖 | `CloseAccountCoupons`。未使用・pendingを失効。法定取消・品質返金で戻る分の現金振替は呼び出し側 |

残高の原子的な移動は CM-00 の `CouponLedger`（pending→available→reserved→consumed/available、expired/canceled）が担い、本判定層はその前段の可否・金額・時期を決める。

## テストの対応

| Issueのテスト項目 | 自動テスト |
|---|---|
| 紹介帰属90日・ペア成立・pending発行が冪等 | `TestAttributionWindowAndPairIdempotency` |
| 提供完了＋14日経過で2枚同時に使用可能化 | `TestPendingActivationAfterProvisionPlus14Days`、`TestPendingDissolutionReturnsSurvivor` |
| 米国初期額面$6.50×2、最低P≥$20（$19.99不可/$20.00可） | `TestUSCouponFaceAndMinimum` |
| 1注文1枚・本人のみ・同通貨のみ | `TestCouponUseRestrictions` |
| 仮確保30分の確保・消費・解放 | `TestReservationHoldCommitRelease` |
| 居住国変更時の時計停止が通算12か月上限で止まる | `TestResidenceChangeClockStopCap` |
| 既存¥2,000クーポンがそのまま有効 | `TestLegacyCouponRemainsValid`、`TestCouponExpiryCalendar` |

## スコープ外・残課題

- DB永続化アダプタ（帰属・ペア・クーポン・時計停止区間の保存、所有者ロック、冪等キーの一意制約）、HTTP接続、Checkout Session作成との連動、期限前通知、失効バッチの定期実行は後続Issue（US-04 Stripeドル課金、US-11 開放判定）の接続範囲。本PRでは既存国内経路を変更しない。
- 紹介不正（同一人物・複数アカウント）の検知、理由・証拠の記録、異議申立期間の運用はアダプタ・運用側。判定層は自己紹介とクーポン注文の除外のみ行う。
- クーポン原資・負担上限の経済性確認（§13）は開放判定側。
- マージ・デプロイは行わない。先行PR #1708/#1709/#1712 のマージ後にmainへ付け替えてCI再確認が必要。

## A06 永続化アダプタ (2026-12-13)

- migration 000244 で帰属・カウント・ペア・クーポン・時計停止区間・追記イベントの表を追加した (追加型のみ)。既存国内クーポン (`coaching_coupons` / `coaching_grant_referral`) は移行せず並走し、JPY/USD は `currency` で分離する。米国条件は $6.50×2・P≥$20・6暦月 (初期レート160)。
- アダプタは `apps/api/internal/httpx/commerce_coupon.go`。判定は `commerce.ReferralProgram` / `commerce.Coupon` をスナップショット復元 (`referral_program_snapshot.go`) して呼び、紹介者・クーポン行ロック下でスナップショットと冪等イベントを同一トランザクションで書く。
- Checkout 連動は仮確保30分 (`reserveCommerceCoupon`)・消費 (`commitCommerceCoupon`)・解放 (`releaseCommerceCoupon`) を A08 が呼ぶ。失敗時に残高は消えず、二重消費は確保ID・イベント冪等キーで防ぐ。返金相殺の戻しは A12 が `restoreCommerceCouponOffset` を呼ぶ。
- tick (`runCommerceCouponTick`) が仮確保の自動解放・失効・期限前通知 (30日前/7日前、既存チケット通知と同じ刻み、ベル書き込みのみで実メール送信なし) を行う。居住国変更の時計停止は `setCommerceCouponClockStop` が区間を保存し、実効期限で失効・通知を判定する。
