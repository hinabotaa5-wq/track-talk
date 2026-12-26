// 表示言語の辞書（本体 #521・#530）。対応言語は当面 ja / en。
// #530（運営者決定 2026-11-11）：en を選んだら画面上のシステム文言はすべて英語にする。
// 未訳を日本語で出すことを仕様にしない。辞書の漏れは lib/i18n-coverage.test.ts で検出する。
//
// 文言の出し方は2通り：
// - t(locale, "キー")：#521 からのキー方式（共通部分・コーチ導線）。en はキーをすべて持つ。
// - L("日本語の文言", vars)：#530 で全画面に広げた方式。日本語の文言そのものを鍵に英語辞書（i18n-en.ts）を引く。
//   いまの表示言語は LocaleProvider が setActiveLocale で決める。言語が変わると画面を描き直す（key を変える）ので、
//   描画中に呼ぶ L はいつも新しい言語を返す。

export type Locale = "ja" | "en";

// 表示言語の唯一の決め方：ブラウザ言語の自動判定（運営者決定 2026-11-13）。
// ログイン状態・端末保存・プロフィール locale は表示言語に使わない。
// 対応言語は ja / en のみ。en で始まる値（en, en-US, en-GB 等）だけ英語にし、それ以外は日本語。
export function detectBrowserLocale(): Locale {
  if (typeof navigator === "undefined") return "ja";
  let candidates: readonly unknown[] = [];
  try {
    candidates = [navigator.language, ...(Array.isArray(navigator.languages) ? navigator.languages : [])];
  } catch {
    return "ja";
  }
  for (const candidate of candidates) {
    if (typeof candidate !== "string" || candidate.length === 0) continue;
    const lang = candidate.toLowerCase();
    if (lang.startsWith("en")) return "en";
    if (lang.startsWith("ja")) return "ja";
    // ja / en 以外（es-US 等）は飛ばし、次の希望言語を見る。
  }
  return "ja";
}

// 管理画面（/admin 配下）は運営者専用で、ブラウザ言語によらず日本語で出す（本体 #530 の運営者決定 2026-11-11、#2423）。
// コーチ画面（/coach）・マイページは従来どおりブラウザ言語で決める。
export function isJapaneseOnlyPath(pathname: string | null | undefined): boolean {
  return typeof pathname === "string" && /^\/admin(?:\/|$)/i.test(pathname);
}

// /en 配下（英語版の共有用 URL：/en・/en/coaching・/en/coach/requests/…）は、タブ名・共有用メタを英語で返している。
// 本文と html の lang もそれに揃え、ブラウザ言語によらず英語で出す（本体 #2421）。それ以外の経路は従来どおりブラウザ言語で決める。
export function isEnglishPath(pathname: string | null | undefined): boolean {
  return typeof pathname === "string" && /^\/en(?:\/|$)/.test(pathname);
}

const ja = {
  "nav.main": "メイン",
  "nav.home": "フィード",
  "nav.competitions": "大会",
  "nav.coach": "コーチ",
  "nav.memo": "メモ",
  "nav.injury": "ケガ",
  "nav.me": "マイページ",

  "common.loading": "読み込み中...",
  "common.save": "保存",
  "common.sending": "送っています",
  "common.back": "戻る",
  "common.sendFailed": "送信に失敗しました",

  "register.title": "新規登録",
  "register.email": "メール",
  "register.password": "パスワード（8文字以上）",
  "register.submit": "登録",
  "register.google": "Googleで登録",
  "register.hasAccount": "アカウントがある場合は",
  "register.login": "ログイン",
  "register.residenceCountry": "居住国",
  "register.residenceState": "居住している州・地域",
  "register.selectResidence": "選択してください",
  "register.residenceJP": "日本",
  "register.residenceUS": "米国",
  "register.residenceOther": "その他",
  "register.statesAndDC": "米国50州とワシントンDC",
  "register.territories": "米国の準州",
  "register.dateOfBirth": "生年月日",
  "register.dateOfBirthHint": "年齢確認のために使います。生年月日の実値は保存しません。",
  "register.verifyAge": "年齢を確認",
  "register.language": "表示言語",
  "register.languageHint": "あとからマイページの設定で変えられます。",
  "register.language.ja": "日本語",
  "register.language.en": "English",

  "login.title": "ログイン",
  "login.email": "メール",
  "login.password": "パスワード",
  "login.submit": "ログイン",
  "login.noAccount": "アカウントがない場合は",
  "login.forgot": "パスワードを忘れた",
  "login.contact": "ログインできないときのお問い合わせ",

  "mypage.title": "マイページ",
  "profile.settingsTitle": "種目の変更",
  "profile.onboardingTitle": "種目を決めよう",
  "profile.onboardingHint": "使い始めるのに必要です。種目はあとから変えられます。",
  "profile.birthYearTitle": "生まれた年を登録してください",
  "profile.birthYearOnlyHint": "続けて使うには、生まれた年の登録が必要です。",
  "profile.birthYear": "生まれた年",
  "profile.birthYearPlaceholder": "選択してください",
  "profile.birthYearHint": "年齢層の把握と、未成年の方への案内に使います。登録後は変更できません。",
  "profile.event": "種目",
  "profile.language": "表示言語",
  "profile.languageHint": "選ぶとすぐに切り替わります。「保存」でアカウントに保存します。",
  "profile.saved": "プロフィールを更新しました。",

  "notify.title": "通知",
  "notify.unread": "通知、未読{count}件",
  "notify.markAll": "すべて既読",
  "notify.empty": "通知はありません",
  "notify.loadError": "通知を読み込めませんでした",
  "notify.retry": "もう一度読み込む",
  "notify.latestOnly": "最新{count}件を表示しています（全{total}件）",
  "notify.readError": "既読にできませんでした",
  "notify.linkGone": "相手が退会したため、このページは表示できません",
  "notify.read": "既読",
  "notify.unreadLabel": "未読",

  "notify.recruitment_post": "新しい募集",
  "notify.comment": "コメントがありました",
  "notify.comment_reply": "あなたのコメントに返信がありました",
  "notify.post_like": "いいねがありました",
  "notify.practice_application": "参加申請がありました",
  "notify.practice_accepted": "参加が承認されました",
  "notify.practice_rate": "解散しました。評価しあってください",
  "notify.injury_update": "復帰の経過が更新されました",
  "notify.review_offer": "添削の依頼が届きました",
  "notify.review_offer_reminder": "添削の返却期限が近づいています",
  "notify.review_accepted": "コーチが添削の依頼を引き受けました",
  "notify.review_nomination_ended": "指名された添削の依頼が終了しました",
  "notify.review_expired": "添削の依頼が期限を過ぎました",
  "notify.review_returned": "添削の返答が届きました",
  "notify.review_clarify": "添削の補足を頼まれました",
  "notify.review_clarified": "添削の補足が届きました",
  "notify.review_info_request": "コーチから依頼内容の確認が届きました",
  "notify.review_resubmitted": "差し戻した依頼が再提出されました",
  "notify.review_resubmitted_after_accept": "差し戻した依頼が再提出されました",
  "notify.review_withdrawn": "コーチが依頼を返却しました",
  "notify.review_helpful_ask": "アドバイスは役に立ちましたか",
  "notify.message": "お知らせ",

  "coach.title": "コーチ画面",
  "coach.notReady": "コーチの登録は招待制です。運営から招待コードを受け取った方は、下の欄に入力してください。",
  "coach.checkApplication": "登録状況・登録内容を確認する",
  "coach.preparing": "コーチ登録が完了しています。現在は受付開始に向けて準備中です。機能の公開後、この画面から依頼への返答やプランの管理ができます。",
  "coach.about": "コーチ機能について",
  "coach.viewApplication": "登録内容を確認する",
  "coach.withdraw": "コーチをやめる",
  "coach.withdrawNote": "アカウントは残り、一般の利用者として使い続けられます。",
  "coach.onDuty": "受付中",
  "coach.completedReviews": "今までの添削：{count}件",
  "coach.offDuty": "受付停止中",
  "coach.onDutyButNotAccepting": "受付はONですが、報酬の受け取り口座が未登録のため、申込みは受け付けていません。",
  "coach.status": "受付の状態",
  "coach.menu": "コーチのメニュー",
  "coach.tile.reviewing": "対応中",
  "coach.tile.payouts": "報酬・口座",
  "coach.tile.profile": "プロフィール",
  "coach.tile.push": "通知設定",
  "coach.tile.history": "履歴",
  "coach.tile.price": "価格",
  "coach.tile.identity": "身元情報",
  "coach.feedback": "感想",
  "coach.tile.count": "{label}（{count}件）",
  "coach.tile.unread": "{label}（未読{count}件）",
  "coach.tile.attention": "{label}（要確認）",
  "coach.unpaid": "未払い",
  "coach.nextPayout": "次回{month}月{day}日",
  "coach.loadError": "読み込みに失敗しました",
  "coach.saveError": "保存できませんでした",
  "coach.reviewingTitle": "対応中",

  "coach.offers.loadError": "依頼を読み込めませんでした",
  "coach.reviewing.empty": "添削中の依頼はありません",
  "coach.reviewing.writeFollowup": "補足を書く",
  "coach.reviewing.open": "依頼を開く",
  "coach.reviewing.due": "返却期限: {date}",
  "coach.reviewing.question": "相談内容: {text}",

  "coach.detail.notFound": "依頼が見つかりません",
  "coach.detail.loadError": "読み込みに失敗しました",
  "coach.detail.due": "返却期限: {date}",
  "coach.detail.responseTitle": "返答を書く",
  "coach.detail.contactNote": "URL・メールアドレス・電話番号・SNS の ID など、連絡先そのものは書けません。自分のレッスンや、公開しているホームページへの案内はできます。",
  "coach.medical.notice": "回答は競技技術の指導です。診断・治療の指示、練習再開や試合出場の可否判断は書けません。痛みや症状の訴えには、下の定型文で医療機関への受診を勧めてください。",
  "coach.medical.warning": "診断・治療の指示、練習再開や試合出場の可否判断と読める表現が含まれている可能性があります。競技技術の指導の範囲に直すか、受診勧奨の定型文に置き換えてください。内容を確認したうえで、もう一度送信するとそのまま送れます。",
  "coach.medical.insert": "この文を挿入",
  "coach.medical.overflow": "この欄の文字数上限を超えるため、定型文を挿入できません。",
  "coach.medical.careTitle": "通常の受診勧奨",
  "coach.medical.care": "痛みや症状については、動画だけでは原因や状態を判断できません。私は競技技術の指導を行う立場で、診断や治療、練習再開の可否判断はできません。痛みが続く場合や不安がある場合は、無理に練習を続けず、保護者や顧問の先生（成人の方はご自身の判断で）に相談のうえ、医療機関を受診してください。受診の結果、練習内容に制限がかかる場合は、その指示を優先してください。",
  "coach.medical.urgentTitle": "緊急度が高い場合",
  "coach.medical.urgent": "書かれている症状は、技術指導の範囲を超えています。練習を中止し、すぐに医療機関を受診してください。強い症状がある場合は119番（救急）への連絡も検討してください。未成年の方は、保護者や顧問の先生へもすぐに伝えてください。",
  "coach.medical.wellbeingTitle": "メンタルヘルス・体調全般",
  "coach.medical.wellbeing": "体調や気持ちの面でつらい状態が続いている場合は、競技指導の範囲では対応できません。保護者や顧問の先生、学校の相談窓口、医療機関など、身近な相談先へ早めに相談してください。無理に練習を続ける必要はありません。",
  "coach.medical.techniqueTitle": "技術指導へ戻す一文",
  "coach.medical.technique": "健康面の情報ありがとうございます。診断や治療に関する助言はできませんので、ここではフォームの技術的な点についてお答えします。",
  "coach.detail.good": "良い点",
  "coach.detail.drill": "おすすめのドリル",
  "coach.detail.demoVideo": "見本動画（任意、{seconds}秒まで）",
  "coach.detail.demoTooBig": "100MB以内の動画にしてください",
  "coach.detail.demoTooLong": "見本動画は{seconds}秒以内にしてください",
  "coach.detail.sendResponse": "返答を送る",
  "coach.detail.responseSent": "返答を送りました",
  "coach.detail.infoSent": "差し戻しました",
} as const;

export type I18nKey = keyof typeof ja;

// 英語辞書。#530 からはキーをすべて持つ（型で強制する）。
const en: Record<I18nKey, string> = {
  "nav.main": "Main",
  "nav.home": "Feed",
  "nav.competitions": "Meets",
  "nav.coach": "Coach",
  "nav.memo": "Notes",
  "nav.injury": "Injury",
  "nav.me": "My Page",

  "common.loading": "Loading...",
  "common.save": "Save",
  "common.sending": "Sending...",
  "common.back": "Back",
  "common.sendFailed": "Couldn't send. Please try again.",

  "register.title": "Create account",
  "register.residenceCountry": "Country of residence",
  "register.residenceState": "State or territory of residence",
  "register.selectResidence": "Select an option",
  "register.residenceJP": "Japan",
  "register.residenceUS": "United States",
  "register.residenceOther": "Other",
  "register.statesAndDC": "50 U.S. states and Washington, DC",
  "register.territories": "U.S. territories",
  "register.dateOfBirth": "Date of birth",
  "register.dateOfBirthHint": "We use this only to verify your age. We do not store your actual date of birth.",
  "register.verifyAge": "Verify age",
  "register.email": "Email",
  "register.password": "Password (8+ characters)",
  "register.submit": "Sign up",
  "register.google": "Continue with Google",
  "register.hasAccount": "If you have an account,",
  "register.login": "Log in",
  "register.language": "Language",
  "register.languageHint": "You can change it later in My Page settings.",
  "register.language.ja": "日本語",
  "register.language.en": "English",

  "login.title": "Log in",
  "login.email": "Email",
  "login.password": "Password",
  "login.submit": "Log in",
  "login.noAccount": "If you don't have an account,",
  "login.forgot": "Forgot password",
  "login.contact": "Contact us if you can't log in",

  "mypage.title": "My Page",
  "profile.settingsTitle": "Edit event",
  "profile.onboardingTitle": "Choose your event",
  "profile.onboardingHint": "This is needed to get started. You can change your event later.",
  "profile.birthYearTitle": "Enter your birth year",
  "profile.birthYearOnlyHint": "To keep using TrackTalk, please enter your birth year.",
  "profile.birthYear": "Birth year",
  "profile.birthYearPlaceholder": "Select a year",
  "profile.birthYearHint": "We use it to understand our users' age groups and to show notices for minors. You cannot change it after saving.",
  "profile.event": "Event",
  "profile.language": "Language",
  "profile.languageHint": "Switches immediately. Tap Save to keep it on your account.",
  "profile.saved": "Profile updated.",

  "notify.title": "Notifications",
  "notify.unread": "{count} unread notifications",
  "notify.markAll": "Mark all read",
  "notify.empty": "No notifications",
  "notify.loadError": "Couldn't load notifications",
  "notify.retry": "Reload",
  "notify.latestOnly": "Showing the latest {count} of {total}",
  "notify.readError": "Couldn't mark as read",
  "notify.linkGone": "This page is no longer available because the other person deleted their account.",
  "notify.read": "Read",
  "notify.unreadLabel": "Unread",

  "notify.recruitment_post": "New session",
  "notify.comment": "New comment",
  "notify.comment_reply": "Reply to your comment",
  "notify.post_like": "New like",
  "notify.practice_application": "New participation request",
  "notify.practice_accepted": "You've been approved to join",
  "notify.practice_rate": "Session ended. Please rate each other",
  "notify.injury_update": "Recovery update posted",
  "notify.review_offer": "New form-review request",
  "notify.review_offer_reminder": "Form-review response due soon",
  "notify.review_accepted": "Coach accepted the review request",
  "notify.review_nomination_ended": "Nominated review request closed",
  "notify.review_expired": "Form-review request expired",
  "notify.review_returned": "Form-review response arrived",
  "notify.review_clarify": "Asked for a review follow-up",
  "notify.review_clarified": "Review follow-up arrived",
  "notify.review_info_request": "Coach asked for request details",
  "notify.review_resubmitted": "Returned request resubmitted",
  "notify.review_resubmitted_after_accept": "Returned request resubmitted",
  "notify.review_withdrawn": "The coach returned the request",
  "notify.review_helpful_ask": "Was the advice helpful?",
  "notify.message": "Notice",

  "coach.title": "Coach",
  "coach.notReady": "Coach registration is by invitation only. If you received an invite code from the operator, enter it below.",
  "coach.checkApplication": "Check registration status",
  "coach.preparing": "Your coach registration is complete. We're preparing for launch. After release, you'll be able to reply to requests and manage plans here.",
  "coach.about": "About coaching",
  "coach.viewApplication": "View registration",
  "coach.withdraw": "Leave coaching",
  "coach.withdrawNote": "Your account stays and you can keep using the app as a regular user.",
  "coach.onDuty": "Accepting",
  "coach.completedReviews": "Reviews completed so far: {count}",
  "coach.offDuty": "Paused",
  "coach.onDutyButNotAccepting": "Availability is on, but requests are not being accepted until your payout account is registered.",
  "coach.status": "Availability",
  "coach.menu": "Coach menu",
  "coach.tile.reviewing": "Reviewing",
  "coach.tile.payouts": "Payouts",
  "coach.tile.profile": "Profile",
  "coach.tile.push": "Notification settings",
  "coach.tile.history": "History",
  "coach.tile.price": "Price",
  "coach.tile.identity": "Identity",
  "coach.feedback": "Feedback",
  "coach.tile.count": "{label} ({count})",
  "coach.tile.unread": "{label} ({count} unread)",
  "coach.tile.attention": "{label} (needs attention)",
  "coach.unpaid": "Unpaid",
  "coach.nextPayout": "Next {month}/{day}",
  "coach.loadError": "Couldn't load. Please try again.",
  "coach.saveError": "Couldn't save. Please try again.",
  "coach.reviewingTitle": "Requests to answer",

  "coach.offers.loadError": "Couldn't load requests",
  "coach.reviewing.empty": "No requests to answer",
  "coach.reviewing.writeFollowup": "Write a follow-up",
  "coach.reviewing.open": "Open request",
  "coach.reviewing.due": "Reply deadline: {date}",
  "coach.reviewing.question": "Question: {text}",

  "coach.detail.notFound": "Request not found",
  "coach.detail.loadError": "Couldn't load. Please try again.",
  "coach.detail.due": "Reply deadline: {date}",
  "coach.detail.responseTitle": "Write a response",
  "coach.detail.contactNote": "You can't write contact details themselves (URLs, email addresses, phone numbers, or social media IDs). You may mention your own lessons and your public website.",
  "coach.medical.notice": "Your review is technical coaching. Don't diagnose, prescribe treatment, or decide whether the athlete can return to training or competition. If they mention pain or symptoms, use a template below to recommend medical care.",
  "coach.medical.warning": "This may read as a diagnosis, treatment instruction, or a decision about returning to training or competition. Please rephrase it as technical coaching or use a medical-care template. If you've checked it, press send again to send as-is.",
  "coach.medical.insert": "Insert this text",
  "coach.medical.overflow": "This template would exceed the field’s character limit. Nothing was inserted.",
  "coach.medical.careTitle": "Recommend medical care",
  "coach.medical.care": "I can't determine the cause or severity of pain or symptoms from a video. As a coach, I provide technical guidance on form and training; I can't diagnose, treat, or decide whether you should return to training or competition. If pain continues or you're unsure, please don't push through it — consult a medical professional, and follow their guidance over anything in this review.",
  "coach.medical.urgentTitle": "Urgent symptoms",
  "coach.medical.urgent": "What you describe is beyond technical coaching. Please stop training and seek medical care right away. If symptoms are severe, contact your local emergency number. If you are a minor, tell a parent/guardian or your school coach immediately.",
  "coach.medical.wellbeingTitle": "Mental and physical well-being",
  "coach.medical.wellbeing": "If you're struggling physically or mentally, that's beyond what coaching feedback can address. Please reach out early to a trusted adult, a school counselor, or a medical professional. You don't need to keep training through it.",
  "coach.medical.techniqueTitle": "Return to technical coaching",
  "coach.medical.technique": "Thanks for sharing that context. I can't give medical advice, so I'll focus my feedback on the technical side of your form.",
  "coach.detail.good": "Strong point",
  "coach.detail.drill": "Recommended drill",
  "coach.detail.demoVideo": "Demo video (optional, up to {seconds}s)",
  "coach.detail.demoTooBig": "Please keep the video under 100MB",
  "coach.detail.demoTooLong": "Keep the demo video to {seconds} seconds or less",
  "coach.detail.sendResponse": "Send response",
  "coach.detail.responseSent": "Response sent",
  "coach.detail.infoSent": "Sent back for clarification",
};

// 英語の単複（英語化残件）。"{n} people" のように数値の直後に複数形が来る文は、
// 値が1のときだけ単数形にする（"1 people" を出さない）。辞書側は複数形で書く。
const singularOf: Record<string, string> = {
  people: "person",
  members: "member",
  participants: "participant",
  authors: "author",
  videos: "video",
  reviews: "review",
  groups: "group",
  sessions: "session",
  times: "time",
  days: "day",
  hours: "hour",
  minutes: "minute",
  seconds: "second",
  months: "month",
  weeks: "week",
  years: "year",
  points: "point",
  notifications: "notification",
  requests: "request",
  comments: "comment",
  posts: "post",
  athletes: "athlete",
  coaches: "coach",
  coupons: "coupon",
  items: "item",
  photos: "photo",
  replies: "reply",
  characters: "character",
  marbles: "marble",
  notes: "note",
  pts: "pt",
};

export function pluralizeEnglish(template: string, vars?: Record<string, string | number | null | undefined>): string {
  if (!vars) return template;
  return template.replace(
    /\{(\w+)\}(\s+(?:unread\s+)?)(people|members|participants|authors|videos|reviews|groups|sessions|times|days|hours|minutes|seconds|months|weeks|years|points|notifications|requests|comments|posts|athletes|coaches|coupons|items|photos|replies|characters|marbles|notes|pts)\b/g,
    (match, name: string, space: string, noun: string) => (Number(vars[name]) === 1 ? `{${name}}${space}${singularOf[noun]}` : match),
  );
}

// 文言を取る。英語にないキーは日本語を返す。{name} は vars で置き換える。
export function t(locale: Locale, key: I18nKey, vars?: Record<string, string | number>): string {
  const template = locale === "en" ? pluralizeEnglish(en[key], vars) : ja[key];
  if (!vars) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) => {
    const value = vars[name];
    return value === undefined ? match : String(value);
  });
}

// 下メニュー・ヘッダーのタブ表示名。
export type MainTabId = "home" | "competitions" | "coaching" | "memo" | "injury" | "me";

const tabKeys: Record<MainTabId, I18nKey> = {
  home: "nav.home",
  competitions: "nav.competitions",
  coaching: "nav.coach",
  memo: "nav.memo",
  injury: "nav.injury",
  me: "nav.me",
};

export function mainTabLabel(id: MainTabId, locale: Locale): string {
  return t(locale, tabKeys[id]);
}

// ---- #530：日本語の文言を鍵にした辞書引き ----

let activeLocale: Locale = "ja";
let english: Readonly<Record<string, string>> | null = null;

// いまの表示言語。LocaleProvider が描画のたびに決める（サーバー描画では常に ja）。
export function currentLocale(): Locale {
  return activeLocale;
}

export function setActiveLocale(locale: Locale): void {
  activeLocale = locale;
}

export function englishLoaded(): boolean {
  return english !== null;
}

export function installEnglish(dictionary: Readonly<Record<string, string>>): void {
  english = dictionary;
}

// 英語辞書は英語を選んだ人だけが読み込む（日本語の人の初回読み込みを重くしない）。
let loading: Promise<void> | null = null;
export function loadEnglish(): Promise<void> {
  if (english) return Promise.resolve();
  loading ??= import("./i18n-en").then((mod) => {
    english = mod.en;
  }).catch((error) => {
    loading = null;
    throw error;
  });
  return loading;
}

function fill(template: string, vars?: Record<string, string | number | null | undefined>): string {
  if (!vars) return template;
  return pluralizeEnglish(template, vars).replace(/\{(\w+)\}/g, (match, name: string) => {
    const value = vars[name];
    return value === undefined || value === null ? match : String(value);
  });
}

// 画面の文言。ja はそのまま、en は英語辞書から引く。{name} は vars で置き換える。
// 英語辞書に無いと日本語が出てしまうので、辞書の網羅は i18n-coverage.test.ts で必ず検査する。
export function L(ja: string, vars?: Record<string, string | number | null | undefined>): string {
  if (activeLocale === "en" && english) {
    const found = english[ja];
    if (found !== undefined) return fill(found, vars);
    // 動的な文言（API のエラー文など）で辞書に無いものは、日本語のまま出さずに分かる形にする。
    if (process.env.NODE_ENV !== "production") console.warn("[i18n] missing English:", ja);
  }
  return fill(ja, vars);
}

// 日本語の文言が英語辞書にあるか（動的な文言の出し分けに使う）。
export function hasEnglish(ja: string): boolean {
  return !!english && english[ja] !== undefined;
}

// 保存済みの定型文（プレミアムのグループ名「後半」等、チップで入る「私だけが映っています」等）を
// 英語表示で出すときの辞書引き（本体 #2096）。機械翻訳が無い・対象外でも、辞書にある定型文は
// 日本語のまま残さない。グループ名の重複回避で付く番号（「後半2」）は基の名前を引いて番号を保つ。
// 辞書に無い自由文・日本語表示は原文のまま。L と違い、辞書に無くても警告を出さない。
export function translateStoredText(text: string, locale: Locale = activeLocale): string {
  if (locale !== "en" || !english) return text;
  const found = english[text];
  if (found !== undefined) return found;
  const numbered = /^(.+?)(\d+)$/.exec(text);
  if (numbered) {
    const base = english[numbered[1]];
    if (base !== undefined) return `${base}${numbered[2]}`;
  }
  return text;
}

// 英語の人は、辞書を当てるまで画面を隠す（日本語が一瞬見えるのを防ぐ）。3秒で必ず見せる。
// 判定はブラウザ言語だけを見る（運営者決定 2026-11-13）。描画前の同期実行でチラつきを避ける。
export const localePendingClass = "locale-pending";
export const localeStartupScript = `try{var a=/^\\/admin(?:\\/|$)/i.test(location.pathname);var ls=a?[]:[navigator.language].concat(navigator.languages||[]);var e=!a&&/^\\/en(?:\\/|$)/.test(location.pathname);for(var i=0;i<ls.length;i++){var l=(ls[i]||"").toLowerCase();if(l.indexOf("en")===0){e=true;break}if(l.indexOf("ja")===0){break}}var d=document.documentElement;d.lang=e?"en":"ja";if(e){d.classList.add(${JSON.stringify(localePendingClass)});setTimeout(function(){d.classList.remove(${JSON.stringify(localePendingClass)})},3000)}}catch(e){}`;

// 動画の本数の表記（本体 #1293）。英語は1本のとき単数形にする。日本語は「{n}本」のまま。
export function videoCountLabel(n: number): string {
  if (activeLocale === "en" && english) return n === 1 ? "1 video" : `${n} videos`;
  return `${n}本`;
}

// 曜日の短い表記（0 が日曜）。英語は1文字だと火・木などが区別できないので3文字にする。
const weekdaysEn = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] as const;
export function weekdayLabel(index: number): string {
  return activeLocale === "en" && english ? weekdaysEn[index] : "日月火水木金土"[index];
}

// タブのタイトルの英語化（本体 #530）。タイトルは「ページ名｜TrackTalk」の形で、部分ごとに L で引く。
// 都道府県名などを埋め込んだタイトルは辞書に無いので、画面側が「日本語の部分 → 英語」を登録する（useTitleTranslation）。
const titleParts = new Map<string, string>();
export const titleChangedEvent = "tracktalk:title-parts";

export function registerTitlePart(ja: string, translated: string) {
  if (!ja || titleParts.get(ja) === translated) return;
  titleParts.set(ja, translated);
  if (typeof window !== "undefined") window.dispatchEvent(new Event(titleChangedEvent));
}

export function translateTitle(title: string): string {
  return title
    .split(/｜| \| /)
    .map((part) => titleParts.get(part) ?? L(part.trim()))
    .join(" | ");
}

// API が日本語で作った日付や範囲（「2026年11月10日」「9月11日〜19日」「25.0〜25.5cm」など）を、英語表示のときは数字の形にする。
export function localizeJaDate(text: string): string {
  if (activeLocale !== "en" || !english) return text;
  return text
    .replace(/(\d{4})年(\d{1,2})月(\d{1,2})日/g, "$2/$3/$1")
    .replace(/(\d{4})年(\d{1,2})月/g, "$2/$1")
    .replace(/(\d{1,2})月(\d{1,2})日/g, "$1/$2")
    .replace(/(\d{1,2})日/g, "$1")
    .replace(/(\d{4})年/g, "$1")
    .replace(/〜/g, "–");
}
