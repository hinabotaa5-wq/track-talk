# Web と API の死活監視

定期の監視は、Google Cloud の Cloud Monitoring の稼働時間チェック（Uptime check）と通知ポリシーで行う。設定は `deploy/cloud-run/uptime-monitoring.sh` で作る。GitHub のトークンや、新しい秘密の値は使わない。DB 変更も不要。

GitHub Actions の Uptime（`scripts/uptime.py`）は、手動で確かめるときのためだけに残す。GitHub の schedule は混雑で遅れたり飛ばされたりする。2026-12-24 には、登録から5時間以上一度も動かなかったので使わない。

## 判定と通知

- 15分ごとに、Google の監視拠点3か所（アジア太平洋・米国オレゴン・欧州）から HTTPS GET する。証明書も確かめ、タイムアウトは12秒、200 だけを合格とする。
  - Web: https://track-talk.netlify.app/coaching
    - / は /coaching への転送を返すが、稼働時間チェックは転送をたどらないので、転送先を直接見る
  - API: Cloud Run の URL（スクリプトが `gcloud run services describe` で取る）の /health
    - DB とスキーマの状態も確かめる
- 対象ごとに、2拠点以上で失敗が続いたら、通知ポリシー「TrackTalk 死活監視」がメールで障害を知らせる。戻れば復旧も知らせる。
  - 1拠点だけの失敗は、その拠点側の経路の不調として扱い、知らせない
  - 判定のデータが30分届かなくなった障害は、自動で閉じる
- 結果は Cloud Console → Monitoring → Uptime checks で見られる。
- 費用は、平常時は無料枠の内に収まる見込み。
  - 稼働時間チェックの実行は、2対象×3拠点×15分ごとで月約1.7万回。無料枠は月100万回
  - 通知ポリシーは、条件1つで月0.10ドル程度

### 監視が API と同じ Google Cloud にあることで気づけない障害

- 確認は API のリージョン（asia-northeast1）の外の拠点から行うので、東京リージョンだけの障害や Cloud Run の停止には気づける。
- Google Cloud 全体の障害で、Cloud Monitoring や通知メールの送信も同時に止まった場合は、通知が来ない。
- プロジェクトの請求停止や削除、Monitoring API の無効化があると、監視ごと止まる。予算超過で API を止める budget-stop は Cloud Run だけを止めるので、監視は残り、API の停止として通知される。
- 通知ポリシーを無効にしたまま忘れると、何も来ない。月に一度、Alerting で有効かを確かめる。

## 設定

1. Cloud Shell で次を流す。
   ```
   PROJECT_ID=<プロジェクトID> ALERT_EMAIL=<通知先メール> bash deploy/cloud-run/uptime-monitoring.sh
   ```
   - 既存の通知チャンネルを使うときは、ALERT_EMAIL の代わりに `NOTIFICATION_CHANNEL=projects/<プロジェクトID>/notificationChannels/<ID>` を渡す
   - 何度流しても同じ設定に揃う（チェックとポリシーは表示名で探して更新する）
2. Monitoring → Uptime checks で、2つのチェックが緑になることを確かめる。

## 初動と再開

1. 対象URLを手元で確かめる。
   - Web: Netlify の障害情報と直近の公開履歴を見る
   - API: Cloud Run の障害情報、DB 接続、スキーマ、直近のデプロイを見る
   - 公開 Issue に個人情報、ログ本文、設定値を貼らない
2. 通知だけを止めるときは、Monitoring → Alerting で「TrackTalk 死活監視」を無効にする。チェックは残り、結果も見られる。
3. 再開は同じ画面で有効に戻すか、上のスクリプトを流し直す。障害・復旧通知の実受信確認は、運営者立会いで別途行い、本番サービスを意図的に止めない。

## 手動の確認（GitHub Actions の Uptime）

- Actions → Uptime を手動実行すると、`scripts/uptime.py` が同じ2か所を確かめ、異常なら「[死活監視] Web 異常」などの Issue を作り、次の 200 で閉じる。
- リポジトリ変数 UPTIME_ENABLED が true のときだけ動く。

## ローカル試験

`python3 -B -m unittest discover -s scripts -p 'test_*.py'` で、`scripts/uptime.py` の対象と通知を模擬して確かめられる。外部への書き込みはしない。
