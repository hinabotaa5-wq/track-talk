# DB 制約と参照 ID（migration 000219）

金額は円の整数。CHECK は `NOT VALID` で追加し、その後で既存行を検証する。これまで省略できた金額は NULL のまま扱う。

| 列 | 境界 | コード上の根拠 |
| --- | --- | --- |
| `coaching_contracts.price_yen` | 正数 | `CreateCoachingContract` が有料の公開プランまたは検証済みの相談提案の価格を写す |
| `coaching_contracts.support_refund_amount_yen` | 正数 | `PrepareSupportRefund` は返金が正額のときだけ呼ばれる |
| `coaching_contracts.travel_fee_yen` | 0〜100,000 | `SaveInPersonPlan` の入力範囲と既定の 0 を引き継ぐ |
| `coaching_absence_extensions.price_yen` | 正数 | 不在申告時の契約価格の写し |
| `guardian_notices.amount_yen` | 0 以上 | 購入通知の金額。購入以外の通知では NULL |
| `minor_purchase_declarations.amount_yen` | 0 以上 | `recordPurchaseNotice` が実際の負担額を記録する。割引などで 0 円になり得る |
| `guardian_consent_events.self_pay_limit_yen`、`previous_self_pay_limit_yen` | 正数 | `parseSelfPayLimit` が受け付ける正額と直前の設定の写し。対象外イベントでは NULL |

通知ジョブの種別は `enqueuePostNotification` の呼び出し元と、コーチ審査および `writeNotificationJob` が扱う種別に揃えた。個人情報の同意の種別は `overseasConsentKind` の `overseas`。

| 列 | 親の削除時の扱い |
| --- | --- |
| `review_requests.requested_coach_id` | 指名先と名前の写しを残す。指名先を NULL にすると `coach.sql` の期限切れ処理が割り当て待ちに変わるため FK は付けない |
| `review_feedbacks.coach_id` | 返却時の担当コーチ。感想の削除は依頼への `request_id` の FK が担う。担当の控えには FK を付けない |
| `coach_prices.application_id` | 価格は有効なまま元申請への参照だけ NULL にする。価格の取得・適用処理は元申請の存在を要求しない |
| `coaching_messages.review_submission_id` | 元の動画メッセージが消えたら参照だけ NULL にする。Web の「この動画への回答」リンクが消え、回答本文は残る |
| `coach_refund_applications.earning_reference_id` | 報酬が消え `earning_id` が NULL になっても照合できるよう、元の ID を記録し続ける。参照の役割は `earning_id` の FK が担う |
| `reports.target_id` | `target_type` により参照先が異なる。対象削除後の通報を保持するため FK は付けない |
| `injury_group_stage_log.note_id` | この記録自身の一言を公開するときの ID。既存の UNIQUE が識別を担う |
