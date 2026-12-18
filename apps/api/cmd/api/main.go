package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/competitions"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	slog.Info("stripe", "mode", cfg.StripeMode(), "coaching_enabled", cfg.CoachingEnabled)
	for _, warning := range cfg.SecurityWarnings() {
		slog.Warn("config: security setting missing", "warning", warning)
	}
	if err := config.RequireLocalDatabase(cfg.DatabaseURL); err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	if !cfg.DatabaseMigrationsExternal {
		if err := migrate.Up(cfg.DatabaseURL); err != nil {
			slog.Error("migrate", "err", err)
			os.Exit(1)
		}
	}
	ctx := context.Background()
	pool, err := db.NewPool(ctx, cfg.DatabaseURL, db.AppNameAPI)
	if err != nil {
		slog.Error("db", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		slog.Error("db ping", "err", err)
		os.Exit(1)
	}
	if cfg.IdentityReaderURL != "" {
		var isolated bool
		err := pool.QueryRow(pingCtx, `SELECT NOT (r.rolsuper OR r.rolcreaterole)
			AND NOT pg_has_role(c.relowner, 'MEMBER')
			AND NOT pg_has_role(p.relowner, 'MEMBER')
			AND NOT pg_has_role(b.nspowner, 'MEMBER')
			AND NOT has_schema_privilege(b.oid, 'USAGE,CREATE')
			AND NOT has_table_privilege(c.oid, 'TRUNCATE')
			AND NOT has_table_privilege(p.oid, 'TRUNCATE')
			AND NOT has_parameter_privilege('session_replication_role', 'SET')
			AND NOT COALESCE(has_table_privilege(to_regclass('public.coach_legal_identities'), 'SELECT'), false)
			FROM pg_class c, pg_class p, pg_namespace b, pg_roles r
			WHERE c.oid='public.coach_profiles'::regclass AND p.oid='public.coaching_plans'::regclass
			AND b.nspname='identity_boundary' AND r.rolname=current_user`).Scan(&isolated)
		if err != nil || !isolated {
			slog.Error("identity boundary database privileges")
			os.Exit(1)
		}
	}
	removed, err := db.New(pool).DeletePastCompetitionSeasons(ctx, int32(competitions.SeasonYear(time.Now())))
	if err != nil {
		slog.Error("drop previous competition seasons", "err", err)
		os.Exit(1)
	}
	if removed > 0 {
		slog.Info("dropped previous competition seasons", "rows", removed)
	}
	verifier, err := auth.NewVerifier(cfg.JWTSecret, cfg.SupabaseURL, cfg.JWTAUD)
	if err != nil {
		slog.Error("jwt", "err", err)
		os.Exit(1)
	}
	// Cloud Run は 0 台から起動するたびにここを通るので、Cloudinary の確認は待たずに受け付けを始める。
	go func() {
		presetCtx, presetCancel := context.WithTimeout(ctx, 15*time.Second)
		defer presetCancel()
		if err := (cloudinary.Client{
			Cloud:   cfg.CloudName,
			Key:     cfg.CloudAPIKey,
			Secret:  cfg.CloudAPISecret,
			APIBase: cfg.CloudAPIBase,
		}).EnsureUploadPresets(presetCtx); err != nil {
			slog.Error("cloudinary presets", "err", err)
		}
	}()
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           httpx.New(cfg, pool, verifier),
		ReadHeaderTimeout: 5 * time.Second,
		// ボディを極端に遅く送る接続や、放置された keep-alive 接続が資源を握り続けないようにする。
		// WriteTimeout は、時間のかかる tick の応答を切らないよう設けない。
		ReadTimeout: 30 * time.Second,
		IdleTimeout: 120 * time.Second,
	}
	go func() {
		slog.Info("listen", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http", "err", err)
			os.Exit(1)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutCtx, shutCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer shutCancel()
	_ = srv.Shutdown(shutCtx)
}
