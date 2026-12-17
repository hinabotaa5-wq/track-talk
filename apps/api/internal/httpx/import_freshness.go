package httpx

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/jst"
)

type importWarnings struct {
	mu   sync.Mutex
	days map[string]string
}

var updateQueries = map[string]string{
	"international": "SELECT max(updated_at) FROM competitions WHERE prefecture='00'",
	"jp":            "SELECT max(updated_at) FROM domestic_majors WHERE country='jp'",
	"us":            "SELECT max(updated_at) FROM domestic_majors WHERE country='us'",
	"hosts":         "SELECT CASE WHEN count(*)=2 THEN min(latest) END FROM (SELECT max(updated_at) latest FROM major_hosts WHERE kind IN ('worlds','olympics') GROUP BY kind) AS dates",
}

func importStale(key string, updated *time.Time, now time.Time) bool {
	days := 8
	if key == "hosts" {
		days = 135
	}
	return updated == nil || now.Sub(*updated) > time.Duration(days)*24*time.Hour
}

func (s *Server) importUpdated(ctx context.Context, key string) (*time.Time, error) {
	var last *time.Time
	err := s.pool.QueryRow(ctx, updateQueries[key]).Scan(&last)
	return last, err
}

func (s *Server) importList(w http.ResponseWriter, r *http.Request, key string, data map[string]any) {
	last, err := s.importUpdated(r.Context(), key)
	if err != nil {
		MapDBError(w, err)
		return
	}
	data["data_updated_at"] = last
	data["data_stale"] = importStale(key, last, s.now())
	w.Header().Set("Cache-Control", publicListCache)
	JSON(w, http.StatusOK, data)
}

// プロセス内で同日分を抑止する。再起動後は同日でも再通知する場合がある。
func (w *importWarnings) mark(key, day string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.days == nil {
		w.days = map[string]string{}
	}
	if w.days[key] == day {
		return false
	}
	w.days[key] = day
	return true
}

func (s *Server) checkImportFreshness(ctx context.Context) []string {
	stale := []string{}
	now := s.now()
	day := now.In(jst.Zone).Format("2006-01-02")
	for _, key := range []string{"international", "jp", "us", "hosts"} {
		last, err := s.importUpdated(ctx, key)
		if err != nil {
			slog.Warn("import freshness query failed", "dataset", key)
			continue
		}
		if !importStale(key, last, now) {
			continue
		}
		stale = append(stale, key)
		if s.importWarnings.mark(key, day) {
			slog.Warn("stale import", "dataset", key, "last", last)
			s.alertOps(ctx, "大会データの更新を確認してください", "対象 "+key+" の更新が確認できません。Imports の結果と公式発表を確認してください。", "import-stale-"+key+"-"+day)
		}
	}
	return stale
}
