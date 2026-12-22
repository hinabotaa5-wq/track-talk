package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 特集モード（本体 #985）。特集コーチが1人以上いる間は、公開面に出すコーチを特集のコーチだけにする。
// 見た目の出し分けだけに頼らず、一覧・詳細・指名候補・割当ての API の応答で絞る。
// 指定の正本は DB（coach_profiles の is_featured／featured_order、本体 #1193）。運営が管理画面から切り替える。
// 以前は環境変数 COACHING_FEATURED_COACH_ID で指定していた（本体 #1063 でカンマ区切りの複数指定）。

// featuredCoaches は、特集コーチの ID の並び（featured_order 順）と、特集モードかどうかを返す。
// 特集が0人なら特集モードは切れている（従来の env 空と同じ＝全員公開）。
// 読み取りに失敗したらエラーにする（誰も出ない／全員出る、のどちらにも倒さない）。
func (s *Server) featuredCoaches(ctx context.Context) ([]uuid.UUID, bool, error) {
	return featuredCoachesWith(ctx, s.q)
}

func featuredCoachesWith(ctx context.Context, q *db.Queries) ([]uuid.UUID, bool, error) {
	ids, err := q.ListFeaturedCoaches(ctx)
	if err != nil {
		return nil, false, err
	}
	return ids, len(ids) > 0, nil
}

// featuredSet は、ハンドラ単位で1回だけ読んだ特集の集合。行ごとに読み直さない。
type featuredSet struct {
	ids map[uuid.UUID]bool
	on  bool
}

func (s *Server) loadFeaturedSet(ctx context.Context) (featuredSet, error) {
	return loadFeaturedSetWith(ctx, s.q)
}

func loadFeaturedSetWith(ctx context.Context, q *db.Queries) (featuredSet, error) {
	ids, on, err := featuredCoachesWith(ctx, q)
	if err != nil {
		return featuredSet{}, err
	}
	set := featuredSet{ids: make(map[uuid.UUID]bool, len(ids)), on: on}
	for _, id := range ids {
		set.ids[id] = true
	}
	return set, nil
}

// hidden は、特集モードで公開面から外すコーチ（特集の並びに含まれないコーチ）なら true。
func (f featuredSet) hidden(id uuid.UUID) bool {
	return f.on && !f.ids[id]
}

// listFeaturedCoaches は、特集コーチの ID の並びを返す公開エンドポイント（本体 #1193）。
// Web が実行時に特集ページか一覧かを決めるために使う。認証は不要。特集0人なら空の配列。
// 返すのは、詳細と同じ公開条件（承認済み＋有効価格あり）を満たすコーチだけ（本体 #1289・#1895）。
// 受け取り口座の登録は表示の条件にしない。
// 特集フラグが残ったまま登録終了・未承認になったコーチの ID を返すと、Web が存在しない詳細を
// 取りに行ってしまう。特集モードの判定とゲート（loadFeaturedSet）は従来どおりフラグだけで決める。
func (s *Server) listFeaturedCoaches(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// A15: 国別掲載順。country=US は JST 日次スナップショットの回転順、
	// それ以外 (JP・未指定) は従来の featured_order 順。容量満杯も併せて返す。
	country := "JP"
	if r.URL.Query().Get("country") == "US" {
		country = "US"
	}
	ids, capacityFull, err := s.featuredListing(r.Context(), country)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rows, err := s.q.ListPublicCoaches(r.Context(), nil)
	if err != nil {
		MapDBError(w, err)
		return
	}
	coachIDs := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		coachIDs = append(coachIDs, row.ProfileID)
	}
	prices, err := s.effectiveCoachPrices(r.Context(), s.q, coachIDs)
	if err != nil {
		MapDBError(w, err)
		return
	}
	public := make(map[uuid.UUID]bool, len(rows))
	for _, row := range rows {
		if hasPublicPrice(prices[row.ProfileID]) && acceptsReviewEvent(row.Events) {
			public[row.ProfileID] = true
		}
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if public[id] {
			out = append(out, id.String())
		}
	}
	// 各コーチの詳細（GET /v1/coaches/{id} と同じ形）も並び順で返す。以前は Web が ID を受け取ってから
	// 1人ずつ詳細を取りに行き、トップの表示が2往復待ちになっていた（点検 2026-12-22 M2）。
	// 詳細の公開条件を満たさないコーチ（詳細が 404 になるコーチ）は coaches に入れない。
	details, err := s.publicCoaches(r.Context(), nil)
	if err != nil {
		MapDBError(w, err)
		return
	}
	byID := make(map[string]map[string]any, len(details))
	for _, c := range details {
		if id, ok := publicCoachID(c); ok {
			byID[id.String()] = c
		}
	}
	coaches := make([]map[string]any, 0, len(out))
	for _, id := range out {
		if c, ok := byID[id]; ok {
			coaches = append(coaches, c)
		}
	}
	if err := s.addPublicCoachDetailFields(r.Context(), coaches); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"coach_ids": out, "coaches": coaches, "country": country, "capacity_full": capacityFull})
}

var errTestCoachFeatured = errors.New("test coach cannot be featured")

// setCoachFeatured は、運営がコーチの特集指定と並び順を設定する（本体 #1193）。
// setCoachCountry と同じ形。状態は問わない（承認前のコーチにも先に設定できる）。
func (s *Server) setCoachFeatured(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	// null や型の違う値は、型付きで受けると JSON の時点で落ちてフィールドエラーの形が崩れるため、生の値で受ける
	// （setCoachBestRecordDisplay と同じ形）。
	var raw map[string]json.RawMessage
	if err := DecodeJSON(r, &raw); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	featuredError := func(message string) {
		JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
			Code:    "validation_error",
			Message: "入力内容を確認してください",
			Fields:  map[string]string{"is_featured": message},
		}})
	}
	var isFeatured bool
	rawFeatured, present := raw["is_featured"]
	if !present || string(rawFeatured) == "null" || json.Unmarshal(rawFeatured, &isFeatured) != nil {
		featuredError("特集にするかどうかを指定してください")
		return
	}
	var order *int32
	if isFeatured {
		// 並び順が空欄（未指定・null）なら特集の末尾に入れる（本体 #2101）。
		// 既に特集なら今の並び順のまま保存できる。明示した番号はそのまま使う（11番目なども可）。
		rawOrder, present := raw["featured_order"]
		if present && string(rawOrder) != "null" {
			var parsed int32
			if err := json.Unmarshal(rawOrder, &parsed); err != nil || parsed <= 0 {
				JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
					Code:    "validation_error",
					Message: "入力内容を確認してください",
					Fields:  map[string]string{"featured_order": "特集の並び順は1以上の整数で指定してください"},
				}})
				return
			}
			order = &parsed
		}
	}
	// 特集でないとき featured_order は無視し、保存値は NULL にする（列の CHECK と揃える）。
	c, err := s.withAdminCoachTx(r, admin.ID, "coach.featured", id, func(q *db.Queries) (db.CoachProfile, error) {
		if isFeatured {
			current, err := q.GetCoachProfile(r.Context(), id)
			if err != nil {
				return db.CoachProfile{}, err
			}
			if current.IsTest {
				return db.CoachProfile{}, errTestCoachFeatured
			}
			if order == nil {
				return assignFeaturedOnApproval(r.Context(), q, id)
			}
		}
		return q.SetCoachFeatured(r.Context(), db.SetCoachFeaturedParams{IsFeatured: isFeatured, FeaturedOrder: order, ProfileID: id})
	})
	if errors.Is(err, errTestCoachFeatured) {
		featuredError("テスト用コーチは特集にできません（公開一覧に出さないため）")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}

// assignFeaturedOnApproval は、approved に遷移したコーチを特集の末尾に入れる（本体 #1203）。
// 遷移と同じトランザクションの q で、遷移クエリの成功直後・コミット前に呼ぶ。
// 既に特集のコーチは並び順を変えず、現在の行をそのまま返す。エラーは呼び出し側で遷移ごとロールバックする。
// 特集に入っても公開の条件（口座登録など）は変わらない（特集は公開可否を狭めるだけ、#1193）。
func assignFeaturedOnApproval(ctx context.Context, q *db.Queries, id uuid.UUID) (db.CoachProfile, error) {
	if err := q.LockCoachFeaturedOrder(ctx); err != nil {
		return db.CoachProfile{}, err
	}
	c, err := q.AssignCoachFeaturedIfAbsent(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return q.GetCoachProfile(ctx, id)
	}
	return c, err
}
