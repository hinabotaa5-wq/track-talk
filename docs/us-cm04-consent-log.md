# CM-04 同意ログ汎用化と年齢判定記録の分離

Issue #1685。米国開放の共通基盤。

## 同意ログ（consent_logs）

区別（kind）・版（version）・言語（language: ja/en）・日時（consented_at）・
申告値（declared_value jsonb）・判定結果（judgment_result）・注文ID（order_id）を
1行で残す汎用ログ。既存 document_consents は文書同意ゲート用に残し、
migration 000239 で過去行を consent_logs へ写す。文書同意の記録時は
両方へ書く（言語はクライアントが送った場合のみ記録し、不明な場合は NULL）。

## 年齢判定記録（age_assessments）

同意ログとは分離して、申告国・州、基準年齢、判定結果（adult/underage）、
確認方法（self_declared_dob）、規約版、判定日時だけを残す。
生年月日の実値は列自体を持たず、判定の瞬間だけ一時処理する。
基準は米国18歳（AL・NEは19歳、MSは21歳）、日本18歳。
これは自主的な安全側基準であり、法的に必須であるかのように説明しない。

基準未満で止めた場合はアカウントを作らず、メールアドレスも受け取らない。
再入力は同一識別子（セッションCookieとIPアドレスのHMACハッシュの組）で1回まで、
2回目以降は24時間受け付けない。識別子ハッシュは24時間で削除する
（DeleteExpiredAgeAssessmentIdentifiers。実行ジョブへの組み込みは後続Issue）。

## API

- `POST /v1/age-assessments`（登録前）: country / state / date_of_birth。
  成人は200、基準未満は422 `age_below_threshold`、再入力上限は429。
- `POST /v1/me/consents/residence`（ログイン必須）: 居住国・州の変更時に
  変更先の規約・プライバシー同意（現行版）と年齢判定を新たに取得する。
  基準未満なら同意を記録せず変更を認めない。
- `POST /v1/me/consents/documents`: 任意の language を受け取り汎用ログへ残す。

居住国の収集・保存と登録フローへの組み込みは US-01 の範囲。
