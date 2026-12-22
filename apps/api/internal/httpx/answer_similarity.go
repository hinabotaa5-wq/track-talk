package httpx

// #2185：添削回答の使い回しを運営者が見つけられるよう、同じコーチの過去の回答とよく似た回答を記録する。
//
// - 返却（スタンダード・プレミアム）の確定後に、同じコーチの直近の返却済み回答と本文を比べる。
// - 比べ方は文字3グラムの集合の Jaccard 係数（空白・記号を除き、英字は小文字にそろえる）。外部へは送らない。
// - 誤検知で正規の回答が不利にならないことを優先し、短い回答は比べず、しきい値は高めにする。
// - 記録するだけで、返却・確定・報酬・通知・表示は変えない。比べられなくても返却は成功のまま（ログだけ）。
// - 運営者は GET /v1/admin/coaching/answer-similarities で一覧を見て判断する。

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	// answerSimilarityThreshold 以上を「よく似た回答」として記録する。
	answerSimilarityThreshold = 0.85
	// answerSimilarityMinRunes より短い回答（記号・空白を除いた文字数）は比べない（定型の短文で誤検知しない）。
	answerSimilarityMinRunes = 80
	// answerSimilarityWindow は比べる同じコーチの直近の返却済み回答の数。
	answerSimilarityWindow = 50
)

// answerTextSQL は1件の回答の本文（スタンダードの各欄・追加項目、プレミアムのまとめ・グループごとの記入）をまとめる。
const answerTextSQL = `concat_ws(E'\n', rs.good_point, array_to_string(rs.fix_points, E'\n'), rs.drill, rs.hitokoto, rs.cue,
 rs.success_criteria, rs.next_video, rs.summary,
 (SELECT string_agg(body, E'\n' ORDER BY group_position) FROM review_response_sections x WHERE x.request_id = rs.request_id),
 (SELECT string_agg(body, E'\n' ORDER BY position) FROM review_response_items x WHERE x.request_id = rs.request_id))`

// answerShingles は比較用に正規化した文字3グラムの集合と、正規化後の文字数を返す。
func answerShingles(text string) (map[string]struct{}, int) {
	var runes []rune
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			runes = append(runes, r)
		}
	}
	set := map[string]struct{}{}
	for i := 0; i+3 <= len(runes); i++ {
		set[string(runes[i:i+3])] = struct{}{}
	}
	return set, len(runes)
}

// answerSimilarity は2つの回答の Jaccard 係数（0〜1）。どちらかが短すぎるときは 0。
func answerSimilarity(a, b string) float64 {
	sa, na := answerShingles(a)
	sb, nb := answerShingles(b)
	if na < answerSimilarityMinRunes || nb < answerSimilarityMinRunes {
		return 0
	}
	return jaccard(sa, sb)
}

func jaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	small, large := a, b
	if len(small) > len(large) {
		small, large = large, small
	}
	inter := 0
	for k := range small {
		if _, ok := large[k]; ok {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

// recordAnswerSimilarity は返却の確定後に呼ぶ。失敗しても返却には影響させず、ログに残すだけ。
func (s *Server) recordAnswerSimilarity(ctx context.Context, requestID, coachID uuid.UUID) {
	if err := s.detectAnswerSimilarity(ctx, requestID, coachID); err != nil {
		slog.Warn("answer similarity", "request", requestID, "err", err)
	}
}

func (s *Server) detectAnswerSimilarity(ctx context.Context, requestID, coachID uuid.UUID) error {
	var text string
	if err := s.pool.QueryRow(ctx, `SELECT `+answerTextSQL+` FROM review_responses rs WHERE rs.request_id = $1`, requestID).Scan(&text); err != nil {
		return err
	}
	current, n := answerShingles(text)
	if n < answerSimilarityMinRunes {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT rs.request_id, `+answerTextSQL+` FROM review_responses rs
 JOIN review_requests r ON r.id = rs.request_id
 WHERE rs.coach_id = $1 AND rs.request_id <> $2 AND r.returned_at IS NOT NULL
 ORDER BY r.returned_at DESC, rs.request_id LIMIT $3`, coachID, requestID, answerSimilarityWindow)
	if err != nil {
		return err
	}
	type past struct {
		id   uuid.UUID
		text string
	}
	pasts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (past, error) {
		var p past
		err := row.Scan(&p.id, &p.text)
		return p, err
	})
	if err != nil {
		return err
	}
	best, bestID, compared := 0.0, uuid.Nil, 0
	for _, p := range pasts {
		other, m := answerShingles(p.text)
		if m < answerSimilarityMinRunes {
			continue
		}
		compared++
		if score := jaccard(current, other); score > best {
			best, bestID = score, p.id
		}
	}
	if compared == 0 || best < answerSimilarityThreshold {
		return nil
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO review_response_similarities (request_id, coach_id, similar_request_id, score, compared)
 VALUES ($1, $2, $3, $4, $5) ON CONFLICT (request_id) DO NOTHING`, requestID, coachID, bestID, float32(best), compared)
	if err == nil {
		slog.Info("answer similarity detected", "request", requestID, "similar", bestID, "score", best)
	}
	return err
}

type answerSimilarityRow struct {
	RequestID        uuid.UUID  `json:"request_id"`
	SimilarRequestID *uuid.UUID `json:"similar_request_id"`
	CoachID          *uuid.UUID `json:"coach_id"`
	CoachName        string     `json:"coach_name"`
	Plan             string     `json:"plan"`
	Score            float32    `json:"score"`
	Compared         int32      `json:"compared"`
	DetectedAt       time.Time  `json:"detected_at"`
}

// adminListAnswerSimilarities は GET /v1/admin/coaching/answer-similarities。新しい順に最大200件。本文は返さない。
func (s *Server) adminListAnswerSimilarities(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `SELECT x.request_id, x.similar_request_id, x.coach_id, COALESCE(cp.name, ''), rr.plan, x.score, x.compared, x.detected_at
 FROM review_response_similarities x JOIN review_requests rr ON rr.id = x.request_id
 LEFT JOIN coach_profiles cp ON cp.profile_id = x.coach_id
 ORDER BY x.detected_at DESC, x.request_id LIMIT 200`)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (answerSimilarityRow, error) {
		var v answerSimilarityRow
		err := row.Scan(&v.RequestID, &v.SimilarRequestID, &v.CoachID, &v.CoachName, &v.Plan, &v.Score, &v.Compared, &v.DetectedAt)
		return v, err
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if out == nil {
		out = []answerSimilarityRow{}
	}
	JSON(w, http.StatusOK, map[string]any{"similarities": out, "threshold": answerSimilarityThreshold, "min_chars": answerSimilarityMinRunes, "window": answerSimilarityWindow})
}
