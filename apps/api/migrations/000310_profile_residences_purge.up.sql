-- 退会済みユーザーの居住国・州の申告を残さない（#2349）。
-- profile_residences は FK も退会時の削除経路もなく、退会済み UUID に紐づいたまま
-- 無期限に残っていた。申告は登録・購入時点の適格判定にだけ使い、取引時点の値は
-- order_records・commerce_us_checkouts・age_assessments の declared_* に写してあるので、
-- 退会後に残す目的がない。
--
-- profiles への FK（ON DELETE CASCADE）は付けない。メール登録の before-user-created フック
-- （storeRegistrationResidence）が profiles 行の作成前に申告を書くため（日本申告では
-- profiles をそもそも作らない）、FK を付けると登録が壊れる。代わりに退会のトランザクション
-- （purgeAccount の DeleteProfileResidenceForUser）で明示的に消す。

-- 1. 退会の実行ロールが申告を消せるようにする。
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT DELETE ON TABLE public.profile_residences TO track_talk_api;
    END IF;
END
$$;

-- 2. 既存の退会済み分を掃除する。deleted_accounts にある UUID だけを消す。
-- profiles にも deleted_accounts にもない行（登録フック後に profiles 未作成のまま、など）は
-- 登録途中の行と区別できないので消さない。
DELETE FROM profile_residences r
USING deleted_accounts d
WHERE d.id = r.user_id;
