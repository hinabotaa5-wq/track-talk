# CM-00 横断基盤の界面契約

正本: [Issue #1681](https://github.com/hinabotaa5-wq/track-talk/issues/1681) の埋め込み仕様と2026-12-12運営者決定。
Go APIの `internal/commerce` を後続CM/US Issueが共有する。英国向け分岐は定義しない。

## 着手時の前提チェック

- 基準main: `346ef3078d15d876b61dd3175cda7228fdb575f6`（指定短縮SHA `346ef30`）。取得した現在mainも同じSHAで、対象差分なし。
- 構成: `apps/api` はGo API、`apps/web` はNext.js。既存の国内注文・日本円クーポンは `internal/httpx`、SQLは `queries` / `internal/db` にある。米国向けの本契約パッケージは未作成で、想定と食い違う既存契約なし。
- 追加対象: `apps/api/internal/commerce/{doc.go,contracts.go,state.go,coupon.go,clock.go,contracts_test.go,coupon_test.go,clock_test.go}`、本資料。
- migrationは不要。既存は6桁連番のup/downで、着手時の最大番号は `000236`。番号は確保しない。依存追加なし。

## 記録と呼び出し側の責務

`Record` はイベントID、冪等キー、理由コード、実行者種別・参照ID、サーバー記録時刻、関連返金・クーポン・税調整ID、訂正対象イベントIDを持つ。JSONのキーはコードのタグを正とする。時刻は実時間で扱い、永続化時はUTCのRFC3339に正規化する。画面表示は利用者・コーチそれぞれの現地時間とタイムゾーンを付ける。

記録は追記専用。訂正時は `reverses_event_id` と根拠参照を持つ別イベントを追加し、元の記録を更新・削除しない。IDと理由コードに氏名・メール・生年月日・健康情報などを埋め込まない。

本パッケージは副作用のない型・判定・イベントリデューサーである。HTTP、DB、決済事業者、通知処理を起動しない。アダプターはロックした状態を入力し、イベントの一意制約、残高・注文・容量の更新を同一トランザクションで確定する。外部処理は保存した冪等キーで実行する。同一下書きの複数Sessionは下書きIDで1注文へ集約し、二重Webhookは注文IDで排除する。

## テスト注文と販売入力

`Flag` は `Unknown=0`（欠落）、`No=1`、`Yes=2`。JSONの欠落はUnknownになる。未知値も許可扱いにしない。

`OrderFlags.IsTest` は全ての売上・紹介・容量・報酬集計の入力に引き継ぐ。各集計の前に `EligibleFor(Sales/Referral/Capacity/Reward)` を適用する。テスト注文・分類不明注文は全て除外する。容量には仮確保、同時枠、rolling、プレミアム未終端件数、全コーチ合計を含む。テスト注文フラグをクライアントに設定させない。

販売判定の入力契約は次の式。新規登録・購入に限り使用し、既存注文の履行・返金・サポートには適用しない。

`CanSell = (PurchaseSwitch == Yes) AND (ReleaseReady == Yes) AND (Tier1Stopped == No)`

購入スイッチの既定はOFF（未設定も販売不可）。`ReleaseReady` は後続Issueで確定する必須チェックの論理積。`RequiredFlagsReady` にバージョン管理された必須キー一覧と値を渡し、キー欠落・未知値・空一覧・重複一覧はUnknownとする。必須一覧のないまま、渡された値だけのANDで開放してはいけない。価格の本人申請・価格未定およびDMCA指定代理人登録を公開ゲートに追加しない。

## 単位・注文・返金

`UnitState` は下表の10種。`CanTransitionUnit` は表の辺だけを許可する構造検査である。`UnitTransition` に注文・単位IDと `Record` を付けて記録する。実行者の権限、遷移理由、品質期限、返金実行完了などの業務前提は呼び出し側で検査する。`terminal_before` はロックした単位から読み、クライアント入力を使わない。

| 仕様の状態 / 型 | 許可遷移先 |
|---|---|
| 未確定 / `Unconfirmed` | `AwaitingAnswer`, `Expired`, `CanceledBeforeStart`, `Unfulfilled` |
| 提出済み・回答待ち / `AwaitingAnswer` | `AnswerStarted`, `CanceledBeforeStart`, `Unfulfilled` |
| 回答開始済み / `AnswerStarted` | `Provided`, `Unfulfilled` |
| 提供済み / `Provided` | `QualityReview`, `RefundApproved`, `Provided`（申告期間満了） |
| 品質判定中 / `QualityReview` | `RefundApproved`, `Provided` |
| 返金承認済み・実行待ち / `RefundApproved` | `Refunded` |
| 失効 / `Expired` | なし |
| 開始前キャンセル / `CanceledBeforeStart` | `RefundApproved` |
| 不履行・返金待ち / `Unfulfilled` | `RefundApproved` |
| 返金済み / `Refunded` | なし |

終端は属性。失効・返金済みは終端、提供済みは延長を反映した品質申告期限を過ぎてから終端。品質判定中は終端にしない。期限ちょうどは期限内で、1秒超過は期限外。終端から通常遷移を許可しない。詐欺・二重請求の是正は別会計イベントとする。履行・品質・返金・報酬は単一の状態名で代用せず、それぞれの投影を併せて保存する。

`FixGroupFinalizedAt` は最初の提供済み／失効／開始前キャンセル／不履行・返金待ち時刻を固定し、品質判定・返金でも保持する。米国は終端ではなくこの確定属性で次グループ・まとめ判定を進める。

`FixProvisionCompletedAt` は全単位が提供済み・失効・開始前キャンセル・返金済みになった最初の時刻を固定する。品質判定中・返金承認済み・不履行などがあれば成立しない。品質申告期間の満了は待たず、後の品質判定で巻き戻さない。クーポンpending確定の起算に使う。単位未生成の未宣言注文は完了としない。

`OrderState`: 未宣言→進行中→注文終端、未宣言取消しは取消し・返金待ち→取消し・返金済み。宣言後は全額返金でも注文終端。注文終端の前提として全単位終端・返金・クーポン戻しの確定をアダプターで確認する。返金実行待ちは未終端10件に算入する。

`Refund` は金額（請求通貨の最小単位整数）・通貨・承認記録と実行記録を分離する。承認だけでは `awaiting_execution`、実行完了後に `completed`。返金額0は承認で完了扱い。`Complete` は同一実行記録の再送を許し、別の実行結果の上書きを拒否する。単位の `Refunded` への更新はこの完了を確認してから行う。承認より前の実行・負の金額は拒否する。

## クーポン仮確保と残高

`CouponLedger` は1クーポン・1通貨に対する不変スナップショット。保存済みの初期付与とイベント列から再構築する。初期付与後の総額を保ち、各バケットは負にならない。

| 操作 | 残高遷移 |
|---|---|
| `ConfirmPending` | pending → available |
| `ReserveCoupon` | available → reserved（reservation IDを固定） |
| `CommitCoupon` | reserved → consumed |
| `ReleaseCoupon` | reserved → available |
| `RestoreConsumed` | consumed → available（呼出元が確定した戻し額のみ） |
| `ExpireCoupon` | available → expired |
| `CancelCoupon` | available → canceled |

イベントIDと冪等キーは保存して保持する。同一イベントの再送は残高を動かさない。確定・解放は同じreservation IDと金額なら重ねても動かず、確定と解放の競合・金額変更・同一キーの異なる内容は拒否する。完了した予約IDも残し、遅れた確保再送で再確保しない。新しい予約には新しいIDを使う。失敗・検査中の変更は元スナップショットに影響しない。

有効期限・帰属・最低購入額・pending確定時期・戻し額の式・期限切れ時の再発行判定は、この原子的な残高移動を呼ぶ前に後続Issueが行う。期限切れの解放分を販売に使わせず、同一トランザクションで失効等へ移す。米国の確定条件は初期$6.50×2、最低P≥$20、有効期限6暦月。既存の国内日本円条件には適用しない。Tを含む請求総額は `A=P−C+T`、P=0の注文は作らない。

## 停止原因イベントと時計

`PauseEvent` は開始・終了・原因・注文・影響単位・サーバー記録時刻・実効時刻・通知時刻・根拠参照を記録する。対象単位ごとにinterval IDを持ち、単位IDなしは注文全体。終了イベントは開始と同一の注文・単位・原因・提出不能フラグを指定する。通知が後から完了した場合は通知の別記録をinterval IDで関連付け、既存イベントを書き換えない。

原因は容量満杯、プラットフォーム障害、翻訳障害、健康情報マスキング審査、Tier 1停止の5種。利用者都合・通常のコーチ多忙・時差・週末祝日は受け付けない。原則は検知記録時刻から解消記録時刻。遡及認定は運営者の根拠参照がある場合に限る。

`PausedDuration` はイベント列を再生し、指定区間・対象単位の停止区間の**和集合**を返す。注文全体の集計は単位間でも重複計上しない。未終了区間は評価時刻まで。重複イベントは無視し、対応する開始のない終了、別対象への終了、同一キーの改変は拒否する。`Elapsed` は実時間からこの和集合を引いて残り時間から再開する。

| 時計 | 運営側停止の適用 |
|---|---|
| 宣言240時間・提出720時間 | `prevents_submission=true` の提出不能区間、およびTier 1 |
| 回答48時間・品質申告14日 | 対象単位に影響する運営側停止区間 |
| クーポン有効期限 | Tier 1 |

時計の定数は実時間。提出停止は注文単位累積720時間**到達**で14日間の返金／再開選択、回答停止は累積72時間**超過**で不履行・返金待ち。上限判定、自動遷移、枠の保持／解放、翻訳・マスキングの優先規則は後続の状態機械が行い、本関数の結果を上限なしで期限へ加算しない。選択中は提出・回答・回答時計を止め、枠を保持する。法定取消期間には適用しない。

確認質問の回答時計停止（補足返信または72時間後に残りから再開）、チャージバックの全時計凍結（宣言・提出・回答・品質申告・品質判定・pending確定・クーポン有効期限）、選択期間の凍結は、運営側5原因の累積と区別する。後続Issueが別イベントとして管理し、自動遷移を抑止する。これらを利用者都合などの運営側原因として登録しない。

## テストの対応とスコープ

| Issueのテスト項目 | 自動テスト |
|---|---|
| 型・状態遷移が仕様表と一致 | `TestUnitTransitionSpecification`, `TestOrderTransitionSpecification`, `TestFinalizationAndTerminalAttributes`, `TestRefundApprovalIsNotExecution`, `TestRecordFormatAndValidation`, `TestUnitTransitionRecord` |
| テスト注文が売上・紹介・容量・報酬から除外 | `TestTestOrdersExcludedFromAllAggregations`（共通集計境界4種類を検査） |
| 仮確保・確定・解放が冪等 | `TestCouponReservationIdempotency`, `TestCouponBalancesAndConflicts` |
| 停止開始・終了・和集合 | `TestPauseEventsUnionAndResume`, `TestPauseOrderUnionAndClockApplicability`, `TestPauseInvalidEventsAndRetrospectiveEvidence`, `TestRealTimeDeadlineBoundaries` |
| 入力フラグ不足で販売不可 | `TestSaleInputsFailClosed` |

本Issueは先行する界面契約である。既存国内注文への接続、DB永続化アダプター、実決済・返金・税計算、米国公開チェック一覧の確定、容量予約の実DBロック、画面・翻訳・通知・タイマー実行は後続Issueの実装範囲。本PRでは既存経路を変更しない。英国開放、価格決定の変更、プレミアム6本の変更、規約・仲裁・DOB保存・健康情報表示の変更も行わない。マージ・デプロイは行わない。
