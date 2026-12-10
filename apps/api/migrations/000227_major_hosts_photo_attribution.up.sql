-- #1553 開催都市写真（Wikimedia Commons）の作者・ライセンス・出典。
-- image_url と組で入れ、組で残し、組で空にする（UpsertMajorHost）。
-- 既存行は空のまま（推測で埋めない）。デプロイ後に Imports の major-hosts を手動実行して埋める。
-- 空のあいだ Web は写真を出さない（fail closed）。
ALTER TABLE major_hosts
    ADD COLUMN image_author text NOT NULL DEFAULT '',
    ADD COLUMN image_license text NOT NULL DEFAULT '',
    ADD COLUMN image_license_url text NOT NULL DEFAULT '',
    ADD COLUMN image_source_url text NOT NULL DEFAULT '',
    ADD COLUMN image_title text NOT NULL DEFAULT '';
