# 保存期限による日次の整理

`/internal/storage/cleanup` を Cloud Scheduler から日本時間の毎日4時に呼ぶ。
`STORAGE_CLEANUP_SECRET` と同じ値の `X-Storage-Cleanup-Secret` ヘッダーが必要。
コーチングの提供・新規受付の設定には依存しない。

## 対象

- 通知：届いてから既読90日、未読180日。
- 大会情報：4月始まりの現シーズンより古い `competitions`。国内主要大会と世界大会の開催情報は、終了日が現シーズン開始より前のもの。
- 指導の会話・追加相談：既存の終了から1年の条件と、未解決通報・進行中相談・返金等の保護条件をそのまま使う。契約・決済・報酬の記録は残す。
- コーチの登録情報：コーチ終了と最後の取引の遅い方から5年を過ぎた暗号化済みの特商法情報。活動中・審査待ちのコーチは対象外。
- 退会した未成年の保護者同意・証跡・購入通知：本人が23歳になる月の終わり（日本時間）まで残す。未成年者取消しの取消権の行使期間（成年になってから5年、民法126条）に合わせる。退会時に生まれた年月を `guardian_consents.birth_month` に書き写して数える。マイグレーション134より前に退会して生まれた年月がない分は、従来どおり最後の取引から5年（取引がなければ同意、同意もなければ最後の記録を起算点）。
- 退会した未成年の、動画添削・追加相談の購入のたびの宣言（`minor_purchase_declarations`）：上と同じく本人が23歳になる月の終わりまで（`minor_purchase_declarations.birth_month` で数える）。生まれた年月がない分は最後の取引から5年（取引がなければ最後の宣言を起算点）。削除件数は `minor_purchase_declarations_deleted`。
- 同意ログ（`consent_logs`）と年齢判定の記録（`age_assessments`）：退会してプロフィールが無く、文書同意の記録（`document_consents`、最後の取引か同意から5年）も消えた人の分だけ、同意・判定から5年を過ぎたら消す（穴調査 6-3）。`age_assessments` の user_id が無い行は判定から5年。削除件数は `consent_logs_deleted`・`age_assessments_deleted`。文書同意の「最後の取引」には、米国（USD）の注文（支払い・提供完了・返金・チャージバックの最も遅い時刻。テスト注文を除く）も含む（#2157。変更前に退会した人の記録は遡って直さない）。
- 通報：申告者が退会したとき、対応済みの通報は消し、未解決（open）の通報は申告者IDだけ外して運営の対応が終わるまで残す（穴調査 6-5）。
- 未使用の画像・動画：Cloudinary のアプリ専用フォルダ内で作成から7日を過ぎ、使用先がないもの。削除済み投稿の添付ファイルの取り残しも含む。1回に最大10ファイルを削除し、失敗したものは次回に再試行する。
- 退会で使われなくなった画像・動画：退会のときに `cloudinary_retirements` に削除待ちとして積んだもの（本体 #1422）。作成からの日数に関係なく、古い順に1回最大100ファイルを削除し、削除待ちを外す。失敗したものは次回に再試行する。削除件数は `queued_media_deleted`。手順と確認の SQL は `docs/runbooks/withdraw-auth-orphan.md`。

## 残すもの

普通の投稿・コメント・その添付ファイル、競技記録、感覚メモと要約、ケガの投稿・経過、商品レビュー、フォーム添削の依頼・回答は年数で消さない。
非表示の投稿、コーチの写真、商品画像、指導・相談で使用中のファイルも保護する。

## 競合への対策

マイグレーション100で、ファイルの使用先に書き込みトリガーを付ける。
回収側と書き込み側はファイルごとの同じトランザクションロックを取り、回収側はロック後に使用状況を再確認する。
回収対象を `cloudinary_retirements` に記録してから外部ファイルを消す。
古い投稿画面からそのファイルを再利用すると、選び直しを案内する。
外部削除に失敗しても記録を残し、再利用を防いだまま翌日に削除を再試行する。

## 設定と確認

1. APIを更新し、起動時に未適用のマイグレーションを適用する。メディア保護は `000100`、コーチ登録情報・保護者記録の保持はそれぞれの後続マイグレーションと削除クエリを含める。
2. Cloud Shell で `PROJECT_ID=refined-bolt-493709-a8 bash deploy/cloud-run/storage-cleanup.sh` を実行する。秘密の値は表示しない。
   - API の `STORAGE_CLEANUP_SECRET` が平文でも Secret Manager の参照（valueFrom）でも、API の環境変数は変えずに、その値をスケジューラのヘッダーに使う（本体 #2017）。
   - どちらも無いときは何も変えずに止まる（終了コード3）。新しく作って API に入れるときだけ `--create-secret` を付ける。 値は標準入力で Secret Manager に登録し、実行サービスアカウントに secretAccessor を付け、API には参照だけを設定する。作成や権限付与に失敗した場合は API と Scheduler を変更しない。
   - 再試行の設定（2回・5〜15分）だけを付け直すときは `--retry-only`（API とヘッダーには触れない。cleanup ジョブだけ）。
3. Scheduler のジョブ `track-talk-storage-cleanup` を手動実行して、API の `storage cleanup completed` と削除件数、応答の `failed_stages` が空であることを確認する。
4. 停止するときは `gcloud scheduler jobs pause track-talk-storage-cleanup --location asia-northeast1 --project refined-bolt-493709-a8`。

未使用ファイルの列挙・削除には Cloudinary Admin API の上限が適用される。

## 段隔離・失敗の扱い（本体 #1979）

段（`translation_items` / `notifications` / `competitions` / `domestic_majors` / `major_hosts` / `guardian_records` / `minor_declarations` / `document_consents` / `consent_logs` / `age_assessments` / `foreign_provision` / `support_contract_statements` / `support_coach_settlements` / `support_coach_advances` / `support_fault_determinations` / `withdrawn_coach_earning_snapshots` / `withdrawn_coach_payout_snapshots` / `videos` / `consultations` / `messages` / `video_retention_consents` / `video_deletion_evidence` / `video_download_audit` / `queued_media` / `unused_assets` / `originals`）はこの順に独立に実行し、1段の失敗で後続段を止めない。動画・相談・やりとりの削除は、段の中でも1件の失敗で残りを止めず、失敗を集約して段の失敗にする。

- 失敗した段があれば HTTP 500 で、件数・`failed_stages`・`skipped_stages`（どちらも常に配列）を返し、Scheduler の失敗として扱う。エラー本文は段ごとの ERROR ログ `storage cleanup stage failed`（属性 `stage`・`err`）にだけ残し、まとめて `storage cleanup failed` も出す。全段成功なら 200 と `storage cleanup completed`。
- Cloudinary が未設定のときは、外部ストレージを消せない設定では文章も消さない前提を守り、`videos` / `consultations` / `messages` / `queued_media` / `unused_assets` / `originals` を実行せず `skipped_stages` に入れ、`cloudinary_configured` を失敗段にする。DB だけの段（保持監査3段を含む）は実行する。
- `unused_assets` が時間上限（開始から140秒）に達したら成功扱いで残りを翌日に回し、180秒の枠を超えないよう `originals` は `skipped_stages` に入れて実行しない。
- Scheduler は5〜15分あけて2回まで再試行する（`storage-cleanup.sh` の cleanup モードだけ。段は冪等で二重に消さない）。
- 実行記録（`job_heartbeats`）・運営者メール（1回目の失敗で送り6時間に1回まで、36時間開始が無ければ停止として送る、回復で1通）・ログベースのアラートの作り方と切り分けは `docs/cloud-run-deploy.md` の「段隔離・実行記録・アラート」節を見る。アプリのデプロイだけでは GCP 側のアラートは設定されない。

## 米国チェックアウト申込内容

依頼作成時と退会時に対象の `commerce_us_checkouts.application` を同一トランザクションで空のオブジェクトにする。日次の `us_checkout_applications` 段では未払いで終了済み、または未払いで Stripe の期限から24時間以上経った申込みを空にし、変更行数を返す。動画ID、郵便番号、州、金額は回収・税務照合のため残す。
