package httpx

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/logval"
)

// 運営の状態変更操作の実行者と履歴（本体 #1379、防御監査 ACC-FULL-22）。
//
// 記録は admin_actions（追記専用、migration 000216）に2通りで残す。
//   - source=handler: 操作のトランザクションの中で recordAdminAction を呼んで書く。前後の状態つき。
//     履歴が書けなければ操作ごと取り消す（ロールバックしても運営がやり直せる、DB だけの状態変更に使う）。
//   - source=request: それ以外の運営の書き込み（POST・PUT・PATCH・DELETE）を、成功応答（2xx）のあとに
//     adminAudit ミドルウェアが書く。前後の状態は持たず、実行者・操作（メソッドとルート）・URL の ID だけ。
//     返金・送金・お知らせ送信など外部に出たものを巻き戻せない操作を含むので、書けなかったときは
//     操作は成功のまま、同じ内容を ERROR ログに残す（Cloud Logging から追える）。
// どちらで記録するかは「その要求で requireAdmin が通ったか」で決まり、ルートの一覧を別に持たない。
// 新しい運営の書き込みハンドラを足しても、requireAdmin を使う限り source=request で必ず残る。
// リクエスト本文は残さない（お知らせ本文・問い合わせの回答などの文面や個人情報を履歴に複製しないため）。
// 読み取り（GET）は、1件を開く詳細（URL に対象の ID がある）と書き出し（/export）だけを source=request で残す。
// 一覧・集計の表示は残さない。書き出しのハンドラが自分で記録したときは重ねない。
//
// URL に対象の ID を持たない作成系（招待コード発行・デモコード発行・商品作成・お知らせ送信）と、
// 対象を本文で受ける保全ホールドは、source=request では対象が NULL になり何を作ったか分からないため、
// source=handler で作成した行の ID を対象にして記録する（本体 #1420 OBS-1）。
// source=request のまま残すルート（対象が1件に決まらない一括操作など）は admin_audit_routes_test.go に列挙する。

// adminActionNotRecordedLog は、source=request の履歴が書けなかったときの ERROR ログのメッセージ。
// Cloud Logging のログベースのアラートはこの文字列で拾う（本体 #1420 OBS-2、条件は docs/admin-actions.md）。
// 文字列を変えるときは、アラートの条件も同時に変えること。
const adminActionNotRecordedLog = "admin action not recorded"

type adminAuditKey struct{}

// adminAuditState は、1つのリクエストの中で requireAdmin とハンドラが書き込む印。
type adminAuditState struct {
	actor    *uuid.UUID
	recorded bool
}

func adminAuditFrom(ctx context.Context) *adminAuditState {
	st, _ := ctx.Value(adminAuditKey{}).(*adminAuditState)
	return st
}

// markAdminActor は requireAdmin が通ったときに呼ばれ、その要求の実行者を覚える。
func markAdminActor(r *http.Request, actor uuid.UUID) {
	if st := adminAuditFrom(r.Context()); st != nil {
		id := actor
		st.actor = &id
	}
}

// adminAudit は、運営の書き込みのうち、ハンドラが自分で記録しなかったものを応答のあとに記録する。
// 読み取り（GET）は、1件を開く詳細（URL に対象の ID がある）と書き出し（/export）だけを同じ形で残す。
// 一覧・集計の表示は残さない（画面の再読み込みで行が増え続け、誰の何を見たかの手がかりにもならないため）。
func (s *Server) adminAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read := r.Method == http.MethodGet
		if !isWriteMethod(r.Method) && !read {
			next.ServeHTTP(w, r)
			return
		}
		st := &adminAuditState{}
		ww := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		r = r.WithContext(context.WithValue(r.Context(), adminAuditKey{}, st))
		next.ServeHTTP(ww, r)
		if st.actor == nil || st.recorded || ww.status < 200 || ww.status > 299 {
			return
		}
		pattern, params := routeOf(r)
		targetType, targetID := targetOfRoute(pattern, params)
		if read && targetID == nil && !strings.HasSuffix(pattern, "/export") {
			return
		}
		arg := db.InsertAdminActionParams{
			ID:         uuid.New(),
			ActorID:    *st.actor,
			Action:     r.Method + " " + pattern,
			TargetType: targetType,
			TargetID:   targetID,
			Params:     mustAuditJSON(params),
			Source:     "request",
		}
		// 応答は返したあとなので、利用者が接続を切っても書けるよう、取り消されない文脈で書く。
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if err := s.q.InsertAdminAction(ctx, arg); err != nil {
			slog.Error(adminActionNotRecordedLog,
				"err", err,
				"actor_id", arg.ActorID.String(),
				"action", logval.String(arg.Action),
				"target_type", logval.String(derefString(arg.TargetType)),
				"target_id", logval.String(derefString(arg.TargetID)),
				"params", logval.String(string(arg.Params)),
			)
		}
	})
}

// routeOf は、chi が照合したルートのパターン（/v1/admin/coaching/coaches/{id}/suspend など）と URL のパラメータを返す。
func routeOf(r *http.Request) (string, map[string]string) {
	params := map[string]string{}
	rctx := chi.RouteContext(r.Context())
	if rctx == nil {
		return r.URL.Path, params
	}
	pattern := rctx.RoutePattern()
	if pattern == "" {
		pattern = r.URL.Path
	}
	for i, k := range rctx.URLParams.Keys {
		if k == "" || k == "*" || i >= len(rctx.URLParams.Values) {
			continue
		}
		params[k] = rctx.URLParams.Values[i]
	}
	return pattern, params
}

// targetOfRoute は、パターンの最初の {param} とその直前の区切りを、対象の種別と ID にする。
// 例: /v1/admin/coaching/coaches/{id}/suspend → ("coaches", <id>)。パラメータが無ければ両方 nil。
func targetOfRoute(pattern string, params map[string]string) (*string, *string) {
	segs := strings.Split(strings.Trim(pattern, "/"), "/")
	for i, seg := range segs {
		if !strings.HasPrefix(seg, "{") || !strings.HasSuffix(seg, "}") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}")
		if j := strings.IndexByte(name, ':'); j >= 0 {
			name = name[:j]
		}
		v, ok := params[name]
		if !ok || v == "" {
			return nil, nil
		}
		var typ *string
		if i > 0 {
			t := segs[i-1]
			typ = &t
		}
		return typ, &v
	}
	return nil, nil
}

func mustAuditJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// recordAdminAction は、ハンドラが操作と同じトランザクション（q）で履歴を1件書く（source=handler）。
// 失敗したら呼び出し側で操作ごとロールバックする。書けたら adminAudit の後追い記録は付けない。
func recordAdminAction(ctx context.Context, q *db.Queries, r *http.Request, actor uuid.UUID, action, targetType string, targetID uuid.UUID, before, after any) error {
	return recordAdminActionKey(ctx, q, r, actor, action, targetType, targetID.String(), before, after)
}

// recordAdminActionKey は recordAdminAction の、対象の ID が UUID でないもの（招待コード・デモコードのコード）用。
func recordAdminActionKey(ctx context.Context, q *db.Queries, r *http.Request, actor uuid.UUID, action, targetType, targetID string, before, after any) error {
	_, params := routeOf(r)
	typ, id := targetType, targetID
	arg := db.InsertAdminActionParams{
		ID:         uuid.New(),
		ActorID:    actor,
		Action:     action,
		TargetType: &typ,
		TargetID:   &id,
		Params:     mustAuditJSON(params),
		Source:     "handler",
	}
	if before != nil {
		arg.BeforeState = mustAuditJSON(before)
	}
	if after != nil {
		arg.AfterState = mustAuditJSON(after)
	}
	if err := q.InsertAdminAction(ctx, arg); err != nil {
		return err
	}
	if st := adminAuditFrom(r.Context()); st != nil {
		st.recorded = true
	}
	return nil
}

// coachAuditState は、運営の操作で変わりうるコーチの状態だけを履歴に残す形にする。
func coachAuditState(c db.CoachProfile) map[string]any {
	return map[string]any{
		"status":                    c.Status,
		"on_duty":                   c.OnDuty,
		"is_featured":               c.IsFeatured,
		"featured_order":            c.FeaturedOrder,
		"capacity_limit":            c.CapacityLimit,
		"wise_identity_verified_at": c.WiseIdentityVerifiedAt,
		"rating_reset_at":           c.RatingResetAt,
		"reviewed_at":               c.ReviewedAt,
		// 証拠リンク・証拠画像（本体 #1413）。
		"proof_url":             c.ProofUrl,
		"proof_image_public_id": c.ProofImagePublicID,
		// コーチが選んだ写真（本体 #1456）。運営の coach.photos で変更前後が読めるように。
		"profile_photo_public_ids": c.ProfilePhotoPublicIds,
	}
}

// contractAuditState は、運営の停止・再開で変わる契約の状態だけを履歴に残す形にする。
func contractAuditState(c db.CoachingContract) map[string]any {
	return map[string]any{
		"status":       c.Status,
		"suspended_at": c.SuspendedAt,
		"ends_at":      c.EndsAt,
	}
}

// withAdminCoachTx は、コーチの行1つを変える運営の操作を、変更前の読み取り（行ロック）・変更・履歴の書き込みと
// 合わせて1つのトランザクションで行う（本体 #1379）。コーチが無ければ pgx.ErrNoRows を返す（以前の単発の更新と同じ）。
// どれかが失敗したら全部取り消すので、履歴なしで状態だけ変わることはない。
func (s *Server) withAdminCoachTx(r *http.Request, actor uuid.UUID, action string, id uuid.UUID, change func(q *db.Queries) (db.CoachProfile, error)) (db.CoachProfile, error) {
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return db.CoachProfile{}, err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	before, err := q.LockCoachProfile(ctx, id)
	if err != nil {
		return db.CoachProfile{}, err
	}
	c, err := change(q)
	if err != nil {
		return db.CoachProfile{}, err
	}
	if err := recordAdminAction(ctx, q, r, actor, action, "coach", id, coachAuditState(before), coachAuditState(c)); err != nil {
		return db.CoachProfile{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return db.CoachProfile{}, err
	}
	return c, nil
}
