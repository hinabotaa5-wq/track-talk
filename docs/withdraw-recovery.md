# 退会後の削除失敗から回収する

`DELETE /v1/me` はアプリのデータ削除を確定してから Supabase Auth の認証ユーザーを削除します。Auth だけ失敗すると API は 200 と `{"auth_deleted": false}` を返し、Web は残った認証ユーザーについて案内を表示します。

## Auth 削除失敗のアラート

Cloud Logging のログベースのアラートを運営者が設定します。対象は Cloud Run サービス `track-talk-api`（asia-northeast1）です。

```
resource.type="cloud_run_revision"
resource.labels.location="asia-northeast1"
resource.labels.service_name="track-talk-api"
textPayload:"auth user remains after account purge"
```

API の slog はテキスト形式です。JSON 形式に切り替えた場合は `jsonPayload.msg="auth user remains after account purge"` で照合します。1件でも一致したら運営者のメールに通知します。

`supabase service role key is not set; auth user was not deleted` の WARN が出た場合は、先にサービスロールキーの設定を確認します。この WARN は上のアラートから独立しています。

## 手動回収

1. ERROR ログの `user_id` と対象の Supabase プロジェクトを確認します。
2. 下記の読み取り専用 SQL を実行し、退会が確定済みで、明示的な削除対象が残っていないことを確認します。`user_id` はログの UUID に置き換えてください。退会の記録が無い場合や対象行が残る場合は、Auth の削除を止めて調査します。

   ```sql
   WITH target AS (SELECT '00000000-0000-0000-0000-000000000000'::uuid AS id)
   SELECT
       EXISTS (SELECT 1 FROM deleted_accounts d WHERE d.id = t.id) AS withdrawal_recorded,
       EXISTS (SELECT 1 FROM profiles p WHERE p.id = t.id) AS profile_remains,
       EXISTS (SELECT 1 FROM coach_profiles c WHERE c.profile_id = t.id) AS coach_profile_remains,
       EXISTS (SELECT 1 FROM posts p WHERE p.author_id = t.id) AS post_remains,
       EXISTS (SELECT 1 FROM comments c WHERE c.author_id = t.id) AS comment_remains,
       EXISTS (SELECT 1 FROM reports r WHERE r.reporter_id = t.id) AS report_remains,
       EXISTS (SELECT 1 FROM practice_applications a WHERE a.user_id = t.id) AS application_remains,
       EXISTS (SELECT 1 FROM practice_ratings r WHERE t.id IN (r.rater_id, r.ratee_id)) AS rating_remains,
       EXISTS (SELECT 1 FROM coaching_contracts c WHERE t.id IN (c.coach_id, c.requester_id)) AS contract_remains
   FROM target t;
   ```

   確認対象は `purgeAccount`（`apps/api/internal/httpx/account.go`）の削除対象と、プロフィール連動で消える選手側の契約です。保持対象の保護者同意・文書同意・未成年購入宣言・決済や精算の証跡は保持方針に従います。
3. Supabase の Authentication → Users または管理 API で、照合した UUID の認証ユーザーを削除します。認証ユーザーがすでに見つからない場合は回収済みと扱います。
4. 認証ユーザーが存在しないことを確認し、対応結果を ops に記録します。

## Cloudinary の回収

退会で参照が消えた写真・動画は、アプリのデータ削除と同じトランザクションで `cloudinary_retirements` に記録し、対応する `cloudinary_uploads` の発行記録を削除します。現在も参照されている資産は保護します。

Cloudinary の実体は退会時のバックグラウンド処理で即時削除を試みます。再試行後の最終失敗は `cloudinary cleanup failed after retries` または `cloudinary coaching video delete failed after retries` の WARN で確認できます。Cloud Run の応答後の CPU 配分はこの即時経路の完了率に影響します。

日次の storage cleanup がその受け皿です。Cloudinary 上で作成から7日を過ぎた候補を並べ、未使用を確認して1回につき最大10件を削除します。
