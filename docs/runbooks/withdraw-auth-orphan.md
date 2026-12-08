# 退会の失敗経路の回収（本体 #1422）

退会（`DELETE /v1/me`）は、データの削除をコミットしたあとで Supabase Auth の認証ユーザーを消す。
この順番なので、失敗したときに残るのは「データが消えて認証ユーザーだけが残る」（孤児）か、「Cloudinary のファイルが残る」のどちらか。
運営者決定（2026-12-08）で、孤児は**ログベースのアラートで検知して手動で回収**する（自動削除ジョブは作らない）。
ファイルは**回収テーブル（`cloudinary_retirements`）経由**で消す。

## 1. 孤児の認証ユーザー

### 検知（ログ）

認証ユーザーの削除に失敗すると、API が次の1行を ERROR で出す。`event=withdraw_auth_orphan` は変えない約束の目印。

```
ERROR auth user remains after account purge event=withdraw_auth_orphan err=... user_id=<UUID>
```

Logs Explorer で見るときのフィルタ：

```
resource.type="cloud_run_revision"
resource.labels.service_name="track-talk-api"
textPayload:"event=withdraw_auth_orphan"
```

### アラートの作り方（運営者の GCP 作業・未作成）

1. Cloud Console の Logs Explorer（プロジェクト `refined-bolt-493709-a8`）で上のフィルタを入れて実行する。
2. 「アラートを作成」（ログベースのアラート ポリシー）を選ぶ。名前は例として `withdraw-auth-orphan`。
3. 通知の間隔は 5 分程度、インシデントの自動クローズは 1 日程度でよい（件数はまれな想定）。
4. 通知チャネルに運営者のメールを選んで保存する。
5. 動作確認は本番で退会を起こさずに行う。ポリシーの画面でフィルタが保存されていることだけを確かめる（実ユーザーの退会はしない）。

### 回収（手動）

通知が来たら、または月に一度程度の定期確認として、Supabase の SQL エディタで次を実行する。
ログが出ずに孤児が残る経路（コミット直後にインスタンスが落ちた等）も、この突き合わせで拾える。

```sql
-- 退会済み（deleted_accounts にある）なのに認証ユーザーが残っているもの
SELECT u.id, u.created_at, d.deleted_at
FROM auth.users u
JOIN public.deleted_accounts d ON d.id = u.id
ORDER BY d.deleted_at;
```

1. 出てきた `id` が、ログの `user_id` と一致することを確かめる（定期確認ではログが無い行もありうる）。
2. Supabase ダッシュボードの Authentication → Users で、その `id` のユーザーを削除する。
3. もう一度上の SQL を実行して、0 行になったことを確かめる。

何度やり直しても壊れない：データ側（プロフィール・投稿など）は退会時に消えていて、`deleted_accounts` にある ID ではプロフィールが作り直されない。
本人がまだログインしたままなら、同じ退会をもう一度送るだけでも認証ユーザーの削除だけがやり直される（データ側は変わらない）。

## 2. Cloudinary のファイル

退会のトランザクションの中で、消えた行が使っていたファイルを `cloudinary_retirements` に「削除待ち」（`purge_resource`／`purge_delivery` が入った行）として積む。
ほかの行がまだ使っているファイルは積まない（storage cleanup の回収と同じロックと使用確認）。積んだファイルは回収済みとなり、古い画面から付け直せない。

- 応答のあとすぐに、積んだファイルの削除を試みる（再試行は 1・2・4 秒）。消せたら削除待ちを外す。
- 失敗・打ち切り（Cloud Run の CPU 配分で応答後の処理が止まった場合も含む）なら削除待ちが残り、日次の storage cleanup（`docs/storage-cleanup.md`）が古い順に1回100件まで消す。結果の `queued_media_deleted` が消した数。
- 見つからないファイルは消えたものとして扱うので、何度走っても消し直しで壊れることはない。

残っている削除待ちの確認：

```sql
SELECT count(*), min(retired_at) FROM cloudinary_retirements WHERE purge_resource IS NOT NULL;
```

`min(retired_at)` が2日以上前なら、storage cleanup の失敗（`storage cleanup failed` のログ）を確認する。

## 運営者確認事項（未決のまま残すもの）

- Cloud Run の CPU 配分（リクエスト中のみか常時か）の本番設定。どちらでも削除待ちは storage cleanup が回収するので、上の仕組みの正しさは変わらない。「リクエスト中のみ」なら、応答後の即時削除が間に合わず、翌日の cleanup で消える割合が増えるだけ。
