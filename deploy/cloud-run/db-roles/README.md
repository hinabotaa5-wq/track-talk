# DB ユーザーの用途別分割（ops #147）

現行の棚卸し（2026-12-17、基準 main `b3ad3113`）:

| 実行主体 | 接続の参照名 | ロール | 現行権限 |
|---|---|---|---|
| 公開 API | `DATABASE_URL` | `track_talk_api`（運営者作成済み） | テーブル別 DML（migration で付与）、BYPASSRLS |
| db-migrate ジョブ | `DATABASE_URL`（所有者ロールの秘密） | マイグレーション所有者 | DDL 可 |
| payment-counts | `DATABASE_URL`（バックアップと共用） | バックアップ用 | 読み取り＋バックアップ相当 ← 分割対象 |
| db-backup | `DATABASE_URL`（`track-talk-db-backup-url`） | バックアップ用 | pg_dump 相当 |
| monthlyrates | `DATABASE_URL`（`DATABASE_SECRET_REF` で指定） | 指定次第 | 月次レート2テーブルへの書き込み |
| 大会インポート3種 | `DATABASE_URL` | 指定次第 | 大会3テーブルへの書き込み |
| identity 系 | `IDENTITY_*` | 専用ロール | 本件の対象外（触らない） |

`roles.sql` は冪等な権限付与テンプレートで、値を含まない。新規ロール
`track_talk_counts_ro` / `track_talk_monthly_rates` / `track_talk_imports` を作り、
対象テーブルだけに権限を付け、将来テーブルへのデフォルト権限
（API へ DML、集計へ SELECT）をマイグレーション所有ロール基準で設定する。
機微なテーブルを新設する migration では、同じ migration 内で対象ロールから
REVOKE すること。

本番適用（ロール作成・値の設定と保管・秘密の差し替え・切り戻し）は運営者
セッションのみ。手順の正本は ops リポジトリの
`records/db-role-split-design-20261217.md`。

検証: `TEST_ADMIN_DATABASE_URL=<使い捨てローカルDB> python3 -m unittest deploy/cloud-run/db-roles/test_roles.py`
