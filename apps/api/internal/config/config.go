package config

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// 無料枠との比較（2026-10-27: Flash-Lite は500回/日・15回/分）に余裕を残す。
const (
	DefaultSenseSummaryDailyLimit  = 400
	DefaultSenseSummaryMinuteLimit = 10
)

type Config struct {
	Addr                   string
	DatabaseURL            string
	SupabaseURL            string
	SupabaseServiceRoleKey string
	JWTSecret              string
	JWTAUD                 string
	CORSOrigins            []string
	LogLevel               string
	ShutdownTimeout        time.Duration
	CloudName              string
	CloudAPIKey            string
	CloudAPISecret         string
	CloudAPIBase           string
	CloudAuthTokenKey      string // Cloudinary のトークン認証の鍵。あれば非公開の動画の URL に期限を付ける。
	VAPIDPublicKey         string
	VAPIDPrivateKey        string
	VAPIDSubject           string

	SupabaseAnonKey             string
	SignupProofSecret           string
	BeforeUserCreatedHookSecret string

	// CoachingEnabled が false の間は、オンラインコーチングの API（年齢・保護者の同意・
	// プッシュ通知・添削動画・パーソナル指導・コーチの報酬）を 404 にする。
	// 提供を始めるまで本番では立てない。
	CoachingEnabled bool
	// InjuryEnabled が false の間は、ケガタブ・グループ・集計・履歴・経過報告の API を 404 にする。
	// 既存データと管理用の非表示・通報・退会はこのフラグの対象外。既定は停止。
	InjuryEnabled bool
	// CommunityEnabled が false の間は、無料コミュニティ（投稿・コメント・募集・練習参加・
	// 商品レビュー）の作成系 API を 404 にする（本体 #1962）。募集投稿による全員への
	// ベル・プッシュ通知もこの閉鎖で止まる。既存投稿の閲覧、自分の投稿・コメント・
	// レビューの削除、通報、管理用の非表示は対象外。大会実況（kind=meet）への
	// コメントと、ケガ有効時のケガ投稿へのコメント・いいね・保存も対象外。
	// 提供を始めるまで本番では立てない。再開は Web の NEXT_PUBLIC_COMMUNITY_ENABLED と
	// 両方を立ててデプロイする。既定は停止。
	CommunityEnabled bool
	// CoachingNewAcceptance が false の間は、新しい申し込み・購入だけを止める。
	// 既存の契約・会話・決済の処理は CoachingEnabled の側で続ける。
	CoachingNewAcceptance bool
	// CoachingMessaging が false の間は、有料の1対1のやりとり（契約のやりとり欄・追加相談・
	// 添削の「わからなかった」と補足回答）の送信を止める。読む・通報・返金は止めない。
	// 有料の1対1メッセージは電気通信事業の届出の対象なので、届出が受理されるまで本番では立てない。
	CoachingMessaging bool
	// CoachingConsultation が false の間は、動画添削のあとの追加質問（1つの添削につき質問1回・回答1回の
	// 一方通行の相談、1回500円の都度払いのみ）の送信系（質問の送信・支払い・コーチの回答）を止める。下書き・閲覧・通報・返金・取消しは止めない。
	// 契約の追加相談・やりとり欄・添削の確認質問は CoachingMessaging の側に残す。
	// 開くのは運営者の指示があってから。閉じている間の購入済みの相談の返金・閲覧は止めない。
	CoachingConsultation bool
	// ReviewConsultationSales が false の間は、1回プランの追加質問の新規作成（下書き保存・送信・支払い画面）を受け付けない。
	// 追加質問は運営者決定（2026-11-23、本体 #984）で販売を終了したので、本番では環境変数から読まず、つねに false。
	// 購入済みの分の閲覧・受諾・回答・返金には影響しない。
	// テストだけが、購入済みの追加質問の流れを確かめるために true にする。
	ReviewConsultationSales bool
	// ContractConsultationSales は過去購入の状態を作るテスト専用。本番設定からは有効にしない。
	ContractConsultationSales bool
	// CoachingCoachList が false の間は、コーチ一覧 API（GET /v1/coaches）をフラグ OFF のときと同じ 404 にし、
	// コーチの公開プロフィールを一覧から取れないようにする。CoachingEnabled が false なら値によらず閉じる。
	// 動画添削の指名候補（GET /v1/coaching/nominees）と申込みは止めない。既定は停止。
	CoachingCoachList bool
	// ReviewRandomAssign が false の間は、動画添削の「おまかせ」(運営が受付中のコーチへ順番に割り当てる)を止め、
	// 選手が選んだコーチにだけ依頼を届ける。既定は停止。割り当てのコードと過去の打診・割り当ての記録は残す。
	ReviewRandomAssign bool
	// 特集モード（本体 #985）の指定は DB（coach_profiles の is_featured／featured_order）が正本（本体 #1193）。
	// 環境変数 COACHING_FEATURED_COACH_ID は読まない（残っていても無害）。
	// IdentityReaderURL and IdentityReaderToken authorize only publication reads.
	IdentityReaderURL   string
	IdentityReaderToken string
	// IdentityEndToken authorizes only end-of-coaching recording on the
	// dedicated identity service. It never grants identity reads or publication writes.
	IdentityEndToken           string
	DatabaseMigrationsExternal bool
	// CoachingTickSecret は Cloud Scheduler が添削の tick を呼ぶときのヘッダーの値。空なら tick は使えない。
	CoachingTickSecret string
	// StorageCleanupSecret は日次の保存期限処理に使う。空なら呼び出せない。
	StorageCleanupSecret string
	// ReminderSecret は Cloud Scheduler が月1回の記録のお知らせを呼ぶときのヘッダーの値。空なら使えない。
	ReminderSecret string
	// SecurityCheckSecret は Cloud Scheduler が見慣れない DB 接続の見回りを呼ぶときのヘッダーの値。空なら使えない。
	SecurityCheckSecret string
	// DailyUsageSecret は日次報告が内部集計を呼ぶときのヘッダーの値。空なら使えない。
	DailyUsageSecret string
	// OpsAlertEmail は、見覚えのないお金の動きや DB 接続などを運営へ知らせる宛先。秘密情報ではない。空ならメールは送らない。
	OpsAlertEmail string
	// OperatorNoticeEmail は、コーチ応募・問い合わせ・申し込み・通報・異議・身元情報の閲覧などの運営者通知の宛先（本体 #2180）。
	// 秘密情報ではないが、コードに固定しない。空なら運営者通知は送らず、送信失敗と同じ扱い（ERROR ログ・再送対象）にする。
	OperatorNoticeEmail string
	// AdminLoginNoticeOff が true なら、管理者のログイン通知（本体 #2183）を送らない。テスト用で、環境変数からは読まない
	// （本番は常に送る）。管理者の操作のたびに運営者通知の数を確かめる既存のテストへ影響させないため。
	AdminLoginNoticeOff bool
	// OpsPayoutExpectedLast4 は、Stripe から運営の銀行へ入金されるときの宛先口座の末尾4桁（数字4桁だけ）。
	// 秘密情報ではない。空なら入金の宛先チェックはしない。実際の値はコードや設定例に書かない。
	OpsPayoutExpectedLast4 string
	// Stripe の鍵。秘密鍵が空なら、パーソナル指導は支払いなしのデモ版として動く。
	StripeSecretKey     string
	StripeWebhookSecret string
	// Connect（コーチのアカウント）の知らせを受ける Webhook の署名の鍵。Stripe は送り先ごとに鍵を分けるので、別に作ったときだけ入れる。
	StripeConnectWebhookSecret string
	// StripeAPIBase はテストで Stripe の代わりのサーバーに向けるためのもの。
	StripeAPIBase string
	// StripeAPIVersion を入れると、Stripe の API のバージョンを固定する(空ならアカウントの既定)。
	StripeAPIVersion string
	// WebBaseURL は、支払い画面から戻ってくる Web の URL。空なら CORS_ORIGINS の最初のもの。
	WebBaseURL string
	// Resend の API キーと送り主。保護者の同意のリンクを保護者のメールあてに送る。空なら送れない（リンクも出せない）。
	ResendAPIKey string
	MailFrom     string
	// SMTP で送るときの設定(Gmail なら smtp.gmail.com / 465 / アプリパスワード)。SMTPHost が入っていれば Resend より優先する。
	SMTPHost     string
	SMTPPort     string
	SMTPUser     string
	SMTPPassword string
	// MailAPIBase はテストで Resend の代わりのサーバーに向けるためのもの。
	MailAPIBase string
	// MailDevLog が true なら、メールを送らずに本文を API のログに出す。手元で試すためのもので、本番では立てない。
	MailDevLog bool
	// CoachProfileTranslationEnabled が false の間は、コーチプロフィールの英語訳を作らない（本体 #824）。
	CoachProfileTranslationEnabled bool
	PostTranslationEnabled         bool
	// CoachingTranslationEnabled が false の間は、海外コーチとのやり取り（添削・追加質問・やりとり欄）の訳を作らない（本体 #916）。
	CoachingTranslationEnabled bool
	// SenseSummaryEnabled が false の間は、感覚メモの1週間のまとめ（AI）の API を 404 にする。
	// 感覚メモを Claude(Anthropic)に送るので、プライバシーポリシーに委託先を書くまで本番では立てない。
	SenseSummaryEnabled bool
	// StaffMFARequired が true なら、管理者の API は二段階認証(aal2)を済ませたログインでしか使えない。
	// 認証アプリ(TOTP)を必須にするのは管理者だけ。管理者が二段階認証を設定し終えるまで、本番では立てない。
	// コーチの必須の確認は、下の CoachEmail2FARequired(メールの確認コード)で行う。
	StaffMFARequired bool
	// CoachEmail2FARequired が true なら、承認済みのコーチ(管理者を除く)は、ログインのたびに登録メールへ送る
	// 確認コードを入れるまで、ログインが要る API を使えない（本体 #1505、2026-12-10 運営者決定）。
	// 本番でのメール送信の疎通を確かめてから立てる。問題があれば外せば従来の動きに戻る。
	CoachEmail2FARequired bool
	// USPurchaseEnabled が false の間は、米国申告者の新規購入を受け付けない
	// （US-01 #1695）。既定は停止。進行中注文の履行・返金は止めない。
	// 開くのは米国開放判定（US-11）の後、運営者の指示があってから。
	USPurchaseEnabled bool
	// Anthropic の API キー。感覚メモのまとめに使う。空ならまとめは作れない。翻訳には使わない（翻訳は OpenAIAPIKey）。
	AnthropicAPIKey string
	// OpenAIAPIKey は OpenAI の API キー。翻訳（海外コーチとのやり取り・コーチプロフィール）に使う（2026-12-23 運営者決定）。
	// 空なら翻訳は作らない（フラグが開いていても生成も表示もしない＝従来の Anthropic キーが無いときと同じ）。
	OpenAIAPIKey string
	// TranslationModel は翻訳に使う OpenAI のモデル。空なら openai.DefaultModel（gpt-6.1-terra）。
	// 感覚メモのまとめのモデル（SenseSummaryModel）とは別に持つ。一方を変えても他方に波及しない。
	TranslationModel string
	// SenseSummaryModel は、感覚メモのまとめに使う Claude のモデル。空なら claude.DefaultModel(Haiku)。
	SenseSummaryModel string
	// SenseSummaryDailyLimit は、全員で直近24時間に試行できる要約の数。未設定は400、明示的な0は上限なし。
	// 有料の API なので、使われすぎて料金が膨らまないための上限。
	// 成否を問わず呼び出し直前にDBで予約する。日付のリセット時刻の違いや同時リクエストでも超えない。
	SenseSummaryDailyLimit int
	// SenseSummaryMinuteLimit は、全員で直近1分に試行できる数。未設定は10、明示的な0は上限なし。
	SenseSummaryMinuteLimit int
	// LocalMediaBaseURL はローカルプレビューの動画配信先。本番では設定しない。
	LocalMediaBaseURL string
	// AnthropicEndpoint はテストで Claude の代わりのサーバーに向けるためのもの。
	AnthropicEndpoint string
	// OpenAIEndpoint はテストで OpenAI の代わりのサーバーに向けるためのもの。空なら本物の API。
	OpenAIEndpoint string
	// PushHTTP はテストで Web Push の送信先を差し替えるためのもの。nil なら既定のクライアント。
	PushHTTP *http.Client
	// Clock はテストで現在時刻を差し替えるためのもの。nil なら time.Now。
	Clock func() time.Time
}

func Load() (Config, error) {
	_ = godotenv.Load()
	_ = godotenv.Load("../../.env")

	cfg := Config{
		Addr:                           env("API_ADDR", ":8080"),
		DatabaseURL:                    os.Getenv("DATABASE_URL"),
		SupabaseURL:                    os.Getenv("SUPABASE_URL"),
		SupabaseServiceRoleKey:         os.Getenv("SUPABASE_SERVICE_ROLE_KEY"),
		SupabaseAnonKey:                strings.TrimSpace(os.Getenv("SUPABASE_ANON_KEY")),
		SignupProofSecret:              strings.TrimSpace(os.Getenv("SIGNUP_PROOF_SECRET")),
		BeforeUserCreatedHookSecret:    strings.TrimSpace(os.Getenv("BEFORE_USER_CREATED_HOOK_SECRET")),
		JWTSecret:                      os.Getenv("SUPABASE_JWT_SECRET"),
		JWTAUD:                         env("SUPABASE_JWT_AUD", "authenticated"),
		LogLevel:                       env("LOG_LEVEL", "info"),
		ShutdownTimeout:                10 * time.Second,
		CloudName:                      os.Getenv("CLOUDINARY_CLOUD_NAME"),
		CloudAPIKey:                    os.Getenv("CLOUDINARY_API_KEY"),
		CloudAPISecret:                 os.Getenv("CLOUDINARY_API_SECRET"),
		CloudAPIBase:                   os.Getenv("CLOUDINARY_API_BASE"),
		CloudAuthTokenKey:              os.Getenv("CLOUDINARY_AUTH_TOKEN_KEY"),
		VAPIDPublicKey:                 os.Getenv("VAPID_PUBLIC_KEY"),
		VAPIDPrivateKey:                os.Getenv("VAPID_PRIVATE_KEY"),
		VAPIDSubject:                   os.Getenv("VAPID_SUBJECT"),
		CoachingEnabled:                enabled(os.Getenv("COACHING_ENABLED")),
		InjuryEnabled:                  enabled(os.Getenv("INJURY_ENABLED")),
		CommunityEnabled:               enabled(os.Getenv("COMMUNITY_ENABLED")),
		CoachingNewAcceptance:          enabled(os.Getenv("COACHING_NEW_ACCEPTANCE_ENABLED")),
		CoachingMessaging:              enabled(os.Getenv("COACHING_MESSAGING_ENABLED")),
		CoachingConsultation:           enabled(os.Getenv("COACHING_CONSULTATION_ENABLED")),
		CoachingCoachList:              enabled(os.Getenv("COACHING_COACH_LIST_ENABLED")),
		ReviewRandomAssign:             enabled(os.Getenv("REVIEW_RANDOM_ASSIGN_ENABLED")),
		IdentityReaderURL:              os.Getenv("IDENTITY_READER_URL"),
		IdentityReaderToken:            os.Getenv("IDENTITY_PUBLIC_READER_TOKEN"),
		IdentityEndToken:               os.Getenv("IDENTITY_END_TOKEN"),
		DatabaseMigrationsExternal:     enabled(os.Getenv("DATABASE_MIGRATIONS_EXTERNAL")),
		CoachingTickSecret:             os.Getenv("COACHING_TICK_SECRET"),
		StorageCleanupSecret:           os.Getenv("STORAGE_CLEANUP_SECRET"),
		ReminderSecret:                 os.Getenv("REMINDER_SECRET"),
		SecurityCheckSecret:            os.Getenv("SECURITY_CHECK_SECRET"),
		DailyUsageSecret:               os.Getenv("DAILY_USAGE_SECRET"),
		OpsAlertEmail:                  strings.TrimSpace(os.Getenv("OPS_ALERT_EMAIL")),
		OperatorNoticeEmail:            strings.TrimSpace(os.Getenv("OPERATOR_NOTICE_EMAIL")),
		OpsPayoutExpectedLast4:         strings.TrimSpace(os.Getenv("OPS_PAYOUT_EXPECTED_LAST4")),
		StripeSecretKey:                os.Getenv("STRIPE_SECRET_KEY"),
		StripeWebhookSecret:            os.Getenv("STRIPE_WEBHOOK_SECRET"),
		StripeConnectWebhookSecret:     os.Getenv("STRIPE_CONNECT_WEBHOOK_SECRET"),
		StripeAPIBase:                  os.Getenv("STRIPE_API_BASE"),
		StripeAPIVersion:               os.Getenv("STRIPE_API_VERSION"),
		WebBaseURL:                     strings.TrimRight(os.Getenv("WEB_BASE_URL"), "/"),
		ResendAPIKey:                   os.Getenv("RESEND_API_KEY"),
		MailFrom:                       os.Getenv("MAIL_FROM"),
		MailAPIBase:                    os.Getenv("MAIL_API_BASE"),
		SMTPHost:                       os.Getenv("SMTP_HOST"),
		SMTPPort:                       os.Getenv("SMTP_PORT"),
		SMTPUser:                       os.Getenv("SMTP_USER"),
		SMTPPassword:                   os.Getenv("SMTP_PASSWORD"),
		MailDevLog:                     enabled(os.Getenv("MAIL_DEV_LOG")),
		CoachProfileTranslationEnabled: enabled(os.Getenv("COACH_PROFILE_TRANSLATION_ENABLED")),
		PostTranslationEnabled:         enabled(os.Getenv("POST_TRANSLATION_ENABLED")),
		CoachingTranslationEnabled:     enabled(os.Getenv("COACHING_TRANSLATION_ENABLED")),
		SenseSummaryEnabled:            enabled(os.Getenv("SENSE_SUMMARY_ENABLED")),
		StaffMFARequired:               enabled(os.Getenv("STAFF_MFA_REQUIRED")),
		CoachEmail2FARequired:          enabled(os.Getenv("COACH_EMAIL_2FA_REQUIRED")),
		USPurchaseEnabled:              enabled(os.Getenv("US_PURCHASE_ENABLED")),
		LocalMediaBaseURL:              strings.TrimRight(os.Getenv("LOCAL_MEDIA_BASE_URL"), "/"),
		AnthropicAPIKey:                os.Getenv("ANTHROPIC_API_KEY"),
		AnthropicEndpoint:              os.Getenv("ANTHROPIC_ENDPOINT"),
		OpenAIAPIKey:                   strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		OpenAIEndpoint:                 os.Getenv("OPENAI_ENDPOINT"),
		TranslationModel:               strings.TrimSpace(os.Getenv("TRANSLATION_MODEL")),
		SenseSummaryModel:              strings.TrimSpace(os.Getenv("SENSE_SUMMARY_MODEL")),
		SenseSummaryDailyLimit:         DefaultSenseSummaryDailyLimit,
		SenseSummaryMinuteLimit:        DefaultSenseSummaryMinuteLimit,
	}
	for name, target := range map[string]*int{
		"SENSE_SUMMARY_DAILY_LIMIT":  &cfg.SenseSummaryDailyLimit,
		"SENSE_SUMMARY_MINUTE_LIMIT": &cfg.SenseSummaryMinuteLimit,
	} {
		if raw := strings.TrimSpace(os.Getenv(name)); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				return Config{}, fmt.Errorf("%s は0以上の整数にしてください: %q", name, raw)
			}
			*target = n
		}
	}
	if cfg.IdentityReaderURL != "" {
		if _, legacy := os.LookupEnv("COACH_IDENTITY_KEY"); legacy {
			return Config{}, fmt.Errorf("remove the legacy identity key from the API environment")
		}
		u, err := url.Parse(cfg.IdentityReaderURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" ||
			len(cfg.IdentityReaderToken) < 32 || len(cfg.IdentityEndToken) < 32 || !cfg.DatabaseMigrationsExternal {
			return Config{}, fmt.Errorf("identity reader requires an HTTPS origin, read token, end token and separately managed migrations")
		}
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if cfg.JWTSecret == "" && cfg.SupabaseURL == "" {
		return Config{}, fmt.Errorf("SUPABASE_JWT_SECRET or SUPABASE_URL is required")
	}
	origins, err := parseCORSOrigins(env("CORS_ORIGINS", "http://localhost:3000"))
	if err != nil {
		return Config{}, err
	}
	cfg.CORSOrigins = origins
	if cfg.WebBaseURL == "" && len(cfg.CORSOrigins) > 0 {
		cfg.WebBaseURL = strings.TrimRight(cfg.CORSOrigins[0], "/")
	}
	if err := cfg.ValidateStripe(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// StripeMode は、秘密鍵の種類。鍵が無ければ空(支払いなしのデモ版)、テスト用の鍵なら "test"、本番の鍵なら "live"。
func (c Config) StripeMode() string {
	switch {
	case c.StripeSecretKey == "":
		return ""
	case strings.Contains(c.StripeSecretKey, "_live_"):
		return "live"
	}
	return "test"
}

// SecurityWarnings は、本番（Stripe の本番鍵がある構成）で欠けていると防御が静かに外れる設定を、起動時の警告にする
// （穴調査 2-8・8-9・6-10、本体 #2060）。値は出さず、どの設定かだけを返す。本番以外では何も返さない。
func (c Config) SecurityWarnings() []string {
	if c.StripeMode() != "live" {
		return nil
	}
	var out []string
	if !c.StaffMFARequired {
		out = append(out, "STAFF_MFA_REQUIRED is not enabled: admin APIs do not require aal2")
	}
	if !c.CoachEmail2FARequired {
		out = append(out, "COACH_EMAIL_2FA_REQUIRED is not enabled: coaches can sign in without the email code")
	}
	if c.MailDevLog {
		out = append(out, "MAIL_DEV_LOG is enabled: mail bodies are logged instead of being sent")
	}
	return out
}

// parseCORSOrigins は CORS_ORIGINS（カンマ区切り）を検証して origin の列にする（防御監査 INF-FULL-29）。
// `*` や http(s) でない値を起動時に止める。`*` を通すと、資格情報つきの跨ぎ通信を
// 全サイトに開く設定ミスに気づけなくなるため。値そのものの解釈（末尾スラッシュ等）は変えない。
func parseCORSOrigins(raw string) ([]string, error) {
	var out []string
	for _, o := range strings.Split(raw, ",") {
		v := strings.TrimSpace(o)
		if v == "" {
			continue
		}
		if strings.Contains(v, "*") {
			return nil, fmt.Errorf("CORS_ORIGINS must not contain '*': %q", v)
		}
		u, err := url.Parse(v)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("CORS_ORIGINS entries must be http(s) origins: %q", v)
		}
		out = append(out, v)
	}
	return out, nil
}

// ValidateStripe は、Stripe の設定の取り違えを起動のときに止める。鍵だけ入れて Webhook の鍵を入れ忘れると、
// お金は動くのに期間が始まらない状態になるため。秘密鍵が空なら何も確かめない。
func (c Config) ValidateStripe() error {
	if c.StripeSecretKey == "" {
		return nil
	}
	if !strings.HasPrefix(c.StripeSecretKey, "sk_") && !strings.HasPrefix(c.StripeSecretKey, "rk_") {
		return fmt.Errorf("STRIPE_SECRET_KEY must be a secret key (sk_...) or restricted key (rk_...), not a publishable key")
	}
	if c.StripeWebhookSecret == "" {
		return fmt.Errorf("STRIPE_WEBHOOK_SECRET is required when STRIPE_SECRET_KEY is set (payments would never complete)")
	}
	for name, v := range map[string]string{
		"STRIPE_WEBHOOK_SECRET":         c.StripeWebhookSecret,
		"STRIPE_CONNECT_WEBHOOK_SECRET": c.StripeConnectWebhookSecret,
	} {
		if v != "" && !strings.HasPrefix(v, "whsec_") {
			return fmt.Errorf("%s must be a signing secret (whsec_...)", name)
		}
	}
	if c.StripeMode() == "live" {
		if !strings.HasPrefix(c.WebBaseURL, "https://") {
			return fmt.Errorf("WEB_BASE_URL (or the first CORS_ORIGINS) must be https:// when using a live Stripe key")
		}
		if c.CoachingTickSecret == "" {
			return fmt.Errorf("COACHING_TICK_SECRET is required when using a live Stripe key (expiry and refunds run in the tick)")
		}
	}
	return nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func enabled(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
