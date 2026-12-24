package httpx

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/claude"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/privacyops"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/pwned"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	importWarnings importWarnings
	schema         schemaCache
	cfg            config.Config
	pool           *pgxpool.Pool
	q              *db.Queries
	auth           *auth.Verifier
	authAdmin      auth.Admin
	identity       identityReader
	limit          *RateLimiter
	cloud          cloudinary.Client
	push           push.Sender
	stripe         stripe.Client
	mail           mail.Client
	ai             claude.Client
	// 翻訳専用の設定。モデルは要約用と同じで、effort は一段上げて Medium（本体 #1567。翻訳版数は上げない）。
	coachingTranslationModel  string
	coachingTranslationEffort claude.Effort
	// translationWG は非同期翻訳の完了待ち（テストと終了時の後始末用）。
	translationWG sync.WaitGroup
	mfa           *MFAEnrollment
	// coachEmail は、コーチのログインのメール確認コード（本体 #1505）。
	coachEmail *CoachEmailGate

	passwordAPI        auth.PasswordAPI
	pwnedPasswords     pwned.Checker
	consumeSignupProof func(context.Context, [32]byte, time.Time) (bool, error)

	// securitySeen は、見慣れない DB 接続を同じ接続で繰り返し知らせないための記録。
	securityMu   sync.Mutex
	securitySeen map[string]bool
	// stripeReconciledDay は、Stripe の日次照合を最後に走らせた日（1日1回にするため）。
	stripeReconciledDay string
	// inviteFails は、招待コード入力の連続失敗の記録（本体 #1465）。ゼロ値のまま使える。
	inviteFails coachInviteFailureLimiter
	// noticeAgg は問い合わせ・通報の運営者通知の集約状態（本体 #1963）。ゼロ値のまま使える。
	noticeAgg operatorNoticeAggregator
	// opsAlertTest は警告メールの試験送信のクールダウン（本体 #2177、プロセス内メモリ）。ゼロ値のまま使える。
	opsAlertTest opsAlertTestGate
	// adminLogins は管理者ログイン通知（本体 #2183）を確かめ済みのセッション（プロセス内メモリ）。ゼロ値のまま使える。
	adminLogins adminLoginSeen
	// usExposureAgg は米国露出カウンタの集計障害の通知状態（プロセス内メモリ）。ゼロ値のまま使える。
	usExposureAgg usExposureAggregationMonitor
	// salesTaxRateProvider は買主課税州（SD・KY）の税率取得口（US配線 A07）。
	// 分類判定は salestax の判定表が正本で、ここは税率だけを差し替える。
	// 未設定（nil）の間、買主課税州の見積りは税額0で通さず明示エラーにする。
	// Stripe Tax アダプタの接続は A08 の範囲。
	salesTaxRateProvider salestax.RateProvider
	// scanner は動画ウイルス検査アダプタ（A22）。nil の間は未設定
	// スタブを使い、未検査（pending）動画も JP 同水準で配信する
	// （R1）。アダプタ接続で pending の隔離が有効化される。
	// 実スキャナは B9（接続前に開示更新と同意取得が必要）。
	scanner privacyops.VideoScanner
	// rewardRemitter は合意通貨報酬の送金アダプタ境界 (US配線 A13)。
	// nil の間は送金を拒否し、実送金は起きない。実アダプタの接続は
	// 本人確認・税務身分・源泉体制の確定 (B4/B5) 後。
	rewardRemitter rewardRemitter
	// ttmRateProvider は取引記録（A10）の円換算に使う認識日 TTM の供給口。
	// 既定は手動取込済み TTM の DB 供給（Issue #1754）。適用できる値が
	// 無い間、円換算を要する台帳イベントは記録せず照合で検出する。
	ttmRateProvider TTMRateProvider
}

func New(cfg config.Config, pool *pgxpool.Pool, v *auth.Verifier) http.Handler {
	return NewWithSalesTaxRateProvider(cfg, pool, v, nil)
}

// NewWithSalesTaxRateProvider connects the existing checkout rate boundary.
// The default remains fail-closed until the approved Stripe Tax rules are available.
func NewWithSalesTaxRateProvider(cfg config.Config, pool *pgxpool.Pool, v *auth.Verifier, provider salestax.RateProvider) http.Handler {
	return NewWithProviders(cfg, pool, v, provider, nil)
}

// NewWithProviders connects the sales-tax rate boundary and the TTM rate
// boundary for order records (A10). Either may be nil (fail-closed /
// events deferred to reconciliation detection).
func NewWithProviders(cfg config.Config, pool *pgxpool.Pool, v *auth.Verifier, provider salestax.RateProvider, ttm TTMRateProvider) http.Handler {
	s := &Server{
		salesTaxRateProvider: provider,
		ttmRateProvider:      ttm,
		cfg:                  cfg,
		pool:                 pool,
		q:                    db.New(pool),
		auth:                 v,
		identity:             newIdentityReader(cfg.IdentityReaderURL, cfg.IdentityReaderToken, cfg.IdentityEndToken),
		authAdmin: auth.Admin{
			BaseURL: cfg.SupabaseURL,
			APIKey:  cfg.SupabaseServiceRoleKey,
		},
		passwordAPI: auth.PasswordAPI{BaseURL: cfg.SupabaseURL, AnonKey: cfg.SupabaseAnonKey},
		limit:       NewRateLimiter(v),
		mfa:         NewMFAEnrollment(pool),
		coachEmail:  NewCoachEmailGate(cfg.CoachEmail2FARequired, db.New(pool)),
		cloud: cloudinary.Client{
			Cloud:        cfg.CloudName,
			Key:          cfg.CloudAPIKey,
			Secret:       cfg.CloudAPISecret,
			APIBase:      cfg.CloudAPIBase,
			AuthTokenKey: cfg.CloudAuthTokenKey,
		},
		push: push.Sender{
			PublicKey:  cfg.VAPIDPublicKey,
			PrivateKey: cfg.VAPIDPrivateKey,
			Subject:    cfg.VAPIDSubject,
		},
		stripe: stripe.Client{
			Secret:     cfg.StripeSecretKey,
			APIBase:    cfg.StripeAPIBase,
			APIVersion: cfg.StripeAPIVersion,
		},
		mail: mail.Client{
			APIKey:   cfg.ResendAPIKey,
			From:     cfg.MailFrom,
			APIBase:  cfg.MailAPIBase,
			SMTPHost: cfg.SMTPHost, SMTPPort: cfg.SMTPPort, SMTPUser: cfg.SMTPUser, SMTPPassword: cfg.SMTPPassword,
			DevLog: cfg.MailDevLog,
		},
		ai: claude.Client{
			MaxTokens: senseSummaryMaxTokens,
			Key:       cfg.AnthropicAPIKey,
			Model:     cfg.SenseSummaryModel,
			Endpoint:  cfg.AnthropicEndpoint,
		},
		coachingTranslationModel:  cfg.SenseSummaryModel,
		coachingTranslationEffort: claude.EffortMedium,
	}
	s.ai.OnUsage = s.recordClaudeUsage
	if s.ttmRateProvider == nil && pool != nil {
		s.ttmRateProvider = dbTTMProvider{s: s}
	}
	s.consumeSignupProof = s.storeSignupProofConsumption
	s.warnOpsAlertSetup()
	if cfg.PushHTTP != nil {
		s.push.HTTP = cfg.PushHTTP
	}
	r := chi.NewRouter()
	r.Use(SecurityHeaders)
	r.Use(Recover)
	r.Use(RequestLog)
	// 運営の書き込みを、誰が・何に行ったか履歴に残す（本体 #1379）。requireAdmin が通った書き込みだけが対象。
	r.Use(s.adminAudit)
	// JSON を gzip で縮めて、Cloud Run から外への通信量を減らす。トークンはヘッダーで送り Cookie を使わないので、
	// 圧縮の長さから中身を当てる攻撃（BREACH）の前提は成り立たない。
	r.Use(middleware.Compress(5, "application/json"))
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PATCH", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "Range", "X-TrackTalk-Source"},
		ExposedHeaders:   []string{"Content-Disposition", "Content-Range", "Accept-Ranges"},
		AllowCredentials: false,
		MaxAge:           300,
	}))
	r.Use(s.limit.Middleware)
	if s.pool != nil {
		s.logSchema()
	}
	r.Get("/version", s.version)
	r.Get("/health", s.health)
	r.Post(signupHookPath, s.beforeUserCreated)
	// Cloud Scheduler から1分ごとに呼ばれる。秘密のヘッダーで確かめる。
	// コーチングを提供していない間は、tick も無いものとして扱う。
	r.With(s.requireCoaching).Post("/internal/coaching/tick", s.coachingTick)
	// 受付を閉じても、作成済みの決済画面への遅延通知は受け付ける。購入APIは閉じたまま。
	r.Post("/webhooks/stripe", s.stripeWebhook)
	// 口座の状態同期だけは、コーチングの公開前から受け付ける。決済イベントは扱わない。
	r.Post("/webhooks/stripe/connect", s.stripeConnectWebhook)
	// Cloud Scheduler から毎月1日に呼ばれる。秘密のヘッダーで確かめる。
	r.Post("/internal/monthly-reminder", s.monthlyReminder)
	r.Post("/internal/storage/cleanup", s.storageCleanup)
	r.Post("/internal/storage/retention-notices", s.retentionNoticeJob)
	// Cloud Scheduler から定期的に呼ばれる、見慣れない DB 接続の見回り。秘密のヘッダーで確かめる。
	r.Post("/internal/security/check", s.securityCheck)
	// 日次報告用の集計だけを返す。秘密のヘッダーで確かめる。コーチングの公開状態には寄せない。
	r.Post("/internal/daily-usage-summary", s.dailyUsageSummary)

	r.Route("/v1", func(r chi.Router) {
		r.Use(optionalAuth(v, s.mfa, s.coachEmail))
		r.Post(signupRoute, s.signup)
		r.Post("/age-assessments", s.ageAssessment)
		// 投稿の一覧は無料コミュニティの一部。閉鎖中はログインの有無にかかわらず無いものとして扱う（本体 #2207）。
		r.With(s.requireCommunity).Get("/posts", s.listPosts)
		r.Get("/posts/{id}", s.getPost)
		r.Get("/posts/{id}/comments", s.listComments)
		r.With(s.requireInjury).Get("/injury/stats", s.injuryStats)
		r.With(s.requireInjury).Get("/injury/data", s.injuryData)
		r.With(s.requireCommunity).Get("/practice", s.listUpcomingPractice)
		r.With(s.requireInjury).Get("/injury/groups", s.listInjuryGroups)
		r.With(s.requireInjury).Get("/injury/groups/{part}/public", s.getPublicInjuryGroup)
		r.Get("/products", s.listProducts)
		// 商品レビューの本文と、レビューから作るランキングは無料コミュニティの一部（本体 #2207）。
		// 商品そのもの（運営が登録する一覧・詳細）は管理画面でも読むので閉じない。
		r.With(s.requireCommunity).Get("/products/ranking", s.productRanking)
		r.Get("/products/{id}", s.getProduct)
		r.With(s.requireCommunity).Get("/products/{id}/reviews", s.listProductReviews)
		r.Get("/meet-threads/today", s.todayMeetThreads)
		r.Get("/meet-resources", s.listMeetResources)
		r.Get("/posts/{id}/meet-resources", s.getPostMeetResources)
		// プッシュ通知はコーチングの知らせと月1回の記録のお知らせに使う。コーチングの提供前でも登録できる。
		r.Get("/push/public-key", s.pushPublicKey)
		// 大会の日程と県ページは、検索から来た人がログインなしで読めるようにする。
		r.Get("/competitions", s.listCompetitions)
		r.Get("/major-hosts", s.listMajorHosts)
		r.Get("/domestic-majors", s.listDomesticMajors)
		r.Get("/prefectures/{code}", s.getPrefecturePage)
		// 米国の受付開始前の告知（本体 #1991）。登録画面はログイン前なので認証なしで読む。
		r.Get("/public/us-status", s.publicUSStatus)

		r.Group(func(r chi.Router) {
			r.Use(requireAuth(v, s.mfa, s.coachEmail, s.authAdmin))
			r.Use(s.requireRetentionDecision)
			r.Get("/me", s.me)
			// コーチのログインの確認コード（本体 #1505）。確認の前でも呼べる（requireAuth の coachEmailGateExempt）。
			r.Post("/me/coach-email-code", s.issueCoachEmailCode)
			r.Post("/me/coach-email-code/verify", s.verifyCoachEmailCode)
			r.Patch("/me", s.updateProfile)
			r.Post("/me/password", s.updatePassword)
			r.Patch("/me/locale", s.updateLocale)
			r.Delete("/me", s.deleteAccount)
			r.Get("/me/health-consent", s.getMyHealthConsent)
			r.Post("/me/health-consent", s.myHealthConsent)
			r.Post("/me/consents/overseas", s.consentOverseas)
			r.Post("/me/consents/documents", s.consentDocuments)
			r.Get("/me/consents/text-retention", s.getTextRetentionConsentDeadline)
			r.Post("/me/consents/documents/refuse", s.refuseRetentionDocuments)
			r.Post("/me/consents/residence", s.residenceConsent)
			r.Post("/me/consents/residence/start", s.residenceChangeStart)
			r.Get("/me/residence", s.myResidence)
			r.Post("/me/privacy-requests", s.createPrivacyRequest)
			r.Get("/me/privacy-requests", s.listMyPrivacyRequests)
			r.Post("/me/privacy-requests/{id}/appeal", s.appealPrivacyRequest)
			r.Get("/me/promotional-email", s.promotionalEmailStatus)
			r.Post("/me/promotional-email/opt-out", s.optOutPromotionalEmail)
			r.Post("/me/residence/google-registration", s.googleJapanRegistration)
			r.Get("/me/practice-reputation", s.practiceReputation)
			r.Get("/me/posts", s.listMyPosts)
			r.With(s.requireInjury).Get("/me/injury-history", s.myInjuryHistory)
			r.With(s.requireInjury).Get("/injury/me/progress", s.myInjuryProgress)
			r.Get("/me/sense-notes", s.listSenseNotes)
			// 感覚メモの1週間のまとめ（AI）。提供を始めるまで 404。
			r.With(s.requireSenseSummary).Get("/me/sense-notes/summary", s.getSenseSummary)
			r.With(s.requireSenseSummary).Get("/me/sense-notes/summaries", s.listSenseSummaries)
			r.With(s.requireSenseSummary).Post("/me/sense-notes/summary", s.createSenseSummary)
			r.With(s.requireSenseSummary).Post("/me/sense-notes/summaries/{id}/regenerate", s.regenerateSenseSummary)
			r.Post("/me/sense-notes", s.createSenseNote)
			r.Delete("/me/sense-notes/{id}", s.deleteSenseNote)
			r.Get("/me/race-records", s.listRaceRecords)
			r.Get("/race-records/pb-stats", s.pbStats)
			r.Post("/me/push-subscriptions", s.savePushSubscription)
			r.Delete("/me/push-subscriptions", s.deletePushSubscription)
			r.Get("/me/push-subscriptions/status", s.pushSubscriptionStatus)
			r.Post("/me/push-subscriptions/test", s.testPush)
			r.Post("/me/race-records", s.createRaceRecord)
			r.Patch("/me/race-records/{id}", s.updateRaceRecord)
			r.Delete("/me/race-records/{id}", s.deleteRaceRecord)
			// 保存した投稿の一覧は他人の投稿を含むので、閉鎖中は閉じる（本体 #2207）。
			r.With(s.requireCommunity).Get("/me/saves", s.listSaves)
			r.Get("/me/inquiries", s.listMyInquiries)
			r.Post("/me/inquiries", s.createInquiry)
			r.Get("/me/notifications", s.listNotifications)
			r.Get("/me/notification-settings", s.listNotificationSettings)
			r.Put("/me/notification-settings/{category}", s.updateNotificationSetting)
			r.Post("/me/notifications/read", s.markAllNotificationsRead)
			r.Post("/me/notifications/{id}/read", s.markNotificationRead)
			// コーチの応募は提供前の準備にも使うので閉じない。応募の状態は /coach/me で読み、
			// 顔写真は審査に必要なので応募の一部分として開けておく。
			// 自力応募（POST /coach/applications）は本体 #1202 で 409 を返すようにした。登録は招待コード（/coach/invite）だけ。
			r.Get("/coach/me", s.coachMe)
			r.Post("/coach/applications", s.submitCoachApplication)
			r.Post("/coach/invite", s.useCoachInvite)
			r.Put("/coach/me/photo", s.setCoachPhoto)
			// コーチが選ぶ写真（最大4枚、本体 #1413）。顔写真と同じく応募中から設定できるので、閉じない方に置く。
			r.Put("/coach/me/photos", s.setCoachProfilePhotos)
			// コーチをやめるのは、提供を閉じているあいだもできるようにする。
			r.Post("/coach/me/withdraw", s.withdrawCoach)
			r.With(s.requireCommunity).Post("/posts", s.createPost)
			r.With(s.requireCommunity).Post("/posts/youtube", s.citeYouTube)
			r.With(s.requireCommunity).Post("/posts/instagram", s.citeInstagram)
			r.With(s.requireCommunity).Post("/posts/x", s.citeXPost)
			r.With(s.requireCommunity).Post("/uploads/video", s.signVideoUpload)
			// 投稿と添削で共用するため、提供フラグはハンドラで動画の種別ごとに確認する。
			r.Post("/uploads/video/status", s.videoUploadStatus)
			r.Post("/uploads/image", s.signImageUpload)
			r.With(s.requireCommunity).Patch("/posts/{id}", s.updatePost)
			r.Delete("/posts/{id}", s.deletePost)
			r.Post("/posts/{id}/likes", s.likePost)
			r.Delete("/posts/{id}/likes", s.unlikePost)
			r.Post("/posts/{id}/saves", s.savePost)
			r.Delete("/posts/{id}/saves", s.unsavePost)
			r.Post("/posts/{id}/comments", s.createComment)
			r.With(s.requireInjury).Get("/injury/groups/{part}", s.getInjuryGroup)
			r.With(s.requireInjury).Post("/injury/groups/{part}/join", s.joinInjuryGroup)
			r.With(s.requireInjury).Patch("/injury/groups/{part}/me", s.updateInjuryGroupStage)
			r.With(s.requireInjury).Delete("/injury/groups/{part}/me", s.leaveInjuryGroup)
			r.With(s.requireInjury).Get("/injury/groups/{part}/posts", s.listInjuryGroupPosts)
			r.With(s.requireInjury).Post("/injury/groups/{part}/posts", s.createInjuryGroupPost)
			r.With(s.requireInjury).Post("/posts/{id}/injury/updates", s.createInjuryUpdate)
			r.With(s.requireInjury).Patch("/posts/{id}/injury/updates/{updateID}", s.updateInjuryUpdate)
			r.With(s.requireInjury).Delete("/posts/{id}/injury/updates/{updateID}", s.deleteInjuryUpdate)
			r.With(s.requireCommunity).Post("/posts/{id}/practice/applications", s.applyPractice)
			r.With(s.requireCommunity).Post("/posts/{id}/practice/applications/{applicationID}/accept", s.acceptPractice)
			r.With(s.requireCommunity).Post("/posts/{id}/practice/applications/{applicationID}/decline", s.declinePractice)
			r.With(s.requireCommunity).Post("/posts/{id}/practice/applications/{applicationID}/rating", s.ratePractice)
			r.With(s.requireCommunity).Post("/posts/{id}/practice/dissolve", s.dissolvePractice)
			r.Patch("/comments/{id}", s.updateComment)
			r.Delete("/comments/{id}", s.deleteComment)
			r.With(s.requireCommunity).Post("/products/{id}/reviews", s.createProductReview)
			r.With(s.requireCommunity).Post("/product-requests", s.createProductRequest)
			r.Delete("/product-reviews/{id}", s.deleteProductReview)
			r.Post("/reports", s.createReport)
			r.Get("/posts/{id}/my-reports", s.myReports)
			r.Get("/admin/ops/monitoring", s.adminOpsMonitoring)
			r.Get("/admin/ops/orders", s.adminOpsSearchOrders)
			r.Get("/admin/ops/orders/export", s.adminOpsExportOrders)
			r.Get("/admin/ops/orders/{id}", s.adminOpsOrderDetail)
			r.Post("/admin/ops/sales-stop", s.adminOpsStopSales)
			r.Post("/admin/ops/sales-resume", s.adminOpsResumeSales)
			r.Post("/admin/ops/alert-test", s.adminOpsAlertTest)
			r.Get("/admin/ttm-rates", s.adminListTTMRates)
			r.Post("/admin/ttm-rates/import", s.adminImportTTMRates)
			r.Get("/admin/ttm-rates/export", s.adminExportTTMRates)
			r.Post("/admin/ttm-rates/backfill", s.adminBackfillTTMEvents)
			r.Get("/admin/accounting/summary", s.adminAccountingSummary)
			r.Get("/admin/accounting/summary/export", s.adminAccountingSummaryCSV)
			r.Get("/admin/accounting/evidence-missing", s.adminAccountingEvidenceMissing)
			r.Post("/admin/accounting/reconcile", s.adminAccountingReconcile)
			r.Get("/admin/accounting/reconciliations", s.adminAccountingReconciliations)
			r.Get("/admin/counts", s.adminCounts)
			r.Get("/admin/reports", s.listReports)
			r.Post("/admin/reports/{id}/close", s.closeReport)
			r.Get("/admin/inquiries", s.listInquiries)
			r.Post("/admin/inquiries/{id}/response", s.respondInquiry)
			r.Post("/admin/posts/{id}/hide", s.hidePost)
			r.Post("/admin/comments/{id}/hide", s.hideComment)
			r.Post("/admin/injury-notes/{id}/hide", s.hideInjuryNote)
			r.Post("/admin/practice-ratings/{id}/hide", s.hidePracticeRating)
			r.Get("/admin/meet-sessions", s.adminListMeetSessions)
			r.Put("/admin/meet-sessions", s.adminPutMeetSessions)
			r.Put("/admin/meet-resources", s.adminPutMeetResources)
			r.Post("/admin/products", s.createProduct)
			r.Patch("/admin/products/{id}", s.updateProduct)
			r.Post("/admin/products/{id}/hide", s.hideProduct)
			r.Post("/admin/product-reviews/{id}/hide", s.hideProductReview)
			r.Post("/admin/coach-profile-translations/backfill", s.backfillCoachProfileTranslations)
			r.Post("/admin/post-translations/backfill", s.backfillPostTranslations)
			r.Post("/admin/coaching-translations/backfill", s.backfillCoachingTranslations)
			r.Get("/admin/coach-applications", s.listCoachApplications)
			r.Post("/admin/coach-applications/{id}/approve", s.approveCoachApplication)
			r.Post("/admin/coach-applications/{id}/reject", s.rejectCoachApplication)
			// コーチの価格申請（本体 #1052）。応募フォームの希望価格もここで承認するので、閉じない方に置く。
			r.Get("/admin/coaching/coach-prices", s.adminCoachPrices)
			r.Post("/admin/coaching/coach-prices/{id}/approve", s.adminApproveCoachPrice)
			r.Post("/admin/coaching/coach-prices/{id}/reject", s.adminRejectCoachPrice)
			r.Get("/admin/coaching/coach-offers", s.adminCoachOffers)
			r.Post("/admin/coaching/coach-offers/{id}/approve", s.adminApproveCoachOffer)
			r.Get("/admin/coaching/invite-codes", s.listCoachInvites)
			r.Post("/admin/coaching/invite-codes", s.createCoachInvite)
			r.Delete("/admin/coaching/invite-codes/{code}", s.deleteCoachInvite)
			r.Get("/admin/coaching/probation", s.listCoachProbation)
			r.Post("/admin/coaching/responses/{id}/hide", s.hideReviewResponse)
			r.Get("/admin/coaching/health-hold/{id}", s.adminGetHealthHold)
			r.Post("/admin/coaching/health-hold", s.adminChangeHealthHold)
			r.Get("/admin/coaching/health-review", s.adminHealthReviewQueue)
			r.Post("/admin/coaching/health-review/{id}/decide", s.adminDecideHealthReview)
			r.Delete("/admin/coaching/health-review/{id}", s.adminPurgeHealthReview)
			r.Get("/admin/coaching/health-detections", s.adminListHealthDetections)
			r.Get("/admin/coaching/health-detections/{id}", s.adminGetHealthDetection)
			r.Post("/admin/coaching/health-detections/{id}/check", s.adminCheckHealthDetection)
			r.Post("/admin/coaching/coaches/{id}/reset-rating", s.resetCoachRating)
			r.Delete("/admin/coaching/coaches/{id}/photo", s.removeCoachPhoto)
			r.Post("/admin/coaching/coaches/{id}/suspend", s.suspendCoach)
			r.Post("/admin/coaching/coaches/{id}/resume", s.resumeCoach)
			r.Post("/admin/coaching/coaches/{id}/end", s.endCoachRegistration)
			r.Post("/admin/coaching/coaches/{id}/country", s.setCoachCountry)
			r.Post("/admin/coaching/coaches/{id}/name-kana", s.setCoachNameKana)
			r.Post("/admin/coaching/coaches/{id}/best-record-display", s.setCoachBestRecordDisplay)
			r.Post("/admin/coaching/coaches/{id}/featured", s.setCoachFeatured)
			r.Post("/admin/coaching/coaches/{id}/test-flag", s.setCoachTestFlag)
			r.Post("/admin/coaching/coaches/{id}/capacity", s.setCoachCapacityLimit)
			r.Post("/admin/coaching/coaches/{id}/proof", s.setCoachProof)
			r.Post("/admin/coaching/coaches/{id}/photos", s.setCoachProfilePhotosAdmin)
			r.Post("/admin/coaching/coaches/{id}/wise-identity", s.setCoachWiseIdentity)
			r.Post("/admin/coaching/coaches/{id}/identity-view-notice", s.notifyIdentityView)
			r.Get("/admin/tax-calendar", s.adminTaxCalendarOverview)
			r.Post("/admin/tax-calendar/obligations", s.adminCreateTaxObligation)
			r.Put("/admin/tax-calendar/obligations/{id}/status", s.adminUpdateTaxObligationStatus)
			r.Post("/admin/tax-calendar/basis-records", s.adminCreateTaxBasisRecord)
			r.Post("/admin/tax-calendar/payment-assessment", s.adminAssessTaxPayment)
			r.Post("/admin/tax-calendar/deposits", s.adminRecordTaxDeposit)
			r.Post("/admin/tax-calendar/deadline-check", s.adminTaxCalendarDeadlineCheck)
			r.Get("/admin/sales-tax", s.adminSalesTaxOverview)
			r.Put("/admin/sales-tax/registrations/{state}", s.adminPutSalesTaxRegistration)
			r.Put("/admin/sales-tax/holds/{state}", s.adminPutSalesTaxHold)
			r.Put("/admin/sales-tax/thresholds/{state}", s.adminPutSalesTaxThreshold)
			r.Post("/admin/sales-tax/nexus-check", s.adminSalesTaxNexusCheck)
			r.Post("/admin/sales-tax/liability", s.adminSalesTaxLiability)
			r.Get("/admin/coaching/coach-matrix", s.adminListCoachMatrix)
			r.Put("/admin/coaching/coaches/{id}/matrix", s.adminPutCoachMatrix)
			// 同じコーチの過去の回答とよく似た回答の記録（#2185、判定は運営者）。
			r.Get("/admin/coaching/answer-similarities", s.adminListAnswerSimilarities)
			r.Get("/admin/coaching/fraud/disputes", s.adminListFraudDisputes)
			r.Post("/admin/coaching/fraud/evidence", s.adminRecordFraudEvidence)
			r.Post("/admin/coaching/fraud/disputes/{id}/evidence", s.adminSubmitFraudEvidence)
			// 異議対応で使う記録（返却・閲覧・支払い）の取り出し（#2186）。外部へは送らない。
			r.Get("/admin/coaching/fraud/disputes/{id}/evidence-pack", s.adminChargebackEvidencePack)
			// チャージバック確定時のコーチ起因判定・異議への回答・取消（本体 #1982）。
			r.Post("/admin/coaching/fraud/disputes/{id}/determination", s.adminDetermineChargeback)
			r.Post("/admin/coaching/fraud/disputes/{id}/determination/resolve-objection", s.adminResolveChargebackObjection)
			r.Post("/admin/coaching/fraud/disputes/{id}/determination/reverse", s.adminReverseChargebackDetermination)
			r.Post("/admin/coaching/fraud/refund-guard", s.adminFraudRefundGuard)
			r.Get("/admin/coaching/contracts", s.adminListCoachingContracts)
			r.Get("/admin/coaching/contracts/{id}", s.adminOpenCoachingContract)
			r.Post("/admin/coaching/contracts/{id}/suspend", s.adminSuspendCoachingContract)
			r.Post("/admin/coaching/contracts/{id}/resume", s.adminResumeCoachingContract)
			r.Post("/admin/coaching/retention-hold", s.adminSetRetentionHold)
			r.Get("/admin/foreign-provision-records", s.listForeignProvisionRecords)
			r.Get("/admin/launch-gates", s.adminLaunchGates)
			r.Post("/admin/launch-gates/tier1", s.adminLaunchGateTier1)
			r.Post("/admin/launch-gates/{gate}", s.adminRecordLaunchGate)
			r.Get("/admin/us-exposure", s.adminUSExposure)
			r.Post("/admin/us-exposure/start", s.adminStartUSExposure)
			r.Post("/admin/us-exposure/cutoff", s.adminActivateUSCutoff)
			r.Post("/admin/us-exposure/cutoff/release", s.adminReleaseUSCutoff)
			r.Post("/admin/us-exposure/cost-events", s.adminRecordCostEvent)
			r.Post("/admin/video-scans/result", s.adminRecordVideoScanResult)
			r.Post("/admin/video-scans/run", s.adminRunVideoScan)
			r.Get("/admin/privacy-requests", s.adminListPrivacyRequests)
			r.Post("/admin/privacy-requests/{id}/propagation", s.adminRecordPropagation)
			r.Post("/admin/privacy-requests/{id}/complete", s.adminCompletePrivacyRequest)
			r.Post("/admin/privacy-requests/{id}/deny", s.adminDenyPrivacyRequest)
			r.Get("/admin/stats", s.adminStats)
			r.Get("/admin/stats/coaching", s.adminCoachingStats)
			r.Get("/admin/announcements", s.adminListAnnouncements)
			r.Get("/admin/announcements/recipients", s.adminAnnouncementRecipients)
			r.Post("/admin/announcements/test", s.adminTestAnnouncement)
			r.Post("/admin/announcements", s.adminSendAnnouncement)
			r.Post("/admin/announcements/{id}/cancel", s.adminCancelAnnouncement)
		})

		// オンラインコーチング（年齢・保護者の同意・プッシュ通知・添削動画・パーソナル指導・
		// フォーム添削・コーチの報酬と送金）は提供前なので、COACHING_ENABLED が立っていないと
		// 404 を返す。プライバシーポリシーもその前提で書いている。
		// 閉じないもの: コーチの応募（POST /coach/applications、GET /coach/me、審査に必要な顔写真）と、
		// 運営の審査・準備に使う /admin/coach-applications、/admin/coaching の閲覧系。
		// 購入・手動の送金・返金APIは閉じる。既存決済へのWebhookはこのグループの外で受け付ける。
		r.Group(func(r chi.Router) {
			r.Use(s.requireCoaching)
			// コーチ一覧は COACHING_COACH_LIST_ENABLED でも別に閉じる（閉じている間は 404）。
			r.With(s.requireCoachList).Get("/coaches", s.listCoaches)
			r.With(s.requireCoachList).Get("/coaches/support-plan", s.listSupportPlanCoaches)
			r.With(s.requireCoachListOrFeatured).Get("/coaches/{id}", s.getPublicCoach)
			r.Get("/coaches/{id}/availability", s.getPublicCoachAvailability)
			r.Get("/coaches/{id}/support-consult", s.getPublicCoachConsult)
			r.Get("/coaching/plans/{id}", s.getPublicCoachingPlan)
			// 特集コーチの並び（本体 #1193）。Web が実行時に特集ページか一覧かを決めるために使う。認証は不要。
			r.Get("/coaching/featured-coaches", s.listFeaturedCoaches)
			// 保護者の同意のページ。ログインはいらず、リンクのトークンで本人を確かめる。
			r.Get("/guardian/{token}", s.getGuardian)
			r.With(s.requireGuardianConsentOpen).Post("/guardian/{token}/consent", s.consentGuardian)
			r.Patch("/guardian/{token}", s.updateGuardian)
			r.Post("/guardian/{token}/decline", s.declineGuardian)
			r.Post("/guardian/{token}/revoke", s.revokeGuardian)
			r.Get("/guardian/{token}/contracts", s.listGuardianContracts)
			r.Get("/guardian/{token}/contracts/{id}", s.getGuardianContract)
			r.With(s.requireGuardianConsentOpen).Post("/guardian/{token}/contracts/{id}/consent", s.consentGuardianContract)
			r.Post("/guardian/{token}/contracts/{id}/decline", s.declineGuardianContract)
			r.With(s.requireGuardianConsentOpen).Post("/guardian/{token}/contracts/{id}/checkout", s.checkoutGuardianContract)
			r.Get("/guardian/{token}/support-consults", s.listGuardianSupportConsults)
			r.Get("/guardian/{token}/support-consults/{id}", s.getGuardianSupportConsult)
			r.With(s.requireGuardianConsentOpen).Post("/guardian/{token}/support-consults/{id}/consent", s.consentGuardianSupportConsult)
			r.Post("/guardian/{token}/support-consults/{id}/decline", s.declineGuardianSupportConsult)
			r.Get("/guardian/{token}/contracts/{id}/support", s.getCoachingSupport)
			r.Get("/guardian/{token}/contracts/{id}/in-person", s.getInPerson)
			r.Post("/guardian/{token}/contracts/{id}/in-person/{cid}/{action}", s.actInPersonSession)
			r.Post("/guardian/{token}/contracts/{id}/calls/{cid}/{action}", s.actSupportCall)
			r.Get("/guardian/{token}/contracts/{id}/messages", s.listGuardianMessages)
			r.With(s.requireMessaging).Post("/guardian/{token}/contracts/{id}/messages", s.createGuardianMessage)
			r.Get("/guardian/{token}/contracts/{id}/absences", s.listGuardianAbsences)
			r.With(s.requireMessaging).Post("/guardian/{token}/contracts/{id}/absences/{aid}/consent", s.consentGuardianAbsence)
			r.Post("/guardian/{token}/messages/{mid}/report", s.reportGuardianMessage)
			r.Get("/guardian/{token}/consultation-reviews", s.listGuardianConsultationReviews)
			r.Get("/guardian/{token}/contracts/{id}/consultations", s.listConsultationRoom)
			r.Get("/guardian/{token}/reviews/{id}/consultations", s.listConsultationRoom)
			r.With(s.requireGuardianConsentOpen, s.requireNewAcceptance).Post("/guardian/{token}/consultations/{id}/checkout", s.checkoutConsultation)
			r.Post("/guardian/{token}/consultations/{id}/report", s.reportGuardianConsultation)

			r.Group(func(r chi.Router) {
				r.Use(requireAuth(v, s.mfa, s.coachEmail, s.authAdmin))
				r.Use(s.requireRetentionDecision)
				// 利用者の準備（年齢・保護者リンク・プッシュ通知・添削用の動画）
				r.Get("/me/coaching", s.coachingMe)
				r.Get("/me/coaching/action-counts", s.coachingActionCounts)
				r.Put("/me/birth-month", s.setBirthMonth)
				r.With(s.requireGuardianConsentOpen).Post("/me/guardian-link", s.issueGuardianLink)
				r.Post("/uploads/coaching-video", s.signCoachingVideoUpload)
				// パーソナル指導（利用者側）
				r.With(s.requireNewAcceptance).Post("/coaching/contracts", s.createCoachingContract)
				r.Get("/coaching/contracts/{id}", s.getCoachingContract)
				// 1ヶ月プランの無料相談
				r.Post("/support-consults", s.createSupportConsult)
				r.Get("/me/support-consults", s.listMySupportConsults)
				r.Get("/support-consults/{id}", s.getSupportConsult)
				r.Post("/support-consults/{id}/answer", s.answerSupportConsult)
				r.Post("/support-consults/{id}/withdraw", s.withdrawSupportConsult)
				r.With(s.requireNewAcceptance).Post("/support-consults/{id}/accept", s.acceptSupportConsult)
				r.With(s.requireGuardianConsentOpen).Post("/support-consults/{id}/send-to-guardian", s.sendSupportConsultToGuardian)
				r.Get("/coach/me/support-consult", s.getMyConsultSettings)
				r.Put("/coach/me/support-consult", s.saveMyConsultSettings)
				r.Get("/coach/me/support-consults", s.listCoachSupportConsults)
				r.Get("/coach/support-contracts/{id}", s.getCoachSupportTerms)
				r.Post("/coach/support-contracts/{id}/objection", s.objectSupportFault)
				r.Post("/support-consults/{id}/decline", s.declineSupportConsult)
				r.Post("/support-consults/{id}/ask", s.askSupportConsult)
				r.Post("/support-consults/{id}/propose", s.proposeSupportConsult)
				r.Post("/coaching/contracts/{id}/cancel", s.cancelCoachingContract)
				r.Post("/coaching/contracts/{id}/checkout", s.checkoutCoachingContract)
				r.Get("/coaching/contracts/{id}/support", s.getCoachingSupport)
				r.Get("/coaching/contracts/{id}/in-person", s.getInPerson)
				r.With(s.requireMessaging).Post("/coaching/contracts/{id}/in-person", s.createInPersonSession)
				r.Post("/coaching/contracts/{id}/in-person/{cid}/{action}", s.actInPersonSession)
				r.With(s.requireMessaging).Post("/coaching/contracts/{id}/calls", s.createSupportCall)
				r.Post("/coaching/contracts/{id}/calls/{cid}/{action}", s.actSupportCall)
				r.Get("/coaching/contracts/{id}/messages", s.listCoachingMessages)
				r.With(s.requireMessaging).Post("/coaching/contracts/{id}/messages", s.createCoachingMessage)
				r.Get("/coaching/contracts/{id}/messages/export", s.exportCoachingMessages)
				r.Get("/coaching/contracts/{id}/absences", s.listContractAbsences)
				r.With(s.requireMessaging).Post("/coaching/contracts/{id}/absences", s.declareCoachAbsence)
				r.With(s.requireMessaging).Post("/coaching/contracts/{id}/absences/{aid}/consent", s.consentAbsence)
				r.With(s.requireMessaging).Post("/coaching/contracts/{id}/absences/{aid}/coach-consent", s.coachConsentAbsence)
				r.Get("/coaching/contracts/{id}/sense-notes", s.listContractSenseNotes)
				r.Post("/coaching/contracts/{id}/sense-notes/{note_id}/share", s.shareContractSenseNote)
				r.Post("/coaching/contracts/{id}/rating", s.rateCoachingContract)
				r.Get("/me/coaching/contracts", s.listMyCoachingContracts)
				r.Get("/me/coaching/contract-text-history", s.listArchivedContractTextHistory)
				r.Get("/me/coaching/contract-text-history/{id}", s.getArchivedContractTextHistory)
				// フォーム添削（利用者側）
				r.Get("/coaching/estimate", s.reviewEstimate)
				r.Post("/coaching/us-tax-quote", s.usTaxQuote)
				r.Get("/coaching/us-checkouts/{id}", s.myUSDCheckout)
				r.With(s.requireCoachList).Get("/coaching/nominees", s.listReviewNominees)
				r.Post("/coaching/health-check", s.healthCheck)
				// 進行中の申込み1件への翻訳同意（本体 #2023。設定画面の同意・撤回は撤去）。
				r.Post("/coaching/translation-consent", s.postApplicationTranslationConsent)
				r.With(s.requireNewAcceptance).Post("/coaching/requests", s.createReviewRequest)
				r.Get("/coaching/requests/{id}/consultations", s.listConsultationRoom)
				r.Post("/coaching/requests/{id}/consultations", s.saveConsultationDraft)
				r.Get("/coaching/contracts/{id}/consultations", s.listConsultationRoom)
				r.Post("/coaching/contracts/{id}/consultations", s.saveConsultationDraft)
				r.With(s.requireNewAcceptance).Post("/coaching/consultations/{id}/submit", s.submitConsultation)
				r.With(s.requireNewAcceptance).Post("/coaching/consultations/{id}/checkout", s.checkoutConsultation)
				r.Post("/coaching/consultations/{id}/{action}", s.actConsultation)
				r.Get("/coach/consultations", s.coachConsultations)
				r.Get("/admin/coaching/consultations", s.adminConsultations)
				r.Get("/admin/coaching/consultations/{id}", s.adminOpenConsultation)
				r.Post("/admin/coaching/consultations/{id}/hide", s.adminHideConsultation)
				r.Post("/admin/coaching/consultations/{id}/refund", s.adminRefundConsultation)
				r.Get("/me/coaching/coupons", s.myCoupons)
				r.Get("/me/coaching/referral", s.myCoachingReferral)
				r.Post("/coaching/referrals/check", s.checkCoachingReferral)
				r.Get("/admin/coaching/referrals", s.adminCoachingReferrals)
				r.Get("/admin/coaching/reconciliation", s.adminReconciliation)
				r.With(s.requireNewAcceptance).Post("/coaching/requests/{id}/checkout", s.checkoutReviewRequest)
				// 支払い画面から戻ったときに、Stripe の実際の状態で支払いを確かめる（新規受付を止めていても使える）。
				r.Post("/coaching/requests/{id}/payment/sync", s.syncReviewPayment)
				r.Get("/me/coaching/requests", s.listMyReviewRequests)
				r.Get("/coaching/requests/{id}", s.getReviewRequest)
				r.Post("/coaching/requests/{id}/cancel", s.cancelUnstartedReview)
				// 差し戻された依頼を直して再提出する。差し戻しの後でメッセージ機能を止めても、再提出はできるようにしておく。
				r.Post("/coaching/requests/{id}/resubmit", s.resubmitReviewRequest)
				r.Post("/coaching/requests/{id}/rating", s.rateReview)
				r.Post("/coaching/requests/{id}/helpful", s.answerHelpful)
				// 返却後に任意で書ける感想（本体 #911、#1883 で即時・非匿名化）。
				r.Post("/coaching/requests/{id}/feedback", s.submitReviewFeedback)
				// コーチ側（プロフィール・報酬・プラン・契約・添削の返却）
				// 顔写真（PUT /coach/me/photo）は応募の審査に使うので、閉じない方に置いてある。
				r.Patch("/coach/me", s.updateCoachDuty)
				r.Put("/coach/me/profile", s.updateCoachProfile)
				r.Post("/coach/me/pledge", s.pledgeCoach)
				r.Patch("/coach/me/services", s.updateCoachServices)
				r.Get("/coach/me/earnings", s.coachEarnings)
				// チャージバックによる差引きの判定と異議申立て（本体 #1982）。
				r.Get("/coach/chargeback-determinations", s.coachChargebackDeterminations)
				r.Post("/coach/chargeback-determinations/{id}/objection", s.coachObjectChargeback)
				r.Get("/coach/me/rewards", s.myCoachRewards)
				r.Get("/coach/me/identity-status", s.coachIdentityStatus)
				r.Post("/coach/stripe/onboarding", s.startCoachOnboarding)
				r.Get("/coach/me/availability", s.getMyCoachAvailability)
				r.Put("/coach/me/availability", s.saveCoachAvailability)
				// 価格の申請（本体 #1052）。承認待ちのあいだは上書き・取り下げができる。
				r.Get("/coach/me/prices", s.myCoachPrices)
				r.Post("/coach/me/prices/preview", s.previewCoachPrice)
				r.Put("/coach/me/prices/{plan}", s.applyCoachPrice)
				r.Post("/coach/me/prices/{plan}/withdraw", s.withdrawCoachPrice)
				// 添削項目（追加項目）と見本動画の申請（本体 #1086）。価格とは別に出せる。
				r.Get("/coach/me/offers", s.myCoachOffers)
				r.Put("/coach/me/offers", s.applyCoachOffer)
				r.Post("/coach/me/offers/withdraw", s.withdrawCoachOffer)
				r.Get("/coach/me/plans", s.listMyCoachingPlans)
				r.Post("/coach/me/plans", s.createCoachingPlan)
				r.Patch("/coach/me/plans/{id}", s.updateCoachingPlan)
				r.Get("/coach/contracts", s.listCoachContracts)
				r.Post("/coach/contracts/{id}/accept", s.acceptCoachingContract)
				r.Post("/coach/contracts/{id}/decline", s.declineCoachingContract)
				r.Get("/coach/requests", s.listCoachRequests)
				r.Get("/coach/requests/{id}", s.getCoachReviewRequest)
				r.Get("/coach/feedback", s.listCoachFeedback)
				r.Post("/coaching/requests/{id}/response", s.submitReviewResponse)
				// 注釈写真（本体 #2052）。担当コーチが返却前の依頼に1枚ずつ置き、回答を返すときに ID を添えて添付する。
				r.Post("/coach/requests/{id}/annotation-photos", s.uploadAnnotationPhoto)
				// 確認質問への補足（本体 #1181、1依頼1回）。新規質問は #1883 で廃止し、既存分だけ受ける。
				r.With(s.requireMessaging).Post("/coaching/requests/{id}/clarification", s.submitClarification)
				// 返却前の「内容確認のための差し戻し」（1依頼1回）。コーチから依頼者への質問なので、メッセージ機能と一緒に開ける。
				r.With(s.requireMessaging).Post("/coach/requests/{id}/info-request", s.requestReviewInfo)
				// 引受後・返却前のコーチ都合の辞退。依頼の状態を変えるだけでメッセージではないので、メッセージ機能のフラグには入れない。
				r.Post("/coach/requests/{id}/withdraw", s.withdrawReviewRequest)
				r.Post("/coach/requests/{id}/start", s.startReviewWork)
				// 運営のお金の動き（送金と返金）
				r.Get("/admin/coaching/payments", s.adminCapturedPayments)
				r.Get("/admin/coaching/payments/{id}/guardian", s.adminGuardianPurchase)
				r.Post("/admin/coaching/payments/{id}/guardian", s.adminGuardianPurchase)
				r.Post("/admin/coaching/payments/{id}/refund", s.adminCapturedRefund)
				r.Get("/admin/coaching/payouts", s.adminCoachPayouts)
				r.Post("/admin/coaching/payouts/run", s.adminRunCoachPayouts)
				r.Post("/admin/coaching/payouts/manual", s.adminRecordWiseCoachPayout)
				r.Post("/admin/coaching/payouts/withdrawn-manual", s.adminRecordWithdrawnManualPayout)
				// 合意通貨報酬 (US配線 A13)。送金アダプタ未接続の間、send は拒否される。
				r.Get("/admin/coaching/rewards", s.adminCoachRewards)
				r.Post("/admin/coaching/rewards/accrue", s.adminAccrueCoachReward)
				r.Post("/admin/coaching/rewards/{id}/quality-cancel", s.adminQualityCancelCoachReward)
				r.Post("/admin/coaching/remittances", s.adminCreateCoachRemittance)
				r.Get("/admin/coaching/remittances/wise", s.adminWiseRewards)
				r.Post("/admin/coaching/remittances/wise", s.adminRecordWiseUSD)
				r.Post("/admin/coaching/remittances/{id}/send", s.adminSendCoachRemittance)
				r.Put("/admin/coaching/coaches/{id}/tax-record", s.adminUpsertCoachTaxRecord)
				r.Put("/admin/coaching/coaches/{id}/premium-terms", s.adminUpsertCoachPremiumTerms)
				r.Post("/admin/coaching/contracts/{id}/refund", s.adminRefundCoachingContract)
				r.Post("/admin/coaching/contracts/{id}/support-end", s.adminEndSupportContract)
				r.Post("/admin/coaching/contracts/{id}/support-fault/review", s.adminReviewSupportFault)
				r.Post("/admin/coaching/contracts/{id}/support-fault/finalize", s.adminFinalizeSupportFault)
			})
		})
	})
	return r
}

// requireGuardianConsentOpen は、継続プランの保護者の同意・支払いと保護者リンクの発行を止める（#2316 1H-05）。
// 継続プランは提供を終了したので、既存のリンクで開いても新しい同意や支払いには進めない。
// 閲覧・取消し（revoke）・辞退は止めない。
func (s *Server) requireGuardianConsentOpen(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.GuardianConsentOpen {
			Error(w, http.StatusGone, "guardian_consent_ended", "継続プランの提供は終了しました。保護者の同意とお支払いは受け付けていません")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireNewAcceptance は、新規受付を止めている間、新しい申し込み・購入だけを断る。
// 既存の契約・会話・返金・精算はこの対象にしない。
// ops の新規販売停止 (本体 #1960) もここで効かせる。新規申込の作成と
// 未払い Checkout の開き直しはこのミドルウェアで束ねられているため、
// 停止中は全販売 (日本・米国) の入口が止まる。
func (s *Server) requireNewAcceptance(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.CoachingNewAcceptance {
			Error(w, http.StatusConflict, "new_acceptance_closed", "新しい申し込みは準備中です")
			return
		}
		if err := s.requireSalesOpen(r.Context(), s.q); err != nil {
			writeCheckoutError(w, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireMessaging は、電気通信事業の届出が済むまで、有料の1対1のやりとりの送信を止める。
// 読む・通報・返金は止めない。COACHING_ENABLED とは別に切り替える。
func (s *Server) requireMessaging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.CoachingMessaging {
			Error(w, http.StatusConflict, "messaging_closed", "メッセージのやりとりは準備中です")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireCoaching は、オンラインコーチングを提供していない間、その API を無いものとして扱う。
func (s *Server) requireCoaching(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.CoachingEnabled {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireInjury は、ケガ機能を休眠している間、その API を無いものとして扱う。
func (s *Server) requireInjury(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.InjuryEnabled {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireCommunity は、無料コミュニティを提供していない間、その API を無いものとして扱う（本体 #1962・#2207）。
// 募集投稿による全員へのベル・プッシュ通知もここで止まる。投稿の一覧・保存一覧・商品レビューの読み取りも閉じる。
// 投稿1件ごとの読み取り・コメント・いいね・保存は、大会実況（kind=meet）とケガ有効時のケガ投稿を
// 許可するため、getReadablePost（閲覧）と communityInteractionAllowed（反応）で判定する。
// 削除・通報・管理用の非表示はこの対象にしない。
func (s *Server) requireCommunity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.CommunityEnabled {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// communityInteractionAllowed は、投稿へのコメント・いいね・保存を受け付けてよいかを返す。
// コミュニティ提供中は常によい。閉鎖中は、大会タブの実況スレッド（kind=meet）と、
// ケガ機能が有効な間のケガ投稿（kind=injury）だけを許可する。
func (s *Server) communityInteractionAllowed(kind string) bool {
	if s.cfg.CommunityEnabled {
		return true
	}
	if kind == "meet" {
		return true
	}
	return kind == "injury" && s.cfg.InjuryEnabled
}

// requireCoachList は、コーチ一覧を公開していない間、一覧 API を無いものとして扱う。
// コーチングを開けていても、一覧だけを後から開けられるようにする。応答は requireCoaching と同じ 404。
func (s *Server) requireCoachList(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.CoachingCoachList {
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireCoachListOrFeatured は、一覧を閉じていても特集ページが掲載コーチの詳細を取得できるようにする。
// 特集の指定はリクエストごとに読み、公開条件は従来どおり詳細ハンドラに任せる。
func (s *Server) requireCoachListOrFeatured(next http.Handler) http.Handler {
	closed := s.requireCoachList(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.CoachingCoachList {
			next.ServeHTTP(w, r)
			return
		}
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			closed.ServeHTTP(w, r)
			return
		}
		featured, err := s.loadFeaturedSet(r.Context())
		if err != nil {
			MapDBError(w, err)
			return
		}
		if !featured.ids[id] {
			closed.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// now は現在時刻。テストでは設定の Clock で差し替える。
func (s *Server) now() time.Time {
	if s.cfg.Clock != nil {
		return s.cfg.Clock()
	}
	return time.Now()
}

func (s *Server) present(p postDTO) postDTO {
	if p.Kind == "video" && p.VideoPublicID != "" {
		// ローカルのプレビュー用サンプルは外部ストレージに接続しない。
		if name, ok := strings.CutPrefix(p.VideoPublicID, "local/"); ok && s.cfg.LocalMediaBaseURL != "" {
			p.ThumbnailURL = s.cfg.LocalMediaBaseURL + "/" + name + ".jpg"
			p.PlaybackURL = s.cfg.LocalMediaBaseURL + "/" + name + ".mp4"
			return p
		}
		if p.list {
			p.ThumbnailURL = s.cloud.CardThumbnailURL(p.VideoPublicID)
		} else {
			p.ThumbnailURL = s.cloud.ThumbnailURL(p.VideoPublicID)
		}
		p.PlaybackURL = s.cloud.PlaybackURL(p.VideoPublicID)
	}
	if (p.Kind == "text" || p.Kind == "recruitment" || p.Kind == "instagram" || p.Kind == "x") && p.ImagePublicID != "" {
		if p.list {
			p.ThumbnailURL = s.cloud.CardImageURL(p.ImagePublicID)
		} else {
			p.ThumbnailURL = s.cloud.ImageURL(p.ImagePublicID)
		}
	}
	return p
}
