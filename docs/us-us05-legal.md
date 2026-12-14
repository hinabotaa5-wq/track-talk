# US-05 英語規約・プライバシー・CHDPP・コーチ契約追加条項（#1699）

## 実装範囲

- 英語規約 `/legal/us-terms`、英語プライバシー `/legal/us-privacy`、
  Consumer Health Data Privacy Policy `/legal/consumer-health-data-privacy`
  （WA/NV向け、別リンク）、コーチ契約追加条項 `/legal/coach-addendum`。
- 本文・版・販促郵便住所・同意ログ記録の生成は `apps/web/lib/us-legal.ts`
  に集約し、表示は `apps/web/components/us-legal-page.tsx` が担う。
- 版（2026-12-14 現行。正は `usLegalVersions`）: `us-terms-2026-12-14` /
  `us-privacy-2026-12-14` / `chdpp-2026-12-13b` / `coach-addendum-2026-12-13`。同意ログには
  CM-04 の汎用形式（kind・version・language・judgmentResult）で記録する。
- 販促メールの物理的郵便住所は日本の事業住所を表示し、米国の私書箱は
  使わない。フッター生成は `promotionalEmailFooter`（配線は US-06）。
- 仲裁条項・クラスアクション放棄は入れていない。返金窓口と裁判所
  （少額訴訟を含む）を残し、居住州の強行的な消費者法を制限しない。
- 確定決定の反映: 価格はコーチ申請制・下限 $5（単発・プレミアム共通）、
  プレミアム合計6本、米国クーポン $6.50×2・最低注文 $20・6暦月、
  sales tax 別途徴収（A=P−C＋T）、DOB 実値保持なし、健康情報抑止文、
  非専属・辞退自由・オン/オフ自由、利用停止・掲載順・特集指定の
  客観基準と通知・弁明機会、48時間起算（隔離中は時計を開始せず、
  コーチの対応中一覧への表示から起算）、医療免責、年齢要件
  （18歳、AL・NE 19歳、MS 21歳）。
- DMCA は通知・対抗通知・反復侵害者対応の窓口のみ用意し、指定代理人
  登録はゲート外（US-13）。

## スコープ外・残課題

- 米国購入スイッチは既定 OFF のまま。日本人のみ対象の現行規約文の
  書き換えと、登録・購入画面への同意チェック配線はスイッチ ON 前
  （US-06・US-11）に行う。
- 販促メール送信基盤へのフッター配線と即時抑制は US-06 / US-09。
- 委託先列挙は現行実態（Stripe / Supabase / Cloudinary / PostHog /
  Resend / Netlify / Google Cloud / マスキング後の翻訳支援）に基づく。
  実態が変わったら版を上げて再同意を取る。
- 健康情報の受領自体が収集に当たるという厳格見解は残存リスクとして
  記録済み（弁護士確認は開放前必須にしない運営者決定）。
- migration なし。新規依存なし。
