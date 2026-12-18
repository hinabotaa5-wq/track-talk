# CI 失敗の測定と分類（本体 #1977）

CI が落ちて直して push し直す往復を減らすために、まず往復の回数と原因を数えられるようにする。ここはその数え方・分類・記録の正本。

## 測り方

`scripts/ci-failure-report.py` を使う。GitHub の読み取り（`gh api` の GET）だけで動き、認証は gh に任せる（トークンは読まない・出さない）。

```bash
python3 scripts/ci-failure-report.py              # 直近30件のマージ済み PR（Markdown の表）
python3 scripts/ci-failure-report.py --limit 50
python3 scripts/ci-failure-report.py --format tsv  # 表計算に貼る形
```

PR ごとに出す値：

| 列 | 意味 |
|---|---|
| 初回CI | PR の最初の push で、どれかのチェックが failure／timed_out になったか |
| 初回の失敗ジョブ | 最初の push で落ちたチェック名 |
| push 回数 | PR の head として CI が走ったコミットの数（GitHub Actions の pull_request 実行の head_sha）。main の取り込みで入った他 PR のコミットは数えない |
| 再push | push 回数 − 1。**main の取り込み（直列マージの追随）も含む**ので、修正の往復だけを見たいときは次の列を見る |
| 失敗した push | failure を含んだ push の数（＝修正の往復の回数） |
| 全緑まで（分） | 最初の push の CI 開始から、必須チェック6件（api・e2e・secrets・semgrep-cloud-platform/scan・web・vault-export）が同じコミットで全部 success になるまで |

`dependabot-merge` は数えない。同名チェックを再実行したときは、最後に終わった結果を採る。

## 失敗の分類タグ

失敗した push ごとに、原因を次のどれか1つに分類する（複数当てはまるときは、直した場所で決める）。

| タグ | 意味 | 例 |
|---|---|---|
| `pin` 版ピン追随漏れ | `EXPECTED_MIGRATION`・同意版・翻訳版などの固定値を、変更に合わせて上げ忘れた | #1369（3か所中1か所だけ上げた） |
| `table` 固定表追随漏れ | 連絡先ガード表など、網羅を強制する表への登録漏れ | 新しい書き込みルートを `contact_guard_routes_test.go` に足し忘れた |
| `env` ローカル環境差 | ローカルでは DB なしでスキップ、所有者ロールで動くなど、CI との条件差で初めて落ちた | DB 必須テストがローカルで `t.Skip` されていた |
| `olddb` 旧版DB前提 | 旧い版の DB を作って検証するテストが、後の migration の列・表を読んで壊れた | #1973、#2015（`TestWithdrawAPIGrantsMigration`） |
| `wave` 並行波及 | main が進んだ・積み上げの土台が落ちた・migration 番号の取り合い | 2026-12-12〜13 の積み上げ24件 |
| `flaky` 不安定テスト | 同じコミットの再実行で通る。原因が特定できるまでこのタグ | Stripe テストモードの画面操作 |
| `external` 外部障害 | Docker Hub・GitHub・Stripe など、外部サービスの障害 | |
| `bug` 実装バグ | 変更そのものの誤り（テストが正しく検知した） | |

`flaky` と `external` は「再実行で通った」だけでは付けない。同じコミットで一度だけ再実行し、ログで外部要因を確かめてから付ける。

## 版ピン・固定表の棚卸し（#1977 フェーズ2、2026-12-18）

`pin` を減らすため、手で書き写していた固定値を「正本から導く」形に変えた。残しているものは、意図して止める理由があるものだけ。

| 対象 | 正本 | 扱い |
|---|---|---|
| payment-counts の想定版 `EXPECTED_MIGRATION` | `apps/api/migrations` の最大番号（`scripts/latest-migration.sh`） | `counts.py` から数字を消し、ビルド時に `--build-arg` で焼き込む。migration を足しても手作業なし。版が無いイメージは終了コード2で止まる（本番の安全側の挙動は不変） |
| httpx の `counts.py` 文字列検査（2か所） | 同上 | 「数字が直書きされていない・Dockerfile と workflow が正本から渡している」検査に置き換え |
| `test_counts.py` の `286` 固定 | 同上 | migrations の最大番号との照合に置き換え。CI（vault-export ジョブ）でも流すようにした |
| 3文書の同意版（API の結合テスト） | `document_consent.go` の定数 | `httpx.CurrentDocumentVersionsForTest()` から導く。API と Web の一致は `TestDocumentConsentVersionsMatchWeb` が引き続き見る |
| 3文書・海外提供の同意版（Web `register/page.test.ts`） | `lib/document-consent.ts`・`lib/overseas-consent.ts` | 定数の import に置き換え |
| 連絡先ガード表の件数 `27`／`158` | ルート表そのもの | 件数の手固定をやめた。網羅（全書き込みルートがどちらか一方の表にある・表の行がルートにある）は従来どおり強制し、失敗文に「どの表へ足すか」を出す |
| 規約・プライバシー表示の版（Web `terms/page.test.tsx`・`privacy-policy-display-alignment.test.tsx`） | — | **意図して残す**。「この PR では同意版を上げない」ことを止めるためのピンで、版上げは運営者判断（全員再同意に関わる）なので、上げるときに手で直すのが正しい |
| 旧版の同意値（`terms-2026-12-04` など、409 を確かめる側） | — | 過去の値そのものが検査対象なので残す |

## 記録の置き場所

下の「記録」に、失敗した push を1行ずつ足す（PR・コミット・ジョブ・タグ・一言）。月に一度か、まとまった作業の前後で `ci-failure-report.py` を流し、要約（初回失敗率・再push・全緑までの時間）を「測定の履歴」に残す。

## 測定の履歴

### 2026-12-18（#1977 フェーズ0、直近30件 #1956〜#2016）

- 初回 CI の失敗率：9/30（30%）
- 再 push：平均 1.53・中央値 1・最大 6（main 取り込みを含む）
- 全緑までの時間：中央値 19分・最大 139分

## 旧版DB前提テストの棚卸し（#1977 フェーズ3、2026-12-18）

`olddb` の原因は「旧い版の DB に、最新の schema 向けに書かれた現行の sqlc クエリを流す」テストだった。生の SQL で当時の表だけを触るテストは、後の migration で列が増えても壊れない。

| テスト | 旧版で流すもの | 扱い |
|---|---|---|
| `TestWithdrawAPIGrantsMigration`（201→202） | 退会の現行クエリ一式 | 手書きの除外リスト（`laterSchemaRead`）をやめ、SQLSTATE 42703／42P01／42883（後の版の列・表・関数が無い）で自動判定。版202の退会はステップごとのセーブポイントで流す。検証の中心の書き込み（`withdrawCoreStep`）は飛ばさず、無いエラーなら「どこへ列の準備を足すか」を出して落ちる |
| `TestStorageCleanupSupportGrantsMigration`（199→200） | cleanup の削除4文 | 4文とも検証の中心なので飛ばさない。無いエラーのときは失敗文に準備を足す場所を出す |
| そのほかの旧版テスト（`abolish_nickname`・`coaching_referral_*`・`coaching_upgrade`・`support_*`・`review_subject_description` など） | 当時の表への生 SQL | 後続の列追加では壊れないので変更なし |
| `post_translation_test.go` の `CREATE TABLE posts(id)` | 一時スキーマで単一 migration を当てる最小の土台 | 参照する列が `id` だけなので残す。auth スキーマの `CREATE TABLE`（Supabase 側の表の代役）も対象外 |

共通の判定は `internal/migrate/old_schema_test.go`（`laterSchemaError`・`laterSchemaHint`）。新しく旧版DBで現行クエリを流すテストを書くときは、これを使う。

## 記録

| PR | ジョブ | タグ | 一言 |
|---|---|---|---|
| #2015 | api | `olddb` | 版201の隔離 DB で `WithdrawBlockers` が版247の `commerce_us_checkouts` を読んで 42P01 |
| #2010 | e2e（checkout-usd） | `bug` | 居住地申告から24時間の待ちを足したのに、E2E のシードが申告直後のままだった |
| #1973 | api | `olddb` | `TestWithdrawAPIGrantsMigration` の検証文が後続 migration の列を前提にした |
| #1971・#1974・#1978・#1958・#1975・#1976・#1968・#2007 | 表を参照 | 未分類 | フェーズ0の時点ではログを遡っていない。分類したらここに書き足す |
