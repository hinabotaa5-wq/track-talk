# 運営者通知メールの欠落のアラート

運営者宛ての通知メール（`apps/api/internal/httpx/operator_notice.go`）は、送信に失敗しても保存や支払いの処理は成功のままにする。欠落を見落とさないよう、失敗と再送の打ち切りは次の定数メッセージで ERROR ログに出る（本体 #1992）。メッセージはコードの定数 `operatorNoticeMailFailed`・`operatorNoticeRetryAbandoned` で、変えるときはこのアラートも同時に直す。

```
operator notice mail failed
operator notice retry abandoned
```

## 再送する通知・しない通知

| 通知 | 送信に失敗したとき |
|---|---|
| 価格申請（10分後）・申し込み（1時間後） | 送信済みの印を戻し、次の tick（申し込みは00・30分の判定）で送り直す |
| チャージバック・口座登録完了 | 「再送待ち」の印に戻し、記録から5分たった tick で保存済みの値から作り直して送る |
| 問い合わせ・通報 | 保留に戻し、tick の集約メール（件数だけ）で送り直す（本体 #1963。プロセスの再起動で保留は消える） |
| コーチ応募・プロフィール変更 | 送り直さない。`operator notice mail failed` の ERROR ログだけを残す |

- 送り直しは、送信に成功するか、記録から72時間たつまで続く。72時間で打ち切り、`operator notice retry abandoned` を1件ごとに1回出す（`kind` と `ref` に種類と識別子）。
- 失敗は未達の可能性が高いため、送り直しで同じ通知が二重に届くことは許す（欠落より害が小さい）。
- ログには識別子とエラーの種類だけが出る。本文・連絡先は出ない。

## Cloud Logging のログベースのアラート（設定は運営者）

アプリコードのデプロイだけではアラートは設定されない。GCP 側で次を設定する。ログベースのアラートは Cloud Logging の無料枠の範囲で使う。

クエリ例:

```
resource.type="cloud_run_revision"
resource.labels.service_name="track-talk-api"
severity>=ERROR
(textPayload:"operator notice mail failed" OR textPayload:"operator notice retry abandoned")
```

API のログは slog の既定（テキスト）で標準エラーに出るため、`textPayload` に入る。テキストのため severity が付かない場合は、`severity>=ERROR` の行を外し、`textPayload:"level=ERROR"` を条件に加える。条件は1件でも出たら通知、通知先は運営者のメール（Gmail が止まっていると届かないため、可能なら別の通知チャンネルも選ぶ）。

設定手順の例（コンソール）: ログ エクスプローラで上のクエリを実行 →「アラートを作成」→ 名前「operator notice mail」→ 通知チャンネルを選ぶ。

アラートが来たら、メール送信の設定（アプリパスワードの失効など）を確かめる。`operator notice retry abandoned` が出た通知は自動では届かないため、`kind` と `ref` から管理画面で該当の記録（価格申請・申し込み・チャージバック・コーチ）を開いて対応する。チャージバックは証拠の提出期限があるので、Stripe のダッシュボードも確かめる。
