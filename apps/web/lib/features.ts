// 提供前の機能を隠すためのフラグ。値は "1" か "true" のときだけ有効にする。
export function flagEnabled(value: string | undefined): boolean {
  return ["1", "true", "yes", "on"].includes((value ?? "").trim().toLowerCase());
}

// 現在は募集のみ。利用者向け画面は準備中にし、/coaching・/coach・/coach/apply・/coach/about
// から説明・応募・審査状況の確認を行える。APIのCOACHING_ENABLEDと揃えること。
export const coachingEnabled = flagEnabled(process.env.NEXT_PUBLIC_COACHING_ENABLED);

// ケガ機能（ケガタブ・グループ・集計・自分のケガ履歴）。2026-12-11 運営者決定で機能ごと閉鎖・休眠。
// 空の間はタブと入口を出さず、ルートは /coaching へ戻す。復活は運営者の指示で
// この値と API の INJURY_ENABLED の両方を "1" にしてから Deploy する。
export const injuryEnabled = flagEnabled(process.env.NEXT_PUBLIC_INJURY_ENABLED);

// 無料コミュニティ（投稿・コメント・募集・練習参加・商品レビュー）。未提供のため空の間は
// 作成系ページへ入れず、sitemap・通知設定・投稿詳細からも入口を出さない（本体 #1962）。
// 既存投稿の閲覧・削除・通報と大会実況へのコメントは残す。復活は運営者の指示で
// この値と API の COMMUNITY_ENABLED の両方を "1" にしてから Deploy する。
export const communityEnabled = flagEnabled(process.env.NEXT_PUBLIC_COMMUNITY_ENABLED);

// 有料の1対1のやりとり(契約のやりとり欄・追加相談・添削の確認質問と補足)。電気通信事業の届出が
// 受理されるまで立てない。空の間は読むだけにして、送る欄は出さない。APIのCOACHING_MESSAGING_ENABLEDと揃えること。
export const coachingMessagingEnabled = flagEnabled(process.env.NEXT_PUBLIC_COACHING_MESSAGING_ENABLED);

// 取引デジタルプラットフォーム消費者保護法の措置ページ（/legal/platform）の公開。
// 継続プランの提供とメッセージ送信の両方が開くまでは本文を404にするため、
// 英語案内へのrewriteと日本語文書リンクも同じ条件で止める（死にリンク防止）。
export const platformMeasuresEnabled = coachingEnabled && coachingMessagingEnabled;

// コーチ一覧(/coaches とコーチの詳細)の公開。coachingEnabled が立っていても、空の間は一覧を準備中にする。
// 動画添削の申込み(/coaching/new)は指名候補の API を使うので、このフラグでは止めない。APIのCOACHING_COACH_LIST_ENABLEDと揃えること。
export const coachingCoachListEnabled = flagEnabled(process.env.NEXT_PUBLIC_COACHING_COACH_LIST_ENABLED);

// 動画添削のあとの追加質問（1回500円の都度払いのみ）。開けるのは運営者の指示があってから。
// API の COACHING_CONSULTATION_ENABLED と揃えること。空の間は送る欄を出さず、届いた内容と下書きは読める。
export const coachingConsultationEnabled = flagEnabled(process.env.NEXT_PUBLIC_COACHING_CONSULTATION_ENABLED);

// コーチの本人確認表示（本体 #1155 の詳細ピル・一覧の「本人確認済み」バッジ）の公開（本体 #1199）。
// 海外コーチの Wise 登録がそろうまでは国内・海外とも全員分を出さない（2026-12-05 運営者決定）。
// 一斉公開は運営者が判断し、Netlify でこの値を "1" にして Deploy Web するだけ（コード変更不要）。
// 画面表示の保留であって秘匿ではない。API の identity_verifier はこれまでどおり返る。
export const identityVerifiedDisplayEnabled = flagEnabled(process.env.NEXT_PUBLIC_IDENTITY_VERIFIED_DISPLAY_ENABLED);

export const consultationClosedNote = "追加質問の受付は準備中です。届いた内容は読めます。";

export const messagingClosedNote = "メッセージのやりとりは準備中です。届いた内容は読めます。";

// 感覚メモを保存順に6個ずつまとめるふりかえり(AI)。感覚メモを Claude(Anthropic)に送る(プライバシーポリシーの委託先に書いてある)。
// API 側の SENSE_SUMMARY_ENABLED と揃えること。
export const senseSummaryEnabled = flagEnabled(process.env.NEXT_PUBLIC_SENSE_SUMMARY_ENABLED);

// サポートプランの入口の一覧（コーチタブの「サポートプラン」側）。フラグがオフの間は準備中と表示する。
// 開始日に立てて一覧へ切り替える（日付を画面に直書きしない。開始日と開放の手順は運営者が決める）。
// 一覧の API は /v1/coaches/support-plan（COACHING_COACH_LIST_ENABLED の側）。
export const supportPlanListEnabled = flagEnabled(process.env.NEXT_PUBLIC_SUPPORT_PLAN_LIST_ENABLED);

// 継続プラン（サポートプラン）のコーチ側画面。2026-11-24 に商品廃止・休眠。
// 空の間は /coach/plans・/coach/contracts・/coach/support-consults を
// 開けず /coach へ戻す。復活させる場合は運営者の指示でこの値を "1" にする。
// /coach/commerce（身元情報）は本体 #1593 でこのフラグから切り離した。
export const supportPlanCoachEnabled = flagEnabled(process.env.NEXT_PUBLIC_SUPPORT_PLAN_COACH_ENABLED);

// コーチタブの特集モード（本体 #985）の指定は、API の DB が正本（本体 #1193）。
// Web は lib/featured-coaches.ts が GET /v1/coaching/featured-coaches を実行時に読んで決める。
// ビルド時の環境変数では指定しない。
