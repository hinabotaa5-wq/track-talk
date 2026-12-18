package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgconn"
)

type schemaInfo struct {
	Commit   string `json:"commit"`
	Expected uint   `json:"schema_expected"`
	DB       uint   `json:"schema_db"`
	Dirty    bool   `json:"schema_dirty"`
}

type schemaCache struct {
	mu      sync.Mutex
	checked time.Time
	data    schemaInfo
}

func (v schemaInfo) status() string {
	if v.Dirty {
		return "schema_dirty"
	}
	if v.DB < v.Expected {
		return "schema_behind"
	}
	return "ok"
}

func (s *Server) schemaVersion(ctx context.Context, now time.Time) (schemaInfo, error) {
	c := &s.schema
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.checked.IsZero() && now.Sub(c.checked) >= 0 && now.Sub(c.checked) < 30*time.Second {
		return c.data, nil
	}
	v := schemaInfo{Commit: os.Getenv("APP_COMMIT")}
	if v.Commit == "" {
		v.Commit = "unknown"
	}
	expected, err := migrate.ExpectedVersion()
	if err != nil {
		return schemaInfo{}, err
	}
	v.Expected = expected
	if err := s.pool.QueryRow(ctx, "SELECT version,dirty FROM public.schema_migrations").Scan(&v.DB, &v.Dirty); err != nil {
		return schemaInfo{}, err
	}
	c.checked = now
	c.data = v
	return v, nil
}

func (s *Server) logSchema() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := s.schemaVersion(ctx, time.Now())
	if err != nil {
		// 原因を切り分けられるよう、SQLSTATE だけを出す（本文は出さない）。42501 は権限不足（#286 の付与漏れ）。
		slog.Error("schema version unavailable", "sqlstate", sqlState(err))
		return
	}
	slog.Info("schema version", "expected", v.Expected, "db", v.DB, "dirty", v.Dirty)
	if v.DB < v.Expected {
		slog.Error("schema version behind")
	}
	if v.Dirty {
		slog.Error("schema dirty")
	}
}

func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	v, err := s.schemaVersion(r.Context(), time.Now())
	if err != nil {
		JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "schema_unavailable"})
		return
	}
	JSON(w, http.StatusOK, v)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.pool.Ping(r.Context()); err != nil {
		Error(w, http.StatusServiceUnavailable, "unhealthy", "データベースに接続できません")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	v, err := s.schemaVersion(r.Context(), time.Now())
	status := v.status()
	if err != nil {
		status = "schema_unavailable"
	}
	code := http.StatusOK
	if status != "ok" {
		code = http.StatusServiceUnavailable
	}
	JSON(w, code, map[string]string{"status": status})
}

// sqlState は Postgres のエラーなら SQLSTATE を、それ以外は空文字を返す。
func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}
