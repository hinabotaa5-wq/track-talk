# 月次締め・照合手順

Issue #1754 §5-6。実在する管理 API とコマンドだけを書く。集計式の
定義は `docs/us-accounting-aggregation.md`、TTM 取込は
`docs/us-ttm-rates.md` が正本。米国購入スイッチが OFF の間も、
テスト注文を除いた実績が 0 であることの確認として月次で回せる。

## 締めの順序（対象月 M、翌月初に実施）

1. **TTM 取込**: 対象月の公表分が取り込まれているか確認する。
   `GET /v1/admin/ttm-rates` の `missing_events` が 0 でなければ、
   CSV を取り込んで `POST /v1/admin/ttm-rates/backfill` で再記録する。
   未記録イベントが残る月は締めない（集計が欠ける）。
2. **月次集計**: `GET /v1/admin/accounting/summary?period=M` と
   CSV（`.../summary/export?period=M`）を出力し、保存する。
   前受残高の恒等式（期首＋増加−認識−返金取崩し＝期末）、
   通貨別合計、テスト注文の分離表示を確認する。
   クーポン負債の期末導出値と現在残高が大きくずれる場合は
   記録漏れを疑い、手順 4 の差異と合わせて調べる。
3. **証拠欠落**: `GET /v1/admin/accounting/evidence-missing?period=M`
   で欠落注文を確認する。欠落がある場合は収集経路（A1/A2/A8）の
   漏れとして記録し、販売可否の判断は運営者が行う（自動停止しない）。
   「未判定」項目は欠落ではない。
4. **Stripe 明細照合**: Stripe ダッシュボードから対象月の明細
   （決済・返金・手数料・chargeback・入金）を手動で取得し、
   `object_id,kind,currency,amount_minor` の CSV に整えて
   `POST /v1/admin/accounting/reconcile?period=M&format=csv` へ渡す。
   自動取得・課金 API は使わない。差異分類ごとの処理は下表。
5. **保持期限の確認**: `retain_until` 到来前の取引記録が削除されて
   いないことは DB トリガが担保する。期限到来分を消す運用は
   別途運営者判断で、本手順では消さない。
6. **記録**: 照合実行は `accounting_reconciliation_runs` と
   `admin_actions` に自動で残る。集計 CSV と差異一覧の保存先は
   運営者の記録場所（リポジトリ外）に置く。個人情報を含む明細
   原本は保存しない。

## 差異分類ごとの処理

| 分類 | 意味 | 処理 |
|---|---|---|
| `missing_in_ledger` | 明細にあるが台帳に無い（記録漏れ） | TTM 未取込なら手順 1 で再記録。返金系は再構成できないため、注文状態と突き合わせて原因を記録し、翌月へ繰り越さず当月中に解消する |
| `missing_in_statement` | 台帳にあるが明細に無い | 明細の取得範囲（対象月・種別）の漏れを先に疑う。範囲が正しければ記録側の誤りを調べる |
| `amount_mismatch` | 金額不一致 | 返金配分・手数料の確定ロジックは変更せず、記録値と明細値のどちらが正か Stripe 側の実物で確認して記録する |
| `currency_mismatch` | 通貨不一致 | 請求通貨の取り違えを疑い、注文記録の通貨と突き合わせる |
| `timing_difference` | 期間外に同IDの記録あり（時期ずれ） | 翌月明細で一致するか確認し、一致すれば繰越として閉じる。2か月連続で残れば記録漏れとして扱う |

## 暦年締め（1月）

- `GET /v1/admin/accounting/summary?period=YYYY` で暦年集計を出し、
  コーチ別報酬・支払（年間支払明細の材料）と税務調整項目
  （クーポン販促費・前受金・報酬未払・為替差損益の時期ずれ）を
  確認する。
- sales tax 申告集計は A19、期限・申告支援は A20 の手順に従う
  （本手順の州別材料と二重に申告しない）。
