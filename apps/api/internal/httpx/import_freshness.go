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
	// 国際大会は週次実行だが、前回更新から6日未満だと取得を省略するため、
	// 実取り込みの位相がずれると正常でも更新間隔が約13日まで伸びる（#2409）。
	// 8日だと誤警報になるので、遅延の猶予を足して15日とする。
	// 国内・米国は省略がなく毎週取得するので8日、開催地は年3回で135日。
	days := 8
	switch key {
	case "international":
		days = 15
	case "hosts":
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
