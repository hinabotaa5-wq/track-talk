export type Meta = {
  page: number;
  per_page: number;
  total: number;
  has_more?: boolean;
  next_cursor?: string;
};

export type MajorHost = {
  kind: "worlds" | "olympics";
  year: number;
  name: string;
  city: string;
  country: string;
  venue: string;
  starts_on: string;
  ends_on: string;
  schedule_label: string;
  image_url: string;
  page_url: string;
  // 写真の作者・ライセンス・出典（#1553）。旧 API の応答には無いことがあるので、使う側は欠落を空として扱う。
  image_author: string;
  image_license: string;
  image_license_url: string;
  image_source_url: string;
  image_title: string;
};

export type DomesticMajor = {
  country: "jp" | "us";
  slug: string;
  year: number;
  name: string;
  category: "youth" | "student" | "open" | "distance";
  venue: string;
  starts_on: string;
  ends_on: string;
  schedule_label: string;
  site_url: string;
};

export type Competition = {
  id: string;
  name: string;
  name_en?: string;
  location_en?: string;
  starts_on: string;
  ends_on: string | null;
  location: string;
  prefecture: string;
  season_year: number;
  organizer_url: string;
  source_url: string;
  link_label: string;
  guidelines_url: string;
};

export type Post = {
  title_en?: string | null;
  body_en?: string | null;
  excerpt_en?: string | null;
  id: string;
  title: string;
  body?: string;
  // 一覧カードに出す詳細の冒頭。写真付きの文章や動画URLの投稿にも使う。
  excerpt?: string;
  mine: boolean;
  like_count: number;
  comment_count: number;
  liked_by_me: boolean;
  saved_by_me: boolean;
  kind: "text" | "youtube" | "instagram" | "x" | "video" | "recruitment" | "practice" | "injury" | "meet";
  thumbnail_url?: string;
  youtube_shorts?: boolean;
  youtube_video_id?: string;
  source_title?: string;
  instagram_type?: "p" | "reel";
  instagram_shortcode?: string;
  x_post_id?: string;
  video_public_id?: string;
  image_public_id?: string;
  playback_url?: string;
  recruitment?: Recruitment;
  practice?: Practice;
  injury?: Injury;
  created_at: string;
  updated_at: string;
};

// 今日開催中の大会の実況スレッド。API /v1/meet-threads/today が返す。
export type MeetThread = {
  meet_key: string;
  name: string;
  date_label: string;
  post_id: string;
  comment_count: number;
  href: string;
  // いま実施中の種目(例: 「女子100m予選」)。タイムテーブルが無い大会では空。
  now_running: string[];
  // 大会タブの一覧のどの大会か。国内主要大会は major_slug と major_year、国際大会は competition_id(もう一方は空)。
  major_slug: string;
  major_year: number;
  competition_id: string;
};

type Injury = {
  body_part: string;
  body_part_label: string;
  stage?: string;
  stage_label?: string;
  updates?: InjuryUpdate[];
};

type InjuryUpdate = {
  id: string;
  stage: string;
  stage_label: string;
  body: string;
  created_at: string;
};

type RecruitmentPhoto = {
  public_id: string;
  url: string;
};

type Recruitment = {
  prefectures: string[];
  venue: string;
  schedule: string;
  gender_ratio: string;
  average_age: string;
  recruit_age: string;
  links: string[];
  photos: RecruitmentPhoto[];
};

type PracticeReputationComment = {
  id: string;
  score: "good" | "ok" | "bad" | "no_show";
  comment: string;
  created_at: string;
};

export type PracticeReputation = {
  good: number;
  ok: number;
  bad: number;
  comments?: PracticeReputationComment[];
};

export type PracticeAttendance = {
  total: number;
  no_show: number;
};

type PracticeApplication = {
  id: string;
  status: "pending" | "accepted" | "declined";
  created_at: string;
  rated?: boolean;
  attendance?: PracticeAttendance;
};

export type Practice = {
  venue: string;
  starts_at: string;
  event: string;
  event_other?: string;
  event_label: string;
  capacity: number;
  // 都道府県のコード("01"〜"47")。都道府県を持つ前の募集は null。
  prefecture?: string | null;
  accepted_count: number;
  status: "open" | "full" | "dissolved";
  dissolved_at?: string;
  // 練習の日時を過ぎてから解散した（開かれた）練習で、評価できるとき true。日時より前の解散は中止。
  ratable?: boolean;
  my_application?: PracticeApplication["status"];
  my_application_id?: string;
  rated_host?: boolean;
  applications?: PracticeApplication[];
  reputation?: PracticeReputation;
};

export type Comment = {
  id: string;
  post_id: string;
  body: string;
  mine: boolean;
  author_name?: string;
  parent_id?: string | null;
  reply_to_id?: string | null;
  reply_to_name?: string | null;
  reply_to_removed?: boolean;
  created_at: string;
  updated_at: string;
};

export type NotificationKind =
  | "recruitment_post"
  | "comment"
  | "comment_reply"
  | "post_like"
  | "practice_application"
  | "practice_accepted"
  | "practice_rate"
  | "injury_update"
  | "review_offer"
  | "review_offer_reminder"
  | "review_accepted"
  | "review_nomination_ended"
  | "review_expired"
  | "review_returned"
  | "review_clarify"
  | "review_clarified"
  | "review_info_request"
  | "review_resubmitted"
  | "review_resubmitted_after_accept"
  | "review_withdrawn"
  | "review_helpful_ask"
  | "message";

// 添削の通知（review_*）は投稿にひもづかないので post_id が null になる。
// message はパーソナル指導や支払い、月1回のお知らせなど。見出し・本文・開く場所をそのまま持つ。
export type AppNotification = {
  id: string;
  kind: NotificationKind;
  post_id: string | null;
  post_title: string | null;
  review_request_id: string | null;
  title: string | null;
  body: string | null;
  url: string | null;
  read: boolean;
  created_at: string;
  // 行き先の契約が相手の退会で消えている。リンクを外して「相手は退会済み」と出す（旧 API では無い）。
  link_gone?: boolean;
};

// 通知の種類ごとの受け取り設定。in_app はベルの一覧、push は通知をオンにした端末。
export type NotificationCategory = "comment" | "practice" | "recruitment" | "injury" | "review" | "coaching" | "monthly" | "announcement";

export type NotificationSetting = {
  category: NotificationCategory;
  in_app: boolean;
  push: boolean;
};

export type Inquiry = {
  id: string;
  category: "bug" | "account" | "request" | "other";
  subject: string;
  body: string;
  contact_email: string | null;
  created_at: string;
};

export type AdminInquiry = Inquiry & {
  // 送信者のユーザーID。退会済みなら null。
  user_id: string | null;
};

export type AdminReport = {
  id: string;
  target_type: "post" | "comment" | "injury_note" | "review_response" | "coaching_message" | "coaching_consultation" | "practice_rating";
  target_id: string;
  reason: "spam" | "harassment" | "misinfo" | "other" | "off_platform_contact" | "child_safety";
  detail: string;
  status: "open" | "reviewed" | "actioned" | "dismissed";
  created_at: string;
  reporter_id: string | null;
  // 保護者のページからの通報。reporter_id は子のユーザーID。
  by_guardian: boolean;
  // やりとり欄の通報のとき、その契約。中身は返らないので、開いて確かめる。
  coaching_contract_id: string;
  post_id: string;
  target_title: string;
  target_body: string;
  target_hidden: boolean;
  // ケガ部の一言のとき、どのグループの一言か。
  injury_part: string;
  // 対象（投稿・コメント・練習の評価）の行が無い。これらは退会でしか消えないので「退会に伴い削除」と出す（旧 API では無い）。
  target_withdrawn?: boolean;
};

export type Profile = {
  id: string;
  // 互換用。events の先頭の種目を返す。
  event?: string | null;
  events?: CoachEvent[] | null;
  // 表示言語（ja / en）。未訳の箇所は ja で出す。
  locale?: string | null;
  is_admin?: boolean;
  // 管理者で、いまのログインに二段階認証が足りないとき true。
  mfa_required?: boolean;
  // 承認済みのコーチで、いまのログインでメールの確認コードをまだ入れていないとき true（本体 #1505）。
  coach_email_verification_required?: boolean;
  // 承認済みのコーチで、ログインのたびにメールの確認コードが要る人なら true（確認の有無によらない）。
  coach_email_login_code?: boolean;
  // いまの版の説明で、海外の事業者に預けることに同意済みなら true。
  overseas_consent?: boolean;
  documents_consent?: boolean;
  // 登録した生まれた年（本体 #1045）。未登録なら null。
  birth_year?: number | null;
  // 年の情報（birth_year か旧方式の生まれた年月）があれば true。false の人はプロフィール画面で年を登録するまで、ほかの画面へ進めない。
  birth_year_known?: boolean;
  // 購入前チェック「未成年の方は保護者に許可を取ってください」を出す相手なら true（API が profile から判定）。
  purchase_notice_required?: boolean;
  // 確実に13歳未満なら true（API が判定）。申込み画面で早期に理由を出すために使う（本体 #2090）。
  under_13_not_allowed?: boolean;
  minor_under_16_required?: boolean;
  created_at: string;
  updated_at?: string;
};

export type ApiError = {
  error: {
    code: string;
    message: string;
    fields?: Record<string, string>;
    reasons?: string[];
    detections?: { field: string; terms: string[] }[];
  };
};

export type Product = {
  id: string;
  kind: "shoe" | "spike";
  brand: string;
  name: string;
  image_url: string;
  product_url: string;
  discontinued: boolean;
  review_count: number;
  avg_rating: number;
};

export type ProductReview = {
  id: string;
  product_id: string;
  rating: number;
  body: string;
  mine: boolean;
  created_at: string;
  // 書いた人の属性(任意)。足のサイズは「25.0〜25.5cm」のような幅でだけ返る。
  event?: string | null;
  event_label?: string | null;
  level?: string | null;
  level_label?: string | null;
  foot_size_label?: string | null;
  foot_width?: string | null;
  foot_width_label?: string | null;
  usage?: string | null;
  usage_label?: string | null;
};

type GuardianStatus = "pending" | "consented" | "declined" | "revoked";

type GuardianLimitYen = 1000 | 3000 | 5000 | null;

// 本人が自分で払う動画添削・追加相談の月の上限で、保護者が選べる金額。
type SelfPayLimitYen = 1500 | 3000 | 5000 | 10000;

export type CoachingGuardian = {
  status: GuardianStatus;
  // 保護者が払う契約（パーソナル指導など）にかかる月の上限。
  monthly_limit_yen: GuardianLimitYen;
  // 本人が自分で払う動画添削・追加相談の月の上限。
  self_pay_limit_yen: SelfPayLimitYen;
  allow_publish: boolean;
  consented_at: string | null;
  // 同意のリンクを送った保護者のメールアドレス。本人のアカウントにだけ返す。
  guardian_email?: string | null;
  // 今月、本人が自分で払った動画添削・追加相談の合計。本人のアカウントにだけ返す。
  month_spent_yen?: number | null;
};

export type CoachingMe = {
  birth_month: string | null;
  is_minor: boolean | null;
  guardian: CoachingGuardian | null;
  push_devices: number;
  // 動画添削を申し込めるか。支払いのある環境では誰でも true、支払いのない検証用では false（本体 #569、#1546）。
  review_open?: boolean;
};

export type GuardianPublic = CoachingGuardian & {
  guardian_name: string | null;
  relationship: "father" | "mother" | "other" | null;
  limit_options: GuardianLimitYen[];
  default_limit_yen: number;
  self_pay_limit_options: SelfPayLimitYen[];
  default_self_pay_limit_yen: SelfPayLimitYen;
  // このリンクで同意できるか（同意用のリンクで、まだ同意に使っていない）。
  can_consent: boolean;
  terms_version: string;
};

export type CoachTier = "coach";
export type CoachEvent =
  | "100m"
  | "200m"
  | "400m"
  | "800m"
  | "1500m"
  | "5000m"
  | "10000m"
  | "110mh"
  | "100mh"
  | "400mh"
  | "3000msc"
  | "high-jump"
  | "pole-vault"
  | "long-jump"
  | "triple-jump"
  | "shot-put"
  | "discus"
  | "hammer"
  | "javelin"
  | "race-walk"
  | "relay"
  | "heptathlon"
  | "decathlon";
export type CoachStatus = "pending" | "approved" | "rejected" | "suspended" | "withdrawn" | "ended";

// 記録ピルの表示モード（本体 #1191）。'active_coach' のとき記録の代わりに「現役コーチ」タグを出す。古い API では無い。
export type BestRecordDisplay = "best_record" | "active_coach";

export type CoachApplication = {
  name?: string;
  service_types: CoachingServiceType[];
  tier: CoachTier;
  events: CoachEvent[];
  best_record: string;
  best_record_display?: BestRecordDisplay;
  // 特集の指定と並び順（本体 #1193）。運営だけが変える。古い API では無い。
  is_featured?: boolean;
  featured_order?: number | null;
  achievements: string;
  years: number;
  sns_urls: string[];
  hitokoto: string;
  status: CoachStatus;
  // コーチの国（ISO 3166-1 alpha-2）。海外コーチ判定に使う（本体 #1593）。古い API では無い。
  country_code?: string;
  // 名前のカタカナ読み（本体 #1888）。運営だけが設定し、コーチ本人は読み取りのみ。未設定は空文字。古い API では無い。
  name_kana?: string;
  applied_at: string;
  reviewed_at: string | null;
  on_duty: boolean;
  // 実際に申込みを受け付けているか（本体 #2101）。受付ONでも国内・口座未登録なら false。古い API では無い。
  accepting?: boolean;
  // テスト用コーチか（本体 #2101）。公開一覧に出ず、運営だけが申込みを試せる。古い API では無い。
  is_test?: boolean;
  daily_cap: number;
  // 顔写真。登録していなければ空。
  photo_url: string;
  // いまの版のパーソナル指導の誓約をしたか。
  pledged: boolean;
  pledged_current?: boolean;
  pledge_version?: number | null;
  // 報酬の受け取り口座の登録が済み、受付やパーソナル指導の承諾ができるか。
  payouts_ready: boolean;
  // コーチが選んだ写真（最大4枚、本体 #1413）。ID と URL は同じ並び。古い API では無い。
  profile_photo_public_ids?: string[];
  profile_photo_urls?: string[];
  // 証拠リンク・証拠画像（本体 #1413）。運営だけが設定し、コーチ本人は読み取りのみ。未設定は空（管理一覧では null）。
  proof_url?: string | null;
  proof_image_url?: string;
};

// コーチへの報酬と、月ごとの送金。
export type CoachPayoutStatus = "pending" | "paid" | "failed";
type CoachPayout = {
  id: string;
  month: string;
  amount_yen: number;
  status: CoachPayoutStatus;
  paid_at: string | null;
};
type CoachEarning = {
  id: string;
  source: "review" | "personal" | "consultation" | "refund_compensation";
  gross_yen: number;
  share_percent: number;
  amount_yen: number;
  paid: boolean;
  created_at: string;
};
export type CoachEarnings = {
  // false のあいだは支払いなしのデモ版。
  payments: boolean;
  country_code?: string;
  status: CoachStatus;
  onboarding_allowed: boolean;
  stripe_linked: boolean;
  payouts_enabled: boolean;
  review_share: number;
  personal_fee: number;
  min_payout_yen: number;
  this_month_yen: number;
  unpaid_yen: number;
  next_payout_date: string | null;
  next_payout_yen: number | null;
  payouts: CoachPayout[];
  earnings: CoachEarning[];
};
export type AdminPayoutCoach = {
  payout_blockers?: string[];
  profile_id: string;
  name: string | null;
  tier: CoachTier;
  status: CoachStatus;
  country_code: string;
  stripe_linked: boolean;
  payouts_enabled: boolean;
  is_test: boolean;
  unpaid_yen: number;
  settleable_yen: number;
};
export type AdminWithdrawnUnpaid = {
  earnings: number;
  unpaid_yen: number;
  settleable_yen: number;
  open_payout_yen: number;
  oldest: string | null;
};
// 退会済み未送金の人別の内訳（本体 #2406）。former_coach_id が null の行は帰属未特定で、精算の記録の対象にしない。
export type AdminWithdrawnUnpaidCoach = AdminWithdrawnUnpaid & {
  former_coach_id: string | null;
  name: string | null;
  country_code: string | null;
};
export type AdminCoachPayout = CoachPayout & {
  coach_id: string | null;
  name: string | null;
  failure: string | null;
  created_at: string;
  method: "stripe" | "wise" | "manual";
};

// パーソナル指導のプラン。period は2週間か1か月、single は7日以内に終わる単発、
// trial はそのコーチの指導をはじめて受ける人だけが申し込める7日のお試し。
export type CoachingServiceType = "video_review" | "competition_support" | "in_person";
export type CoachingPlanKind = "period" | "single" | "trial";
// プランで「何が返ってくるか」。null か空なら、コーチが書いていない。
// video_reviews は動画への返答の回数（0 は回数を決めない）、menu_updates は練習メニューの作り方、reply_formats は返し方。
export type PlanMenuUpdates = "none" | "once" | "weekly";
export type PlanReplyFormat = "text" | "video";
// start_on_first_video は、期間を最初の動画が届いた日から数えるか。
export type PlanIncludes = {
  competition_name?: string | null;
  competition_date?: string | null;
  support_start_date?: string | null;
  call_count?: number;
  call_minutes?: number;
  venue_area?: string | null;
  venue_name?: string | null;
  session_count?: number;
  session_minutes?: number;
  travel_fee_yen?: number;
  max_participants?: number;
  // 未設定は以前からある指名プラン。
  service_type?: CoachingServiceType | null;
  additional_consultation_price_yen?: number | null;
  video_reviews: number | null;
  menu_updates: PlanMenuUpdates | null;
  reply_formats: PlanReplyFormat[];
  start_on_first_video: boolean;
};
export type CoachingPlan = PlanIncludes & {
  id: string;
  kind: CoachingPlanKind;
  title: string;
  description: string;
  duration_days: number;
  price_yen: number;
  capacity: number;
  published: boolean;
};

// パーソナル指導の申し込み。applied: コーチの返事待ち、active: 期間中、ended: 終わった、
// declined: コーチが断った、expired: 返事・同意・支払いがないまま期限が過ぎた、cancelled: 返事の前に取り下げた、
// refunded: 返金して途中で終わった。
export type CoachingContractStatus =
  | "applied"
  | "accepted"
  | "active"
  | "suspended"
  | "ended"
  | "refunded"
  | "declined"
  | "guardian_declined"
  | "expired"
  | "cancelled";
export type CoachingContract = PlanIncludes & {
  // 同意の記録が無いまま言語が異なるコーチと進行中のとき、申込者にだけ返る（本体 #2023）。
  translation_consent_prompt?: { ref_type: "contract"; ref_id: string } | null;
  preferred_dates?: string[];
  fulfillment_version?: number;
  fulfillment_state?: string;
  // 最初の動画から数えるプランで、動画が届いて期間を数え始めた時刻。
  clock_started_at: string | null;
  id: string;
  plan_id: string;
  plan_kind: CoachingPlanKind;
  plan_title: string;
  plan_description?: string | null;
  duration_days: number;
  price_yen: number;
  event: CoachEvent;
  goal: string;
  current_record: string;
  message: string;
  minor: boolean;
  // Stripe の支払いがある申し込み。false はデモ版（支払いなし）。
  payment_required: boolean;
  status: CoachingContractStatus;
  respond_by: string;
  responded_at: string | null;
  // コーチが承諾したあと、保護者の同意や支払いを済ませる期限。
  start_by: string | null;
  suspended_at: string | null;
  starts_at: string | null;
  ends_at: string | null;
  created_at: string;
  // 保存期間（期間の終わりから1年）を過ぎて、やりとりを消した日時。
  messages_purged_at: string | null;
  // やりとり欄が見られなくなる時刻（契約の終わり）。期間が決まる前は null。
  messages_view_until?: string | null;
  // やりとり欄に添付された動画ファイルの削除が完了した日時。
  videos_purged_at?: string | null;
  role?: "requester" | "coach" | "guardian";
  rating?: { stars: number; rated_at: string } | null;
  // 申し込んだ選手のユーザーID（運営の契約詳細だけに付く。コーチ・選手本人・保護者向けには出さない）。
  requester_id?: string;
  coach?: { id: string; name: string | null; photo_url: string };
  // 支払い画面を開いただけのものは含まない。
  payment?: CoachingPayment | null;
  // 保護者のページだけ: 保護者がこの申し込みに同意したか。
  guardian_consented?: boolean;
};

export type CoachingPayment = {
  status: "paid" | "refunded" | "partially_refunded";
  amount_yen: number;
  refunded_yen: number;
  paid_at: string;
  refunded_at: string | null;
};

// 運営のパーソナル指導の一覧。会話の中身は含まない。
export type AdminCoachingContract = {
  refund_amount_yen?: number | null;
  fulfillment_version?: number;
  fulfillment_state?: string;
  delivered_units?: number;
  total_units?: number;
  id: string;
  plan_title: string;
  plan_kind: CoachingPlanKind;
  duration_days: number;
  price_yen: number;
  minor: boolean;
  status: CoachingContractStatus;
  starts_at: string | null;
  ends_at: string | null;
  created_at: string;
  payment_required: boolean;
  // 空文字はまだ支払いがない。
  payment_status: "" | CoachingPayment["status"];
  refunded_yen: number;
  requester_id: string | null;
  coach_name: string | null;
  report_count: number;
  requester_blocked: number;
  coach_blocked: number;
};

export type CoachingBlockedAccount = {
  profile_id: string;
  blocked: number;
  last_blocked_at: string;
};

export type CoachingAccessLog = {
  id: string;
  admin_id: string;
  report_id: string;
  opened_at: string;
};

// コーチが送る練習メニュー。
// period は対象期間、note は全体への一言（今週の狙いなど）。どちらも任意。
export type PlanMenu = { title: string; period?: string; note?: string; days: { day: string; content: string }[] };

// パーソナル指導のやりとり欄の1通。
export type CoachingMessage = {
  review_submission_id?: string | null;
  id: string;
  sender_role: "requester" | "coach" | "guardian";
  mine: boolean;
  sender_active: boolean;
  body: string;
  video_url: string | null;
  thumbnail_url: string | null;
  // メッセージに添付された動画ファイルを削除した。
  video_purged?: boolean;
  menu: PlanMenu | null;
  created_at: string;
  // 言語の異なるコーチとのやり取りの訳（本体 #916・#1912）。訳の言語で body_en／body_ja、メニューは menu_ja／menu_en。
  // 対象外・訳が無い・古いときは null。
  body_en?: string | null;
  body_ja?: string | null;
  menu_ja?: PlanMenu | null;
  menu_en?: PlanMenu | null;
  // 表示状態（本体 #1567）。古い API では無い。
  body_translation_state?: TranslationState;
  // システムメッセージの種別（不在日・対面・通話の状態文）。通常メッセージは null/undefined。
  system_kind?: string | null;
  menu_translation_state?: TranslationState;
};

// 翻訳の表示状態（本体 #1567）。API が閲覧者ごとに返す。
export type TranslationState = "ready" | "pending" | "failed" | "not_applicable";

// 申し込む画面に出すプランとコーチ。
// コーチの特商法の表記。表記不要のコーチは要否だけで、登録情報は返らない。
export type PublicCommerce =
  | { required: false }
  | { required: true; registered: false }
  | { required: true; registered: true; legal_name: string; address: string; phone: string };

// 電話番号は (2) のコーチだけが金庫に登録する。表記要のプランでは、本人が確認した版の値だけが公開される。
export type CoachIdentity = { legal_name: string; address: string; phone: string };

export type CoachCommerce = {
  required: boolean;
  forced: boolean;
  exempt_declared_at: string | null;
  checklist_version: number;
  checklist: string[];
  identity: CoachIdentity | null;
  identity_revision: string | null;
  plans: { id: string; title: string; authorized: boolean }[];
};

export type PublicCoachingPlan = {
  // false のあいだは支払いなしのデモ版。
  payments: boolean;
  plan: CoachingPlan;
  // locale はコーチの表示言語（本体 #2023。翻訳同意の黄色枠の判定に使う）。古い API では無い。
  coach: { id: string; name: string | null; name_en?: string | null; photo_url: string; tier: CoachTier; events: CoachEvent[]; country_code?: string; locale?: string };
  commerce?: PublicCommerce;
};

export type ReviewFocus = "start" | "acceleration" | "top-speed" | "takeoff" | "arm" | "contact" | "rhythm" | "other";
export type ReviewStatus = "awaiting_payment" | "queued" | "offered" | "in_review" | "needs_info" | "returned" | "clarifying" | "expired";

// 返却前の「内容確認のための差し戻し」の種類。
export type ReviewInfoReason = "focus" | "scene" | "goal" | "mismatch" | "other";

// 差し戻しの履歴。コーチの質問、再提出期限、再提出前の相談内容。1依頼1回だけ。
export type ReviewInfoRequest = {
  body: string;
  reason: ReviewInfoReason | null;
  requested_at: string;
  from_status: "offered" | "in_review";
  resubmit_by: string;
  original_question: string | null;
  video_replaced: boolean;
  resubmitted_at: string | null;
};

// 引受後・返却前にコーチが辞退した記録。辞退した依頼は終了（expired）になる。
export type ReviewWithdrawal = {
  reason_code?: string | null;
  withdrawn_at: string;
  from_status: "in_review" | "needs_info";
  reason: string | null;
};

export type ClarifyReason = "term" | "drill" | "fix" | "other";
export type HelpfulAnswer = "yes" | "some" | "no";

// コーチの返答。運営が隠したものは hidden だけが返る。
export type ReviewResponse =
  | { hidden: true; created_at: string }
  | {
      hidden: false;
      // スタンダードの回答の型の欄。プレミアム（本体 #1053）では null で、代わりに sections と summary が入る。
      good_point: string;
      fix_points: string[];
      drill: string;
      hitokoto: string | null;
      // プレミアムの返却：動画ごとの記入（旧依頼はグループごとの記入と最後のまとめ）。スタンダードでは sections は無く summary は null。
      sections?: PremiumSection[];
      summary?: string | null;
      // 回答の新しい型の3欄（本体 #1013）。この型より前の返答は null で、表示では節ごと出さない。訳は付かない。
      cue?: string | null;
      success_criteria?: string | null;
      next_video?: string | null;
      // 見本動画と見どころ（本体 #1177）。本体 #2052 で新しい回答には付かなくなり、既存の回答だけに残る。
      demo_video_url: string | null;
      demo_video_note?: string | null;
      // 注釈写真（本体 #2052）。スタンダードは group_position が null、プレミアムはグループの位置。古い API では無い。
      annotation_photos?: ReviewAnnotationPhoto[];
      created_at: string;
      clarify_reason: ClarifyReason | null;
      // 返却後の確認質問と補足（本体 #1181）。新しい質問は自由記述だけで clarify_reason は null。
      clarify_body?: string | null;
      clarify_requested_at: string | null;
      clarification: string | null;
      clarified_at: string | null;
      // 言語の異なるコーチのペアの訳（本体 #1181・#1912）。質問は選手側の文、補足はコーチの文。対象外・訳が無い・古いときは null。古い API では無い。
      clarify_body_en?: string | null;
      clarify_body_ja?: string | null;
      clarification_ja?: string | null;
      clarification_en?: string | null;
      clarify_body_en_translation_state?: TranslationState;
      clarify_body_ja_translation_state?: TranslationState;
      clarification_ja_translation_state?: TranslationState;
      clarification_en_translation_state?: TranslationState;
      helpful_asked: boolean;
      // コーチの回答の訳（本体 #916・#1912）。和訳は *_ja、英訳は *_en。対象外・訳が無い・古いときは null。
      good_point_ja?: string | null;
      good_point_en?: string | null;
      fix_points_ja?: string[] | null;
      fix_points_en?: string[] | null;
      drill_ja?: string | null;
      drill_en?: string | null;
      hitokoto_ja?: string | null;
      hitokoto_en?: string | null;
      cue_ja?: string | null;
      cue_en?: string | null;
      success_criteria_ja?: string | null;
      success_criteria_en?: string | null;
      next_video_ja?: string | null;
      next_video_en?: string | null;
      demo_video_note_ja?: string | null;
      demo_video_note_en?: string | null;
      summary_ja?: string | null;
      summary_en?: string | null;
      // 表示状態（本体 #1567）。古い API では無い。
      good_point_ja_translation_state?: TranslationState;
      good_point_en_translation_state?: TranslationState;
      fix_points_ja_translation_state?: TranslationState;
      fix_points_en_translation_state?: TranslationState;
      drill_ja_translation_state?: TranslationState;
      drill_en_translation_state?: TranslationState;
      hitokoto_ja_translation_state?: TranslationState;
      hitokoto_en_translation_state?: TranslationState;
      cue_ja_translation_state?: TranslationState;
      cue_en_translation_state?: TranslationState;
      success_criteria_ja_translation_state?: TranslationState;
      success_criteria_en_translation_state?: TranslationState;
      next_video_ja_translation_state?: TranslationState;
      next_video_en_translation_state?: TranslationState;
      demo_video_note_ja_translation_state?: TranslationState;
      demo_video_note_en_translation_state?: TranslationState;
      summary_ja_translation_state?: TranslationState;
      summary_en_translation_state?: TranslationState;
      // 依頼に固定した追加項目の回答（本体 #1086）。古い API では無い。
      offer_items?: ReviewResponseItem[];
    };

type ReviewResponseItem = {
  title: string; body: string;
  title_ja?: string | null; title_en?: string | null; body_ja?: string | null; body_en?: string | null;
  title_ja_translation_state?: TranslationState; title_en_translation_state?: TranslationState;
  body_ja_translation_state?: TranslationState; body_en_translation_state?: TranslationState;
};

type ReviewRating = {
  stars: number | null;
  helpful: HelpfulAnswer | null;
};

// 動画添削で選べるコーチ。料金はどのコーチでも同じなので値段は持たない。人気の指標（件数・評価）も持たない。
export type ReviewCoachOption = {
 prices?: import("@/lib/base-price").PriceQuotes;
  id: string; name: string | null; photo_url: string; events: CoachEvent[]; years: number; best_record: string; best_record_display?: BestRecordDisplay; achievements: string;
  // 名前の英訳（本番点検 12/22。英語表示で coachDisplayText に渡す）。訳が無い・古い API では null か無い。
  name_en?: string | null;
  // このコーチのいま有効なスタンダード価格（本体 #1052）。古い API では無い。
  price_yen?: number;
  // プレミアムの指名候補（?plan=premium）にだけ入る、そのコーチのプレミアム価格（本体 #1053）。
  premium_price_yen?: number;
  // スタンダードの指名候補にだけ入る、このコーチのいま有効な追加項目のタイトル（本体 #1086）。申込確認の「得られるもの」に使う。
  offer_items?: string[];
  // コーチの所在国（本体 #1557。海外コーチの特定同意の表示に使う）。古い API では無い。
  country_code?: string;
  // コーチの表示言語（本体 #2023。翻訳同意の黄色枠を出すかの判定に使う）。古い API では無い。
  locale?: string;
};

// プレミアム（本体 #1053、#2285 で動画単位）。新規は動画1本ごとに記入欄と回答欄を持つ。既存の旧依頼だけテーマごとのグループ構造で残る。kind は旧依頼のテーマのテンプレ：レース／スタート／後半／トレーニング（practice）／その他（other）。
export type PremiumKind = "race" | "start" | "second_half" | "practice" | "other";
// API が返すプレミアムの形（本体 #2285）。video は動画単位、group は既存の旧グループ構造。古い API では無い。
export type PremiumFormat = "video" | "group";
type ReviewPlan = "standard" | "premium";

// プレミアムの動画1本。タイム・風速は任意入力で、コンディションは旧依頼だけに残る（未入力は null）。
type PremiumVideo = {
  position: number;
  video_url: string | null;
  thumbnail_url: string | null;
  race_time?: string | null;
  wind_speed?: string | null;
  body_condition?: string | null;
  // 動画の中でどの選手か（本体 #1175）。グループの種別を問わず入る。この欄より前の既存依頼・古い API では null か無い。
  subject_description?: string | null;
  subject_description_en?: string | null;
  subject_description_ja?: string | null;
  body_condition_en?: string | null;
  body_condition_ja?: string | null;
  subject_description_en_translation_state?: TranslationState;
  subject_description_ja_translation_state?: TranslationState;
  body_condition_en_translation_state?: TranslationState;
  body_condition_ja_translation_state?: TranslationState;
};

// 動画単位では1動画分の入れ物、旧依頼では動画のグループ。title は見出し（動画単位では「動画n」、旧依頼ではテーマ名）、focus_note は選手の記入欄（必須）。
export type PremiumVideoGroup = {
  position: number; kind: PremiumKind; title: string; focus_note: string | null; videos: PremiumVideo[];
  title_en?: string | null; title_ja?: string | null; focus_note_en?: string | null; focus_note_ja?: string | null;
  title_en_translation_state?: TranslationState; title_ja_translation_state?: TranslationState;
  focus_note_en_translation_state?: TranslationState; focus_note_ja_translation_state?: TranslationState;
};

// 返却の記入。動画単位では動画ごと、旧依頼ではグループごと。title はその見出し。
export type PremiumSection = {
  group_position: number; title: string; body: string;
  title_en?: string | null; title_ja?: string | null; body_ja?: string | null; body_en?: string | null;
  title_en_translation_state?: TranslationState; title_ja_translation_state?: TranslationState;
  body_ja_translation_state?: TranslationState; body_en_translation_state?: TranslationState;
};

// 選手の依頼一覧（GET /v1/me/coaching/requests）の1行。一覧ページが使う項目だけ（本体 #1072 の6項目＋プレミアムの印の plan、本体 #1053）。
export type MyReviewRequestListItem = {
  health_hold?: boolean;
  health_masked?: boolean;
  id: string;
  plan: ReviewPlan;
  event: CoachEvent;
  // プレミアムの複数種目（本体 #1882）。古い API では無い（event の1件として扱う）。
  events?: CoachEvent[];
  status: ReviewStatus;
  canceled_at: string | null;
  withdrawal: ReviewWithdrawal | null;
  created_at: string;
  // 回答の届いた詳細を選手が開いた時刻（本体 #2095）。開いていなければ null、古い API では無い。
  athlete_opened_at?: string | null;
};

export type ReviewRequest = {
  health_hold?: boolean;
  health_masked?: boolean;
  // スタンダード／プレミアム（本体 #1053）。古い API では無い（スタンダードとして扱う）。
  plan?: ReviewPlan;
  // プレミアムの依頼にだけ入る、動画（旧依頼ではグループ）ごとの入れ物と本数。
  premium_groups?: PremiumVideoGroup[];
  premium_format?: PremiumFormat;
  video_count?: number;
  started_at?: string | null;
  canceled_at?: string | null;
  requested_coach_id?: string | null;
  requested_coach_name?: string;
  // 同意の記録が無いまま言語が異なるコーチと進行中のとき、申込者にだけ返る（本体 #2023）。
  translation_consent_prompt?: { ref_type: "review"; ref_id: string } | null;
  base_price_yen?: number;
  // クーポンで引いた額（本体 #1031）。古い API では無い。
  coupon_discount_yen?: number;
  total_price_yen?: number;
  cash_price_yen?: number;
  // 過去の依頼の表示互換（本体 #1909 でチケット申込みは廃止。新規申込では常に false）。
  use_tickets?: boolean;
  // ドルの依頼では null（円価格×70%はドルの報酬と一致しないため出さない。本体 #2487）。
  coach_reward_yen?: number | null;
  // ドルの依頼だけ true。報酬はドル建ての報酬記録の額（coach_reward）で、記録がまだ無ければ null。
  usd_order?: boolean;
  coach_reward?: { currency: "USD" | "GBP" | "JPY"; amount_minor: number } | null;
  id: string;
  tier: CoachTier;
  event: CoachEvent;
  // プレミアムの複数種目（本体 #1882）。古い API では無い（event の1件として扱う）。
  events?: CoachEvent[];
  focus: ReviewFocus[];
  question?: string;
  // 申込で選手が任意で書いた選手情報（本体 #1013 補足）。未入力は null。
  pb?: string | null;
  goal_time?: string | null;
  wind_speed?: string | null;
  body_condition?: string | null;
  // 申込で選手が任意で書いた「意識していること」（本体 #1093）。未入力は null。
  focus_note?: string | null;
  // 申込で選手が書いた「動画の中でどの選手か」（必須・本体 #1175）。この欄より前の既存依頼・古い API では null か無い。
  subject_description?: string | null;
  status: ReviewStatus;
  due_at: string;
  created_at: string;
  // 返却した時刻（本体 #1014）。返却前の状態では null。
  returned_at?: string | null;
  // 保持期限や削除要求によって動画ファイルへのアクセスを止めた後は null。
  video_url: string | null;
  thumbnail_url: string | null;
  videos_purged?: boolean;
  // コーチが内容確認のために差し戻したときだけ入る。
  info_request?: ReviewInfoRequest | null;
  // 言語の異なるコーチとのやり取りの訳（本体 #916・#1912）。相談文・申込自由記述は選手側の文、差し戻しの質問はコーチの文。
  // 対象外・訳が無い・古いときは null。
  question_en?: string | null;
  question_ja?: string | null;
  info_request_ja?: string | null;
  info_request_en?: string | null;
  subject_description_en?: string | null;
  subject_description_ja?: string | null;
  focus_note_en?: string | null;
  focus_note_ja?: string | null;
  body_condition_en?: string | null;
  body_condition_ja?: string | null;
  question_en_translation_state?: TranslationState;
  question_ja_translation_state?: TranslationState;
  info_request_ja_translation_state?: TranslationState;
  info_request_en_translation_state?: TranslationState;
  subject_description_en_translation_state?: TranslationState;
  subject_description_ja_translation_state?: TranslationState;
  focus_note_en_translation_state?: TranslationState;
  focus_note_ja_translation_state?: TranslationState;
  body_condition_en_translation_state?: TranslationState;
  body_condition_ja_translation_state?: TranslationState;
  // コーチが引受後に辞退したときだけ入る。
  withdrawal?: ReviewWithdrawal | null;
  // 依頼の作成時に固定した追加項目のタイトル（本体 #1086）。古い API では無い。
  offer_items?: string[];
  // 回答の文字数下限の版（本体 #1924）。版1以上の依頼でだけ下限を出す。古い API では無い。
  answer_min_length_version?: number;
  // 詳細を開いたときだけ付く。
  response?: ReviewResponse | null;
  response_reported?: boolean;
  rating?: ReviewRating | null;
  // 返答が届いたあとにだけ入る。
  coach?: ReviewCoach | null;
  // 詳細を開いたときだけ付く。支払い画面を開いただけのものは含まない。
  payment?: ReviewPayment | null;
  // 割引の種類（本体 #2492）。選手本人の詳細にだけ付く。種類の記録が無い古い依頼・割引なしは null。
  discount_kind?: "referral_code" | "coupon" | null;
  usd_payment?: ReviewUsdPayment | null;
  // 選手本人の詳細にだけ付く。返却後の匿名の感想を送ったかどうか（本体 #911）。
  feedback_submitted?: boolean;
  // 選手本人の詳細にだけ付く。返却後の無料の確認質問（本体 #1181）のフォームを出してよいか
  // （返却済み・返却から7日以内・未使用・返答が隠されていない・メッセージ機能が開いている）。
  // 送った直後と、支払い画面を開き直したときだけ付く。
  checkout_url?: string;
};

// 支払い方法。card は Apple Pay・Google Pay を含む（仮押さえして返却で確定）。paypay はその場で払う。
export type ReviewPayMethod = "card" | "paypay";

// 米国（ドル払い）の依頼の請求（本体 #2487）。選手本人の詳細にだけ付き、円の依頼では null。
// ドルの依頼では base_price_yen・cash_price_yen・coupon_discount_yen・payment は null になる。
export type ReviewUsdPayment = {
  currency: "USD";
  price_cents: number;
  discount_cents: number;
  // 割引の種類。割引なしは null。
  discount_kind: "referral_code" | "coupon" | null;
  tax_cents: number;
  // 税込みの総額（実際に請求した額）。
  total_cents: number;
  status: "paid" | "refund_pending" | "partially_refunded" | "refunded";
};

type ReviewPayment = {
  method: ReviewPayMethod;
  amount_yen: number;
  // authorized: 仮押さえ中。captured: 確定。canceled: 取り消し。refunded: 返金。
  status: "authorized" | "captured" | "canceled" | "refunded";
  captured_at: string | null;
  canceled_at: string | null;
  refunded_at: string | null;
};

export type CoachProbationResponse = {
  request_id: string;
  coach_id: string;
  coach_name: string | null;
  nth: number;
  tier: CoachTier;
  event: CoachEvent;
  // 申込の種類（本体 #1288）。プレミアムの返答はスタンダードの欄が null で、代わりに sections と summary が入る。
  plan?: string;
  good_point: string | null;
  fix_points: string[] | null;
  drill: string | null;
  summary?: string | null;
  sections?: PremiumSection[] | null;
  hitokoto?: string | null;
  // 回答の新しい型の3欄（本体 #1013）。この型より前の返答は null。
  cue?: string | null;
  success_criteria?: string | null;
  next_video?: string | null;
  clarification: string | null;
  created_at: string;
  hidden_at: string | null;
  // 回答の追加項目（本体 #1086 補足 S8）。古い API では無い。
  offer_items?: ReviewResponseItem[];
};

// コーチに見せる選手からの感想（本体 #911、#1883 で即時・非匿名化）。
// 匿名分（#1883 以前に送られたもの）は本文だけ。非匿名分は依頼ID・種目・送信日が付く。
export type CoachFeedback = {
  id: string;
  body: string;
  anonymous: boolean;
  request_id?: string;
  event?: string;
  created_at?: string;
};

// コーチに見せる依頼。動画は引き受けたあとにだけ付く。
// 運営者がコーチに委託するときの取引条件(フリーランス保護法3条)。文面は API が作る。
export type WorkOrderTerms = {
  items: { label: string; value: string }[];
  amount_yen: number;
  deliver_by: string;
  payment_due: string;
  // 版2以前の通知にだけある(繰越1回までだったころの翌々月15日)。
  carried_due?: string;
  consigned_at: string;
};

export type WorkOrder = { id: string; terms_version: number; terms: WorkOrderTerms; created_at: string; delivered_at?: string };

export type CoachReviewRequest = Omit<ReviewRequest, "video_url" | "thumbnail_url" | "rating"> & {
  athlete_minor?: boolean;
  video_url?: string;
  thumbnail_url?: string;
  work_order?: WorkOrder;
};

type ReviewOffer = {
  id: string;
  expires_at: string;
  request: CoachReviewRequest;
  terms?: WorkOrderTerms;
};

export type CoachRequests = {
  offers: ReviewOffer[];
  reviewing: CoachReviewRequest[];
  // 返却済み・補足回答待ちの履歴（本体 #1014）。返却の新しい順に最大100件。履歴の画面だけが読むので任意にしておく。
  completed?: CoachReviewRequest[];
};

export type ReviewEstimate = {
  due_at: string;
  coaches_on_duty: boolean;
  // false のあいだは支払いなしのデモ版。
  payments: boolean;
  price_yen: number;
};

export type CoachInvite = {
  code: string;
  label: string;
  /** 誰に渡すかの運営用メモ（本体 #1465）。本人確認には使わない。 */
  intended_for?: string;
  /** 渡す相手のメール（穴調査 2-6）。このメールでログインしたアカウントだけが使える。以前の発行は null。 */
  intended_email?: string | null;
  name: string;
  events?: CoachEvent[];
  best_record?: string;
  best_record_display?: BestRecordDisplay;
  achievements?: string;
  years?: number;
  sns_urls?: string[];
  hitokoto?: string;
  photo_public_id?: string;
  country_code: string;
  desired_standard_price_yen?: number | null;
  desired_premium_price_yen?: number | null;
  created_at: string;
  /** 有効期限（発行から30日、本体 #1465 の180日を穴調査 2-6 で短縮。以前の発行は180日）。過ぎた未使用コードは使えない。 */
  expires_at?: string;
  used_by: string | null;
  used_at: string | null;
};

export type AdminCoachApplication = Omit<CoachApplication, "status"> & {
  profile_id: string;
  status: CoachStatus;
  // 受け取り口座の登録状態。承認済みカードで表示する。
  stripe_linked: boolean;
  payouts_enabled: boolean;
  // 打診の順番から外す判定に使う★（運営が戻したあとのものだけ）。
  rating_count: number;
  rating_average: number;
  rating_paused: boolean;
  photo_url: string;
  // コーチの国（ISO 3166-1 alpha-2、本体 #932）。運営が設定する。
  country_code: string;
  // 応募フォームの希望価格（円、本体 #1052）。未入力なら null。承認は価格申請の一覧で行う。
  desired_standard_price_yen?: number | null;
  desired_premium_price_yen?: number | null;
  // 証拠画像の public_id（本体 #1413）。運営が現在の値を保ったまま保存し直すために返る。未設定は null。
  proof_image_public_id?: string | null;
};

// 依頼する前に見られるコーチ一覧の1人。★はこれまでの全部。
export type PublicCoach = {
 prices?: import("@/lib/base-price").PriceQuotes;
 standard_available?: boolean;
  service_types: CoachingServiceType[];
  id: string;
  name: string | null;
  name_en?: string | null;
  // 名前のカタカナ読み（本体 #1888）。運営だけが設定する。未設定は空文字。古い API では無い。
  name_kana?: string;
  hitokoto_en?: string | null;
  achievements_en?: string | null;
  best_record_en?: string | null;
  photo_url: string;
  tier: CoachTier;
  events: CoachEvent[];
  best_record: string;
  best_record_display?: BestRecordDisplay;
  achievements: string;
  years: number;
  sns_urls: string[];
  hitokoto: string;
  // 特集ページの証拠リンク・証拠画像（運営のみ設定）とコーチが選んだ写真（最大4枚、本体 #1413）。未設定は空文字・空の配列。
  proof_url?: string;
  proof_image_url?: string;
  profile_photo_urls?: string[];
  rating_count: number;
  rating_average: number;
  // 1回プランの受付状態と、一覧の国旗に使う国（ISO 3166-1 alpha-2、本体 #932）。
  on_duty: boolean;
  // 容量満杯表示 (A15)。古い API では無い。
  capacity_full?: boolean;
  country_code: string;
  // パーソナル指導の公開中のプラン。安い順。
  plans: CoachingPlan[];
  // 1ヶ月プランの無料相談の入口。相談を受け付けていないコーチは null。
  support_consult?: import("./support-consult").PublicSupportConsult | null;
  // いま有効な価格（本体 #1052）。スタンダードは未設定のコーチでも共通の価格が入る。プレミアムは未設定なら null。古い API では無い。
  review_price_yen?: number | null;
  // プレミアムの価格（本体 #1053）。価格がないコーチは null で、プレミアムタブに出ない。
  premium_price_yen?: number | null;
  // 本人確認の担い手（本体 #1155）。国内＝Stripe の口座手続き完了、海外＝運営が Wise の登録名を確認済み。未確認は null。古い API では無い。
  identity_verifier?: "stripe" | "wise" | null;
  // コーチ詳細にだけ入る、いま有効な追加項目のタイトル（原文のまま）と見本動画（本体 #1086）。一覧には無い。
  offer_items?: string[];
  demo_videos?: import("./coach-offer").CoachDemoVideo[];
};

// 返答と一緒に利用者へ見せるコーチのプロフィール。
type ReviewCoach = {
  id?: string;
  name: string | null;
  photo_url: string;
  tier: CoachTier;
  events: CoachEvent[];
  best_record: string;
  best_record_display?: BestRecordDisplay;
  achievements: string;
  years: number;
  // 担当コーチの SNS・ホームページ（本体 #1124）。古い API には無いので任意。
  sns_urls?: string[];
};

// サポートプランの入口の一覧の1人。人気の指標（★・件数・残り枠）は持たない。
export type SupportPlanCoach = {
  id: string;
  name: string | null;
  name_en?: string | null;
  // 名前のカタカナ読み（本体 #1888）。運営だけが設定する。未設定は空文字。古い API では無い。
  name_kana?: string;
  photo_url: string;
  events: CoachEvent[];
  kinds: ("competition_support" | "in_person")[];
  competition_support?: import("./support-consult").PublicSupportConsult | null;
  in_person?: {
    plans: { id: string; title: string; price_yen: number; session_minutes: number; venue_area: string }[];
    min_price_yen: number;
    areas: string[];
    reception: { status: "open" | "paused" };
  } | null;
};

// 注釈写真（本体 #2052）。コーチが選手動画のコマに描き込んだ静止画。url は署名付きで、保持期限・削除の後は null・expired が true。
export type ReviewAnnotationPhoto = {
  id: string;
  group_position: number | null;
  url: string | null;
  expired: boolean;
  width?: number;
  height?: number;
};
