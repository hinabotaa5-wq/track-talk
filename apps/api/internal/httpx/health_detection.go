package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 健康情報検知に当たった申込み・回答の一覧と、運営への通知。
//   - 記録（health_detections）は依頼ID・経路・当たった欄名・件数・レベルだけ。本文・検知語は複製しない。
//   - 本文は管理画面の詳細で、元の保存先から読む（GET .../health-detections/{id}）。閲覧は監査記録に残す。
//   - 通知は管理者全員へのベルとプッシュ（notifyOperatorInApp）。本文・検知語・依頼IDは載せない。メールは使わない。
//   - 表示停止は自動で行わない。運営が一覧から依頼IDを選び、既存の表示停止（health-hold）を使う。
//   - 申込みの作成時（スタンダード・プレミアム・米国申込）は検知すると受け付けない（#1891）ので、
//     保存された申込みで記録されるのは差し戻し後の再提出だけ。

const (
	healthDetectionApplication = "application"
	healthDetectionAnswer      = "answer"

	healthDetectionResubmission     = "resubmission"      // 選手の再提出（相談内容、保存はマスキング後）
	healthDetectionInfoRequest      = "info_request"      // コーチの差し戻し（保存はマスキング後）
	healthDetectionStandardResponse = "standard_response" // コーチのスタンダード回答（原文のまま保存）
	healthDetectionPremiumResponse  = "premium_response"  // コーチのプレミアム回答（原文のまま保存）
	healthDetectionClarification    = "clarification"     // コーチの確認質問への補足（原文のまま保存）
)

// healthDetectionPath は通知の行き先。一覧は健康情報の審査画面に載せる。
const healthDetectionPath = "/admin/coaching/health-review"

var healthDetectionSourceLabels = map[string]string{
	healthDetectionResubmission:     "選手の再提出",
	healthDetectionInfoRequest:      "コーチの差し戻し",
	healthDetectionStandardResponse: "コーチの回答（スタンダード）",
	healthDetectionPremiumResponse:  "コーチの回答（プレミアム）",
	healthDetectionClarification:    "コーチの補足",
}

// healthDetectionFields は、検知に当たった欄名だけを重複なしで返す（検知語は返さない）。
func healthDetectionFields(outcome healthScanOutcome) []string {
	fields := make([]string, 0, len(outcome.Detections))
	for _, d := range outcome.Detections {
		if !slices.Contains(fields, d.Field) {
			fields = append(fields, d.Field)
		}
	}
	return fields
}

// recordHealthDetection は、検知があったときだけ記録する。呼び出し元のトランザクションの中で呼ぶ。
func recordHealthDetection(ctx context.Context, q *db.Queries, requestID uuid.UUID, kind, source string, outcome healthScanOutcome, now time.Time) (*db.HealthDetection, error) {
	if !outcome.detected() {
		return nil, nil
	}
	d, err := q.UpsertHealthDetection(ctx, db.UpsertHealthDetectionParams{
		ID: uuid.New(), RequestID: requestID, Kind: kind, Source: source,
		Fields: healthDetectionFields(outcome), Level: string(outcome.Level),
		RedCount: int32(outcome.RedCount), YellowCount: int32(outcome.YellowHits),
		DetectedAt: now,
	})
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// healthDetectionNotice は運営への通知文。経路と時刻だけで、本文・検知語・依頼IDは入れない。
func healthDetectionNotice(d db.HealthDetection) operatorInAppNotice {
	return operatorInAppNotice{
		Title: "健康情報の検知があります",
		Body: strings.Join([]string{
			"種類：" + healthDetectionSourceLabels[d.Source],
			"検知時刻：" + operatorNoticeTime(d.DetectedAt),
			"管理画面の「健康情報の審査」で確認してください",
		}, "\n"),
		URL: healthDetectionPath,
		Tag: "health-detection",
	}
}

// notifyHealthDetection はコミット後に呼ぶ。失敗しても呼び出し元は成功のまま（ログは notifyOperatorInApp が残す）。
func (s *Server) notifyHealthDetection(ctx context.Context, d *db.HealthDetection) {
	if d == nil {
		return
	}
	key := "health-detection-" + d.ID.String() + "-" + d.DetectedAt.UTC().Format(time.RFC3339Nano)
	_ = s.notifyOperatorInApp(ctx, healthDetectionNotice(*d), key, "health_detection_id", d.ID.String())
}

// detectStandardResponseHealth は、スタンダード回答の自由記述を書き換えずに検知する。
func detectStandardResponseHealth(good, drill, hitokoto, cue, success, nextVideo string, fixes, offerBodies []string) healthScanOutcome {
	fields := map[string]*string{
		"good_point": &good, "drill": &drill, "hitokoto": &hitokoto,
		"cue": &cue, "success_criteria": &success, "next_video": &nextVideo,
	}
	for i := range fixes {
		fields[fmt.Sprintf("fix_points.%d", i)] = &fixes[i]
	}
	for i := range offerBodies {
		fields[offerItemField(i)] = &offerBodies[i]
	}
	return detectHealthFields(fields)
}

// detectPremiumResponseHealth は、プレミアム回答（まとめ・動画／グループごとの記入）を書き換えずに検知する。
func detectPremiumResponseHealth(summary string, sections []premiumSection) healthScanOutcome {
	fields := map[string]*string{"summary": &summary}
	for i := range sections {
		fields[fmt.Sprintf("sections.%d", sections[i].groupPosition)] = &sections[i].body
	}
	return detectHealthFields(fields)
}

func healthDetectionJSON(d db.HealthDetection) map[string]any {
	return map[string]any{
		"id": d.ID, "request_id": d.RequestID, "kind": d.Kind, "source": d.Source,
		"fields": d.Fields, "level": d.Level, "red_count": d.RedCount, "yellow_count": d.YellowCount,
		"detected_at": d.DetectedAt, "checked_at": d.CheckedAt, "checked": d.CheckedAt != nil,
	}
}

// adminListHealthDetections は一覧。既定は未確認だけ、?all=1 で確認済みも含める。本文は返さない。
func (s *Server) adminListHealthDetections(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.ListHealthDetections(r.Context(), r.URL.Query().Get("all") == "1")
	if err != nil {
		MapDBError(w, err)
		return
	}
	unchecked, err := s.q.CountUncheckedHealthDetections(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		item := healthDetectionJSON(db.HealthDetection{
			ID: row.ID, RequestID: row.RequestID, Kind: row.Kind, Source: row.Source, Fields: row.Fields,
			Level: row.Level, RedCount: row.RedCount, YellowCount: row.YellowCount,
			DetectedAt: row.DetectedAt, CheckedAt: row.CheckedAt, CheckedBy: row.CheckedBy,
		})
		item["plan"] = row.Plan
		item["request_status"] = row.RequestStatus
		item["held"] = row.HealthHoldAt != nil
		item["masked"] = row.HealthMaskedAt != nil
		items = append(items, item)
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]any{"items": items, "unchecked": unchecked})
}

type healthDetectionText struct {
	Field    string `json:"field"`
	Text     string `json:"text"`
	Detected bool   `json:"detected"`
}

// healthDetectionTexts は、記録の経路の本文を元の保存先から読む（いま保存されている値）。
// 申込み側（再提出・差し戻し）はマスキング後の文が保存されている。表示停止のマスキング後は固定文になっている。
func (s *Server) healthDetectionTexts(ctx context.Context, d db.HealthDetection) ([]healthDetectionText, error) {
	var texts []healthDetectionText
	add := func(field string, value *string) {
		if value == nil || *value == "" {
			return
		}
		texts = append(texts, healthDetectionText{Field: field, Text: *value, Detected: slices.Contains(d.Fields, field)})
	}
	switch d.Source {
	case healthDetectionResubmission, healthDetectionInfoRequest:
		rr, err := s.q.GetReviewRequest(ctx, d.RequestID)
		if err != nil {
			return nil, err
		}
		if d.Source == healthDetectionResubmission {
			add("question", &rr.Question)
		} else {
			add("body", rr.InfoRequest)
		}
	case healthDetectionStandardResponse, healthDetectionPremiumResponse, healthDetectionClarification:
		rs, err := s.q.GetReviewResponse(ctx, d.RequestID)
		if errors.Is(err, pgx.ErrNoRows) {
			return texts, nil
		}
		if err != nil {
			return nil, err
		}
		switch d.Source {
		case healthDetectionClarification:
			add("clarification", rs.Clarification)
		case healthDetectionStandardResponse:
			add("good_point", rs.GoodPoint)
			for i := range rs.FixPoints {
				add(fmt.Sprintf("fix_points.%d", i), &rs.FixPoints[i])
			}
			add("drill", rs.Drill)
			add("hitokoto", rs.Hitokoto)
			add("cue", rs.Cue)
			add("success_criteria", rs.SuccessCriteria)
			add("next_video", rs.NextVideo)
			items, err := s.q.ListReviewResponseItems(ctx, []uuid.UUID{d.RequestID})
			if err != nil {
				return nil, err
			}
			for _, it := range items {
				body := it.Body
				add(offerItemField(int(it.Position)), &body)
			}
		case healthDetectionPremiumResponse:
			add("summary", rs.Summary)
			sections, err := s.q.ListReviewResponseSections(ctx, d.RequestID)
			if err != nil {
				return nil, err
			}
			for _, sec := range sections {
				body := sec.Body
				add(fmt.Sprintf("sections.%d", sec.GroupPosition), &body)
			}
		}
	}
	return texts, nil
}

// adminGetHealthDetection は1件の詳細と本文。本文は応答にだけ載せ、ログ・監査記録には残さない。
// 閲覧したこと（誰が・どの記録を）は監査記録に残す。
func (s *Server) adminGetHealthDetection(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	d, err := s.q.GetHealthDetection(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "検知の記録が見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	texts, err := s.healthDetectionTexts(r.Context(), d)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "依頼が見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := recordAdminAction(r.Context(), s.q, r, admin.ID, "health_detection.view", "health_detection", d.ID,
		nil, map[string]any{"request_id": d.RequestID, "source": d.Source}); err != nil {
		slog.Error("health detection view audit failed", "health_detection_id", d.ID.String(), "err", err)
		MapDBError(w, err)
		return
	}
	if texts == nil {
		texts = []healthDetectionText{}
	}
	out := healthDetectionJSON(d)
	out["texts"] = texts
	JSON(w, http.StatusOK, out)
}

// adminCheckHealthDetection は確認済みにする（冪等）。表示停止・マスキングは別操作（health-hold）。
func (s *Server) adminCheckHealthDetection(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var d db.HealthDetection
	err := s.tx(r.Context(), func(q *db.Queries) error {
		before, err := q.GetHealthDetection(r.Context(), id)
		if err != nil {
			return err
		}
		d, err = q.MarkHealthDetectionChecked(r.Context(), db.MarkHealthDetectionCheckedParams{
			ID: id, CheckedAt: time.Now(), CheckedBy: admin.ID,
		})
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "health_detection.check", "health_detection", d.ID,
			map[string]any{"checked": before.CheckedAt != nil}, map[string]any{"checked": true, "request_id": d.RequestID})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "検知の記録が見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, healthDetectionJSON(d))
}
