# 翻訳（OpenAI GPT-6.1 Terra）

2026-12-23 運営者決定で、翻訳（海外コーチとのやり取り・コーチプロフィールの英語表示）の委託先を
Anthropic（Claude Haiku）から OpenAI（GPT-6.1 Terra）に変えた。感覚メモのふりかえり（AI）は
Anthropic のまま（`ANTHROPIC_API_KEY`・`SENSE_SUMMARY_MODEL`、[設定と根拠](sense-summary-limits.md)）。

## 呼び出しの形

- コード：`apps/api/internal/openai`（標準ライブラリの net/http だけで Responses API の `POST /responses` を呼ぶ）。
- モデル：既定 `gpt-6.1-terra`。`TRANSLATION_MODEL` で上書きできる。`SENSE_SUMMARY_MODEL` とは独立。
- 推論：`reasoning.effort = "none"` を明示する（既定の medium に任せない。`minimal` は存在しない）。
  `temperature`・`top_p`・`top_logprobs` は送らない。
- 保持：`store: false` を明示する（Responses API は既定で応答を保持するため）。これは Zero Data Retention
  ではない。ZDR は OpenAI の事前承認制で、TrackTalk は承認を得ていない。不正利用監視のログは OpenAI の方針で
  最長30日（法令等で必要な場合はそれ以上）保持され得る。
- 形：`text.format` に `json_schema`（strict）でスキーマを渡す。拒否（refusal）、出力上限での途中切れ
  （`incomplete: max_output_tokens`）、`content_filter`、本文なしは成功扱いにしない。
- 失敗：自動のやり直しはしない（従来どおり呼び出し側の回数・間隔で再試行する）。429・503 は回数上限として扱う。
  エラーには応答本文を含めず、ログにも残さない。
- キーが空：翻訳は作らない（フラグが開いていても生成・表示しない）。Anthropic のキーだけがあっても翻訳は動かない。

## 費用と自動遮断

`us_exposure.go` の `openaiPrices` で円換算し、Claude 分と同じ `cost_events`（kind=translation）に記録する。
直近1時間の費用が上限を超えたら米国購入 OFF＋翻訳停止（解除は運営者のみ）の判定はそのまま効く。単価は 2026-12-23 時点の
入力 $1・キャッシュ入力 $0.05・出力 $5（1Mトークンあたり）。推論トークンは出力として数え、キャッシュ割引は
数えない（キャッシュ書き込みの別料金を取りこぼさないよう、過大側に倒す）。料金が変わったら表を直す。

## 本番反映（運営者作業。キーの実物はリポジトリ・Issue・PR・ログに書かない）

1. OpenAI の管理画面で API キーを作り、利用上限（月額の上限・通知）を決める。データの学習利用はオプトインしない。
2. キーを Secret Manager に保存し、実行サービスアカウントに読み取り権限を付ける。
3. Cloud Run の `OPENAI_API_KEY` を承認した数値バージョンへの参照として設定する。モデルを変えないなら
   `TRANSLATION_MODEL` は入れない。

```sh
gcloud run services update track-talk-api \
  --project refined-bolt-493709-a8 --region asia-northeast1 \
  --update-secrets 'OPENAI_API_KEY=<秘密名>:<数値バージョン>'
```

4. API と Web を同じバッチでデプロイする（翻訳同意の版 `translation-2026-12-23` を API・Web でそろえるため）。
5. デプロイ後、言語の異なるテスト用の申込みで実際に1件翻訳させ、訳が保存されること・費用が `cost_events` に
   記録されることを確かめる。`ANTHROPIC_API_KEY` は感覚メモのふりかえりに使うので消さない。
