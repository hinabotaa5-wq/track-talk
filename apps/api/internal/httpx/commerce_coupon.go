package httpx

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// A06 (CM-05): クーポン永続化アダプタ。
// 判定は internal/commerce (referral_coupon.go) が正本で、ここは紹介者・
// クーポン行のロック下で判定してからスナップショットと追記イベントを
// 同じトランザクションで書くことだけを担う。
// 既存国内クーポン (coaching_coupons / coaching_grant_referral) は移行せず
// 従来経路のまま並走させる。JPY と USD のクーポンは currency で分離し、
// 同通貨の注文にしか使えない (commerce.Coupon.EstimateUse)。
// Checkout 連動は reserveCommerceCoupon / commitCommerceCoupon /
// releaseCommerceCoupon を A08 (USD Checkout) が呼ぶ。失敗時に残高が
// 消えない・二重消費されないことは仮確保30分と冪等イベントで担保する。

// recordCommerceAttribution は新規アカウントの紹介帰属を記録する。
// 同じ被紹介者への再送は無操作、違う紹介者への付け替えは競合として拒否する。
func (s *Server) recordCommerceAttribution(ctx context.Context, referrerID, refereeID uuid.UUID, registeredAt time.Time) error {
	if referrerID == uuid.Nil || refereeID == uuid.Nil || referrerID == refereeID || registeredAt.IsZero() {
		return commerce.ErrContract
	}
	if err := s.q.InsertCommerceAttribution(ctx, db.InsertCommerceAttributionParams{
		RefereeID: refereeID, ReferrerID: referrerID, RegisteredAt: registeredAt,
	}); err != nil {
		return err
	}
	row, err := s.q.GetCommerceAttribution(ctx, refereeID)
	if err != nil {
		return err
	}
	if row.ReferrerID != referrerID {
		return commerce.ErrConflict
	}
	return nil
}

// commerceAttributionCounts は購入が紹介帰属90日窓に入るかを判定し、
// 入る場合は紹介者を返す。帰属が無ければ counts=false。
func (s *Server) commerceAttributionCounts(ctx context.Context, refereeID uuid.UUID, purchasedAt time.Time) (bool, uuid.UUID, error) {
	row, err := s.q.GetCommerceAttribution(ctx, refereeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, uuid.Nil, nil
	}
	if err != nil {
		return false, uuid.Nil, err
	}
	attr := commerce.Attribution{
		ReferrerID:   row.ReferrerID.String(),
		RefereeID:    row.RefereeID.String(),
		RegisteredAt: row.RegisteredAt,
	}
	if !attr.CountsPurchase(purchasedAt) {
		return false, uuid.Nil, nil
	}
	return true, row.ReferrerID, nil
}

type commerceReferralCountInput struct {
	CountID     string
	OrderID     string
	ReferrerID  uuid.UUID
	RefereeID   uuid.UUID
	PurchasedAt time.Time
	CouponUsed  bool
	// ReferralCode は数えたときに使われた紹介コード（#2500）。起点返金で
	// コードを無効化するときの取消し範囲をこのコードの分に絞るために残す。
	// 特定できない場合は nil（従来の発行以降の範囲で扱われる）。
	ReferralCode *string
	// Terms はペア成立時点で固定する付与条件。呼び出し側が居住国で選ぶ
	// (commerce.PercentageReferralTerms)。
	Terms commerce.CouponTerms
	Now   time.Time
}

// recordCommerceReferralCount はカウント対象購入1件を記録し、ペアが成立
// したら pending クーポン1枚を発行する。注文IDの再送は既存結果を返し
// 二重発行しない。クーポン利用注文はカウントしない (判定層が拒否)。
// 戻り値は成立したペアキー (未成立・再送で未成立なら "")。
func (s *Server) recordCommerceReferralCount(ctx context.Context, in commerceReferralCountInput) (string, error) {
	var key string
	err := s.tx(ctx, func(q *db.Queries) error {
		var err error
		key, err = recordCommerceReferralCountQ(ctx, q, in)
		return err
	})
	return key, err
}

func recordCommerceReferralCountQ(ctx context.Context, q *db.Queries, in commerceReferralCountInput) (string, error) {
	if in.CountID == "" || in.OrderID == "" || in.ReferrerID == uuid.Nil ||
		in.RefereeID == uuid.Nil || in.ReferrerID == in.RefereeID ||
		in.PurchasedAt.IsZero() || in.Now.IsZero() || !validCommerceCouponCurrency(in.Terms.Currency) {
		return "", commerce.ErrContract
	}
	if err := q.CommerceCouponLock(ctx, "commerce-referrer:"+in.ReferrerID.String()); err != nil {
		return "", err
	}
	program, stored, err := loadCommerceReferralProgram(ctx, q, in.ReferrerID, commerce.PercentageReferralTerms(in.Terms.Currency))
	if err != nil {
		return "", err
	}
	for _, prior := range stored.counts {
		if prior.RefereeID == in.RefereeID && prior.OrderID != in.OrderID && prior.Status != "dissolved" {
			return "", nil
		}
	}
	pair, err := program.AddCount(commerce.ReferralCount{
		ID: in.CountID, OrderID: in.OrderID, RefereeID: in.RefereeID.String(),
		PurchasedAt: in.PurchasedAt, CouponUsed: in.CouponUsed,
	}, in.Now)
	if err != nil {
		return "", err
	}
	// 新規カウント行。既存注文の再送では行が既にある。
	if _, err := q.GetCommerceReferralCountByOrder(ctx, in.OrderID); errors.Is(err, pgx.ErrNoRows) {
		status := "unpaired"
		if in.Now.After(in.PurchasedAt.Add(commerce.CarryoverWindow)) {
			status = "aged_out"
		}
		if _, err := q.InsertCommerceReferralCount(ctx, db.InsertCommerceReferralCountParams{
			CountID: in.CountID, OrderID: in.OrderID, ReferrerID: in.ReferrerID,
			RefereeID: in.RefereeID, PurchasedAt: in.PurchasedAt,
			CouponUsed: in.CouponUsed, Status: status, ReferralCode: in.ReferralCode,
		}); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if err := syncCommerceReferralProgram(ctx, q, in.ReferrerID, program, stored, in.Now); err != nil {
		return "", err
	}
	if pair == nil {
		return "", nil
	}
	return pair.Key, nil
}

// evaluateCommerceCouponPair はペアの pending→available (提供完了+14日) と
// ペア解消を判定して保存する。解消で残ったカウントは繰越しへ戻り、
// 次カウントがあれば即ペアする (判定層の EvaluatePair)。
func (s *Server) evaluateCommerceCouponPair(ctx context.Context, pairKey string, outcomes [2]commerce.OrderOutcome, now time.Time, terms commerce.CouponTerms) (bool, error) {
	if pairKey == "" || now.IsZero() || !validCommerceCouponCurrency(terms.Currency) {
		return false, commerce.ErrContract
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	pairRow, err := q.GetCommerceCouponPairForUpdate(ctx, pairKey)
	if err != nil {
		return false, err
	}
	if err := q.CommerceCouponLock(ctx, "commerce-referrer:"+pairRow.ReferrerID.String()); err != nil {
		return false, err
	}
	if pairRow.Active || pairRow.Dissolved {
		return false, nil
	}
	// tick はペアをロックした後に注文を再読込する。
	if outcomes == [2]commerce.OrderOutcome{} {
		orders, err := q.ListUSDReferralOrders(ctx, &pairKey)
		if err != nil || len(orders) != 2 {
			return false, err
		}
		for i, order := range orders {
			outcomes[i], err = usdReferralOutcome(ctx, q, order)
			if err != nil {
				return false, err
			}
		}
	}
	program, stored, err := loadCommerceReferralProgram(ctx, q, pairRow.ReferrerID, commerce.PercentageReferralTerms(terms.Currency))
	if err != nil {
		return false, err
	}
	var target *commerce.Pair
	for _, pair := range program.Pairs() {
		if pair.Key == pairKey {
			target = pair
			break
		}
	}
	if target == nil {
		return false, commerce.ErrContract
	}
	dissolved, err := program.EvaluatePair(target, outcomes, now)
	if err != nil {
		return false, err
	}
	if err := syncCommerceReferralProgram(ctx, q, pairRow.ReferrerID, program, stored, now); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return dissolved, nil
}

// commerceCouponPairDissolved は、クーポンのペアが解消済みか（起点返金による
// 無効化を含む）を返す。解消済みペアのクーポンは戻し・復活で available にしない。
func commerceCouponPairDissolved(ctx context.Context, q *db.Queries, couponID string) (bool, error) {
	row, err := q.GetCommerceCoupon(ctx, couponID)
	if err != nil {
		return false, err
	}
	if row.PairKey == nil {
		return false, nil
	}
	pair, err := q.GetCommerceCouponPairForUpdate(ctx, *row.PairKey)
	if err != nil {
		return false, err
	}
	return pair.Dissolved, nil
}

func validCommerceCouponCurrency(currency commerce.CouponCurrency) bool {
	return currency == commerce.CurrencyJPY || currency == commerce.CurrencyUSD
}

// storedCommerceProgram は同期差分判定のための保存済み状態。
type storedCommerceProgram struct {
	pairs   map[string]db.CommerceCouponPair
	coupons map[string]db.CommerceCoupon
	counts  map[string]db.CommerceReferralCount
}

// loadCommerceReferralProgram は紹介者の保存済み状態から判定プログラムを復元する。
func loadCommerceReferralProgram(ctx context.Context, q *db.Queries, referrerID uuid.UUID, terms commerce.CouponTerms) (*commerce.ReferralProgram, storedCommerceProgram, error) {
	stored := storedCommerceProgram{
		pairs:   map[string]db.CommerceCouponPair{},
		coupons: map[string]db.CommerceCoupon{},
		counts:  map[string]db.CommerceReferralCount{},
	}
	countRows, err := q.ListCommerceReferralCounts(ctx, referrerID)
	if err != nil {
		return nil, stored, err
	}
	pairRows, err := q.ListCommerceCouponPairs(ctx, referrerID)
	if err != nil {
		return nil, stored, err
	}
	snap := commerce.ReferralProgramSnapshot{ReferrerID: referrerID.String(), Terms: terms}
	for _, row := range countRows {
		stored.counts[row.CountID] = row
		snap.SeenCountIDs = append(snap.SeenCountIDs, row.CountID)
		snap.SeenOrderIDs = append(snap.SeenOrderIDs, row.OrderID)
		if row.Status == "unpaired" {
			snap.Unpaired = append(snap.Unpaired, commerceCountFromRow(row))
		}
	}
	countsByPair := map[string][]db.CommerceReferralCount{}
	for _, row := range countRows {
		if row.PairKey != nil {
			countsByPair[*row.PairKey] = append(countsByPair[*row.PairKey], row)
		}
	}
	for _, row := range pairRows {
		stored.pairs[row.PairKey] = row
		pair := &commerce.Pair{
			Key: row.PairKey, Seq: int(row.Seq), Formed: row.FormedAt,
			Active: row.Active, Dissolved: row.Dissolved,
		}
		members := countsByPair[row.PairKey]
		if row.Dissolved {
			// 解消済みペアのメンバーは counts 側で unpaired/dissolved に
			// 分かれているため、ペア行からは復元できない。判定は
			// Dissolved フラグで止まるので Counts は空でよい。
			members = nil
		}
		for i, member := range members {
			if i < 2 {
				pair.Counts[i] = commerceCountFromRow(member)
			}
		}
		couponRows, err := q.ListCommerceCouponsByPair(ctx, row.PairKey)
		if err != nil {
			return nil, stored, err
		}
		for _, couponRow := range couponRows {
			stored.coupons[couponRow.CouponID] = couponRow
			coupon, err := commerceCouponFromRow(ctx, q, couponRow)
			if err != nil {
				return nil, stored, err
			}
			pair.Coupons = append(pair.Coupons, coupon)
		}
		snap.Pairs = append(snap.Pairs, pair)
	}
	return commerce.RestoreReferralProgram(snap), stored, nil
}

func commerceCountFromRow(row db.CommerceReferralCount) commerce.ReferralCount {
	return commerce.ReferralCount{
		ID: row.CountID, OrderID: row.OrderID, RefereeID: row.RefereeID.String(),
		PurchasedAt: row.PurchasedAt, CouponUsed: row.CouponUsed,
	}
}

// syncCommerceReferralProgram は判定後のプログラム状態を保存済み状態との
// 差分だけ書き込む。新規ペア・クーポンは発行イベント付きで入れる。
func syncCommerceReferralProgram(ctx context.Context, q *db.Queries, referrerID uuid.UUID, program *commerce.ReferralProgram, stored storedCommerceProgram, now time.Time) error {
	snap := program.Snapshot()
	unpaired := map[string]bool{}
	for _, count := range snap.Unpaired {
		unpaired[count.ID] = true
	}
	pairedWith := map[string]string{}
	for _, pair := range snap.Pairs {
		if _, ok := stored.pairs[pair.Key]; !ok {
			if _, err := q.InsertCommerceCouponPair(ctx, db.InsertCommerceCouponPairParams{
				PairKey: pair.Key, ReferrerID: referrerID, Seq: int64(pair.Seq),
				Currency:        string(pair.Coupons[0].Terms.Currency),
				FaceMinor:       pair.Coupons[0].Terms.FaceMinor,
				MinPriceMinor:   pair.Coupons[0].Terms.MinPriceMinor,
				DiscountPercent: pair.Coupons[0].Terms.DiscountPercent,
				ExpiryMonths:    int32(pair.Coupons[0].Terms.ExpiryMonths),
				FormedAt:        pair.Formed,
			}); err != nil {
				return err
			}
		} else if stored.pairs[pair.Key].Active != pair.Active || stored.pairs[pair.Key].Dissolved != pair.Dissolved {
			if _, err := q.UpdateCommerceCouponPairState(ctx, db.UpdateCommerceCouponPairStateParams{
				PairKey: pair.Key, Active: pair.Active, Dissolved: pair.Dissolved,
			}); err != nil {
				return err
			}
		}
		for _, coupon := range pair.Coupons {
			if coupon.ID == "" {
				continue
			}
			if _, ok := stored.coupons[coupon.ID]; !ok {
				if err := insertCommerceCoupon(ctx, q, coupon, now); err != nil {
					return err
				}
			} else if err := updateCommerceCouponIfChanged(ctx, q, stored.coupons[coupon.ID], coupon, now); err != nil {
				return err
			}
		}
		if !pair.Dissolved {
			for _, count := range pair.Counts {
				if count.ID != "" {
					pairedWith[count.ID] = pair.Key
				}
			}
		}
	}
	// カウント状態: unpaired (繰越し) / paired / dissolved・aged_out。
	countRows, err := q.ListCommerceReferralCounts(ctx, referrerID)
	if err != nil {
		return err
	}
	for _, row := range countRows {
		status, pairKey := row.Status, row.PairKey
		switch {
		case unpaired[row.CountID]:
			status, pairKey = "unpaired", nil
		case pairedWith[row.CountID] != "":
			key := pairedWith[row.CountID]
			status, pairKey = "paired", &key
		case row.Status == "paired" || row.Status == "unpaired":
			// ペア解消で外れた、または12か月繰越しを過ぎて落ちた。
			if row.Status == "paired" {
				status = "dissolved"
			} else {
				status = "aged_out"
			}
			pairKey = nil
		}
		if status != row.Status || !sameStringPtr(pairKey, row.PairKey) {
			if _, err := q.UpdateCommerceReferralCountStatus(ctx, db.UpdateCommerceReferralCountStatusParams{
				CountID: row.CountID, Status: status, PairKey: pairKey,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func sameStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// commerceCouponFromRow は保存行＋時計停止区間から判定スナップショットを作る。
func commerceCouponFromRow(ctx context.Context, q *db.Queries, row db.CommerceCoupon) (commerce.Coupon, error) {
	coupon := commerce.Coupon{
		ID: row.CouponID, OwnerID: row.OwnerID.String(),
		Terms: commerce.CouponTerms{
			Currency: commerce.CouponCurrency(row.Currency), FaceMinor: row.FaceMinor,
			MinPriceMinor: row.MinPriceMinor, ExpiryMonths: int(row.ExpiryMonths), DiscountPercent: row.DiscountPercent,
		},
		BalanceMinor: row.BalanceMinor, Status: commerce.CouponStatus(row.Status),
		IssuedAt: row.IssuedAt, ExpirySuspended: row.ExpirySuspended,
		ReservedMinor: row.ReservedMinor,
	}
	if row.PairKey != nil {
		coupon.PairKey = *row.PairKey
	}
	if row.AvailableAt != nil {
		coupon.AvailableAt = *row.AvailableAt
	}
	if row.ExpiresAt != nil {
		coupon.ExpiresAt = *row.ExpiresAt
	}
	if row.ReservationID != nil {
		coupon.ReservationID = *row.ReservationID
	}
	if row.ReservedOrderID != nil {
		coupon.ReservedOrderID = *row.ReservedOrderID
	}
	if row.ReservationEndsAt != nil {
		coupon.ReservationEndsAt = *row.ReservationEndsAt
	}
	stops, err := q.ListCommerceCouponClockStops(ctx, row.CouponID)
	if err != nil {
		return commerce.Coupon{}, err
	}
	for _, stop := range stops {
		cs := commerce.ClockStop{Start: stop.StartedAt}
		if stop.EndedAt != nil {
			cs.End = *stop.EndedAt
		}
		coupon.ClockStops = append(coupon.ClockStops, cs)
	}
	return coupon, nil
}

func insertCommerceCoupon(ctx context.Context, q *db.Queries, coupon commerce.Coupon, now time.Time) error {
	ownerID, err := uuid.Parse(coupon.OwnerID)
	if err != nil {
		return commerce.ErrContract
	}
	if _, err := q.InsertCommerceCoupon(ctx, db.InsertCommerceCouponParams{
		CouponID: coupon.ID, OwnerID: ownerID, PairKey: commerceStrPtr(coupon.PairKey),
		Currency: string(coupon.Terms.Currency), FaceMinor: coupon.Terms.FaceMinor,
		MinPriceMinor: coupon.Terms.MinPriceMinor, ExpiryMonths: int32(coupon.Terms.ExpiryMonths), DiscountPercent: coupon.Terms.DiscountPercent,
		BalanceMinor: coupon.BalanceMinor, Status: string(coupon.Status),
		IssuedAt: coupon.IssuedAt, AvailableAt: commerceTimePtr(coupon.AvailableAt),
		ExpiresAt: commerceTimePtr(coupon.ExpiresAt), ExpirySuspended: coupon.ExpirySuspended,
	}); err != nil {
		return err
	}
	return insertCommerceCouponEvent(ctx, q, coupon.ID, "issued:"+coupon.ID, "issued", coupon.BalanceMinor, "", now)
}

// updateCommerceCouponIfChanged は判定後のスナップショットを書き、
// 状態が変わった場合は対応するイベントを追記する。
func updateCommerceCouponIfChanged(ctx context.Context, q *db.Queries, before db.CommerceCoupon, coupon commerce.Coupon, now time.Time) error {
	if before.BalanceMinor == coupon.BalanceMinor && before.Status == string(coupon.Status) &&
		before.ReservedMinor == coupon.ReservedMinor &&
		sameStringPtr(before.ReservationID, commerceStrPtr(coupon.ReservationID)) &&
		sameTimePtr(before.AvailableAt, commerceTimePtr(coupon.AvailableAt)) &&
		sameTimePtr(before.ExpiresAt, commerceTimePtr(coupon.ExpiresAt)) {
		return nil
	}
	if _, err := q.UpdateCommerceCoupon(ctx, commerceCouponUpdateParams(coupon)); err != nil {
		return err
	}
	kind := ""
	switch {
	case before.Status == "pending" && coupon.Status == commerce.CouponAvailable:
		kind = "activated"
	case coupon.Status == commerce.CouponCanceled && before.Status != "canceled":
		kind = "canceled"
	case coupon.Status == commerce.CouponExpired && before.Status != "expired":
		kind = "expired"
	}
	if kind == "" {
		return nil
	}
	if err := insertCommerceCouponEvent(ctx, q, coupon.ID, kind+":"+coupon.ID, kind, coupon.BalanceMinor, "", now); err != nil {
		return err
	}
	if kind != "activated" || coupon.Terms.DiscountPercent == nil {
		return nil
	}
	// The owner may have withdrawn while a pending coupon was awaiting activation.
	if _, err := q.GetProfileByID(ctx, before.OwnerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if wanted, err := notificationWanted(ctx, q, before.OwnerID, notifyCoaching, true); err != nil || !wanted {
		return err
	}
	url, role := "/me/coaching/tickets", "player"
	title, body := localizeNotificationText(ctx, q, before.OwnerID, url,
		fmt.Sprintf("紹介特典：%d%%OFFクーポン1枚をプレゼントしました", *coupon.Terms.DiscountPercent), referralRewardTerms)
	return q.InsertMessageNotification(ctx, db.InsertMessageNotificationParams{
		ID: uuid.New(), RecipientID: before.OwnerID, Title: &title, Body: &body, Url: &url, CoachingRole: &role,
	})
}

func sameTimePtr(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func commerceCouponUpdateParams(coupon commerce.Coupon) db.UpdateCommerceCouponParams {
	return db.UpdateCommerceCouponParams{
		CouponID: coupon.ID, BalanceMinor: coupon.BalanceMinor,
		Status: string(coupon.Status), AvailableAt: commerceTimePtr(coupon.AvailableAt),
		ExpiresAt:         commerceTimePtr(coupon.ExpiresAt),
		ReservationID:     commerceStrPtr(coupon.ReservationID),
		ReservedOrderID:   commerceStrPtr(coupon.ReservedOrderID),
		ReservedMinor:     coupon.ReservedMinor,
		ReservationEndsAt: commerceTimePtr(coupon.ReservationEndsAt),
		ExpirySuspended:   coupon.ExpirySuspended,
	}
}

func insertCommerceCouponEvent(ctx context.Context, q *db.Queries, couponID, key, kind string, amount int64, orderID string, now time.Time) error {
	if prev, err := q.GetCommerceCouponEventByKey(ctx, key); err == nil {
		if prev.CouponID != couponID || prev.Kind != kind || prev.AmountMinor != amount ||
			!sameStringPtr(prev.OrderID, commerceStrPtr(orderID)) {
			return commerce.ErrConflict
		}
		return nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	_, err := q.InsertCommerceCouponEvent(ctx, db.InsertCommerceCouponEventParams{
		EventID: key, IdempotencyKey: key, CouponID: couponID, Kind: kind,
		AmountMinor: amount, OrderID: commerceStrPtr(orderID), OccurredAt: now,
	})
	return err
}

// mutateCommerceCoupon はクーポン行ロック下で判定を適用し、スナップショットと
// イベントを原子的に書く共通経路。eventKey の再送は無操作で現在状態を返す。
func (s *Server) mutateCommerceCoupon(ctx context.Context, couponID, eventKey, kind string, amount int64, orderID string, now time.Time, apply func(*commerce.Coupon) error) (commerce.Coupon, error) {
	if couponID == "" || eventKey == "" || now.IsZero() {
		return commerce.Coupon{}, commerce.ErrContract
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return commerce.Coupon{}, err
	}
	defer tx.Rollback(ctx)
	coupon, err := mutateCommerceCouponQ(ctx, s.q.WithTx(tx), couponID, eventKey, kind, amount, orderID, now, apply)
	if err != nil {
		return commerce.Coupon{}, err
	}
	return coupon, tx.Commit(ctx)
}

func mutateCommerceCouponQ(ctx context.Context, q *db.Queries, couponID, eventKey, kind string, amount int64, orderID string, now time.Time, apply func(*commerce.Coupon) error) (commerce.Coupon, error) {
	row, err := q.GetCommerceCouponForUpdate(ctx, couponID)
	if err != nil {
		return commerce.Coupon{}, err
	}
	coupon, err := commerceCouponFromRow(ctx, q, row)
	if err != nil {
		return commerce.Coupon{}, err
	}
	if prev, err := q.GetCommerceCouponEventByKey(ctx, eventKey); err == nil {
		if prev.CouponID != couponID || prev.Kind != kind || prev.AmountMinor != amount ||
			!sameStringPtr(prev.OrderID, commerceStrPtr(orderID)) {
			return commerce.Coupon{}, commerce.ErrConflict
		}
		return coupon, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return commerce.Coupon{}, err
	}
	if err := apply(&coupon); err != nil {
		return commerce.Coupon{}, err
	}
	if _, err := q.UpdateCommerceCoupon(ctx, commerceCouponUpdateParams(coupon)); err != nil {
		return commerce.Coupon{}, err
	}
	if err := insertCommerceCouponEvent(ctx, q, couponID, eventKey, kind, amount, orderID, now); err != nil {
		return commerce.Coupon{}, err
	}
	if err := settleCommerceGrantCancelPending(ctx, q, row.Status, coupon); err != nil {
		return commerce.Coupon{}, err
	}
	return coupon, nil
}

// settleCommerceGrantCancelPending は、確保中に紹介の対象購入が返金・チャージバックされ取消し待ちになった
// 特典クーポンが確保から抜けたとき、同じトランザクションで取消しを確定する（#2148）。
// 確定（used）なら相殺して grant を取り消し、解放・期限切れなら使えない状態（canceled・残高0）で終える。
// 取消し待ちでない特典には何もしない。
func settleCommerceGrantCancelPending(ctx context.Context, q *db.Queries, before string, after commerce.Coupon) error {
	if before != string(commerce.CouponReserved) || after.Status == commerce.CouponReserved {
		return nil
	}
	return q.CancelPendingGrantsForCommerceCoupon(ctx, after.ID)
}

type commerceCouponReserveInput struct {
	CouponID               string
	OwnerID                uuid.UUID
	OrderCurrency          commerce.CouponCurrency
	PriceMinor             int64 // P (税Tを含まない)
	OrderAlreadyUsesCoupon bool
	ReservationID          string
	OrderID                string
	Now                    time.Time
}

// reserveCommerceCoupon は Checkout Session 作成時に30分仮確保する (A08 連動)。
// 見積 C = min(残高, P) は判定層が決める。再送 (同じ確保ID・注文・金額) は冪等。
func (s *Server) reserveCommerceCoupon(ctx context.Context, in commerceCouponReserveInput) (commerce.Estimate, commerce.Coupon, error) {
	if in.OwnerID == uuid.Nil || in.ReservationID == "" || in.OrderID == "" {
		return commerce.Estimate{}, commerce.Coupon{}, commerce.ErrContract
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return commerce.Estimate{}, commerce.Coupon{}, err
	}
	defer tx.Rollback(ctx)
	est, coupon, err := reserveCommerceCouponQ(ctx, s.q.WithTx(tx), in)
	if err != nil {
		return commerce.Estimate{}, commerce.Coupon{}, err
	}
	return est, coupon, tx.Commit(ctx)
}

func reserveCommerceCouponQ(ctx context.Context, q *db.Queries, in commerceCouponReserveInput) (commerce.Estimate, commerce.Coupon, error) {
	var estimate commerce.Estimate
	// 金額は判定で決まるため、イベント金額の確定は適用後に行う。
	// ここでは確保IDを冪等キーにし、金額不一致の再送は判定層の Reserve が競合にする。
	coupon, err := mutateCommerceCouponQ(ctx, q, in.CouponID, "reserve:"+in.ReservationID, "reserved", 0, in.OrderID, in.Now, func(c *commerce.Coupon) error {
		est, err := c.EstimateUse(in.OwnerID.String(), in.OrderCurrency, in.PriceMinor, in.OrderAlreadyUsesCoupon, in.Now)
		if err != nil {
			// 既に同じ確保が入っている再送は EstimateUse が status で弾くため、
			// Reserve の冪等判定に委ねる。
			if c.Status == commerce.CouponReserved && c.ReservationID == in.ReservationID && c.ReservedOrderID == in.OrderID {
				estimate = commerce.Estimate{CouponID: c.ID, DiscountMinor: c.ReservedMinor, PriceMinor: in.PriceMinor}
				return nil
			}
			return err
		}
		estimate = est
		return c.Reserve(in.ReservationID, in.OrderID, est, in.Now)
	})
	if err != nil {
		return commerce.Estimate{}, commerce.Coupon{}, err
	}
	if estimate.CouponID == "" {
		// イベント再送で無操作だった場合。確保額から見積を復元する。
		estimate = commerce.Estimate{CouponID: coupon.ID, DiscountMinor: coupon.ReservedMinor, PriceMinor: in.PriceMinor}
	}
	return estimate, coupon, nil
}

// commitCommerceCoupon は支払い成功時に確保額を消費する (A08/A09 連動)。
func (s *Server) commitCommerceCoupon(ctx context.Context, couponID, reservationID string, now time.Time) (commerce.Coupon, error) {
	if reservationID == "" {
		return commerce.Coupon{}, commerce.ErrContract
	}
	return s.mutateCommerceCoupon(ctx, couponID, "commit:"+reservationID, "committed", 0, "", now, func(c *commerce.Coupon) error {
		return c.Commit(reservationID, now)
	})
}

// releaseCommerceCoupon はセッション失効・離脱時に確保額を残高へ戻す。
// 確保中に失効した分は復活しない (判定層 Release)。
func (s *Server) releaseCommerceCoupon(ctx context.Context, couponID, reservationID string, now time.Time) (commerce.Coupon, error) {
	if reservationID == "" {
		return commerce.Coupon{}, commerce.ErrContract
	}
	return s.mutateCommerceCoupon(ctx, couponID, "release:"+reservationID, "released", 0, "", now, func(c *commerce.Coupon) error {
		return c.Release(reservationID, now)
	})
}

// restoreCommerceCouponOffset は返金相殺分を残高へ戻す (A12 連動)。
// idempotencyKey は返金ID等、呼び出し側の冪等キーを渡す。
func (s *Server) restoreCommerceCouponOffset(ctx context.Context, couponID string, amountMinor int64, idempotencyKey string, now time.Time) (commerce.Coupon, error) {
	return s.mutateCommerceCoupon(ctx, couponID, "restore:"+idempotencyKey, "restored", amountMinor, "", now, func(c *commerce.Coupon) error {
		return c.RestoreOffset(amountMinor, now)
	})
}

// setCommerceCouponClockStop は居住国変更で時計停止を開始・終了する。
// 通貨不一致の判定は呼び出し側 (居住地申告) が行い、ここは区間を保存する。
// 開始・終了とも再送は無操作 (判定層 StartClockStop / EndClockStop)。
func (s *Server) setCommerceCouponClockStop(ctx context.Context, couponID string, stop bool, at time.Time) (commerce.Coupon, error) {
	if couponID == "" || at.IsZero() {
		return commerce.Coupon{}, commerce.ErrContract
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return commerce.Coupon{}, err
	}
	defer tx.Rollback(ctx)
	coupon, err := setCommerceCouponClockStopQ(ctx, s.q.WithTx(tx), couponID, stop, at)
	if err != nil {
		return commerce.Coupon{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return commerce.Coupon{}, err
	}
	return coupon, nil
}

// setCommerceCouponClockStopQ holds the coupon row lock until the caller commits.
func setCommerceCouponClockStopQ(ctx context.Context, q *db.Queries, couponID string, stop bool, at time.Time) (commerce.Coupon, error) {
	row, err := q.GetCommerceCouponForUpdate(ctx, couponID)
	if err != nil {
		return commerce.Coupon{}, err
	}
	coupon, err := commerceCouponFromRow(ctx, q, row)
	if err != nil {
		return commerce.Coupon{}, err
	}
	switch coupon.Status {
	case commerce.CouponPending, commerce.CouponAvailable, commerce.CouponReserved:
	default:
		return coupon, nil
	}
	open := false
	for _, cs := range coupon.ClockStops {
		if cs.End.IsZero() {
			open = true
		}
	}
	if stop && !open && !coupon.IsExpiredAt(at) {
		coupon.StartClockStop(at)
		stopID := fmt.Sprintf("%s:%d", couponID, at.UnixNano())
		if _, err := q.InsertCommerceCouponClockStop(ctx, db.InsertCommerceCouponClockStopParams{
			StopID: stopID, CouponID: couponID, StartedAt: at,
		}); err != nil {
			return commerce.Coupon{}, err
		}
		if err := insertCommerceCouponEvent(ctx, q, couponID, "clock-stop-start:"+stopID, "clock_stop_started", 0, "", at); err != nil {
			return commerce.Coupon{}, err
		}
	}
	if !stop && open {
		coupon.EndClockStop(at)
		ended := coupon.ClockStops[len(coupon.ClockStops)-1].End
		if _, err := q.CloseCommerceCouponClockStop(ctx, db.CloseCommerceCouponClockStopParams{
			CouponID: couponID, EndedAt: ended,
		}); err != nil {
			return commerce.Coupon{}, err
		}
		key := fmt.Sprintf("clock-stop-end:%s:%d", couponID, ended.UnixNano())
		if err := insertCommerceCouponEvent(ctx, q, couponID, key, "clock_stop_ended", 0, "", at); err != nil {
			return commerce.Coupon{}, err
		}
	}
	return coupon, nil
}

// syncResidenceCouponClocks updates the owner's live coupons in the same
// transaction that saves the residence and its consents.
func syncResidenceCouponClocks(ctx context.Context, q *db.Queries, ownerID uuid.UUID, country string) error {
	if err := q.CommerceCouponLock(ctx, "commerce-referrer:"+ownerID.String()); err != nil {
		return err
	}
	matchingCurrency := commerce.CurrencyJPY
	if country == "US" {
		matchingCurrency = commerce.CurrencyUSD
	}
	now := time.Now()
	for _, currency := range []commerce.CouponCurrency{commerce.CurrencyJPY, commerce.CurrencyUSD} {
		rows, err := q.ListCommerceCouponsByOwner(ctx, db.ListCommerceCouponsByOwnerParams{
			OwnerID: ownerID, Currency: string(currency),
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			switch commerce.CouponStatus(row.Status) {
			case commerce.CouponPending, commerce.CouponAvailable, commerce.CouponReserved:
				if _, err := setCommerceCouponClockStopQ(ctx, q, row.CouponID, currency != matchingCurrency, now); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// listCommerceCoupons は所有者の同通貨クーポンを判定スナップショットで返す (A07/A08)。
func (s *Server) listCommerceCoupons(ctx context.Context, ownerID uuid.UUID, currency commerce.CouponCurrency) ([]commerce.Coupon, error) {
	rows, err := s.q.ListCommerceCouponsByOwner(ctx, db.ListCommerceCouponsByOwnerParams{
		OwnerID: ownerID, Currency: string(currency),
	})
	if err != nil {
		return nil, err
	}
	coupons := make([]commerce.Coupon, 0, len(rows))
	for _, row := range rows {
		coupon, err := commerceCouponFromRow(ctx, s.q, row)
		if err != nil {
			return nil, err
		}
		coupons = append(coupons, coupon)
	}
	return coupons, nil
}

type commerceCouponTickResult struct {
	ReservationsReleased int
	CouponsExpired       int
	RemindersSent        int
}

// runCommerceCouponTick は仮確保30分の自動解放、クーポン失効、期限前通知
// (30日前・7日前) を発火させる。既存 coaching
// tick から呼ばれる。遷移は通常経路と同じ行ロック＋判定を通り、決定的な
// 冪等キーを使うので tick の再実行・重複実行で二重遷移・二重通知にならない。
// 通知はベル (InsertMessageNotification) のみで、実メール送信はしない。
func (s *Server) runCommerceCouponTick(ctx context.Context, now time.Time) (commerceCouponTickResult, error) {
	var out commerceCouponTickResult
	// 1件の失敗で残りの評価・解放・失効・通知を止めない（#2494、通知は
	// #2350）。失敗した件は各処理のトランザクションが巻き戻るため状態が
	// 進まず、次回の tick で再試行される。エラーは捨てずに対象を付けて
	// 集約し、全件処理後に返して stage 側のエラーログで気づける形にする。
	var errs []error
	keys, err := s.q.ListPendingUSDReferralPairs(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("list pending USD referral pairs: %w", err))
	}
	for _, key := range keys {
		if _, err := s.evaluateCommerceCouponPair(ctx, key, [2]commerce.OrderOutcome{}, now, commerce.PercentageReferralTerms(commerce.CurrencyUSD)); err != nil {
			errs = append(errs, fmt.Errorf("evaluate coupon pair %s: %w", key, err))
			continue
		}
	}
	candidates, err := s.q.ListCommerceCouponTickCandidates(ctx, now)
	if err != nil {
		errs = append(errs, fmt.Errorf("list coupon tick candidates: %w", err))
	}
	for _, row := range candidates {
		released, expired, err := s.expireCommerceCouponCandidate(ctx, row.CouponID, now)
		if err != nil {
			errs = append(errs, fmt.Errorf("expire coupon candidate %s: %w", row.CouponID, err))
			continue
		}
		if released {
			out.ReservationsReleased++
		}
		if expired {
			out.CouponsExpired++
		}
	}
	for _, days := range []int32{30, 7} {
		rows, err := s.q.ListCommerceCouponsToRemind(ctx, db.ListCommerceCouponsToRemindParams{
			Now: now, Days: days,
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("list %dd reminders: %w", days, err))
			continue
		}
		for _, row := range rows {
			sent, err := s.remindCommerceCouponExpiry(ctx, row, days, now)
			if err != nil {
				errs = append(errs, fmt.Errorf("remind %dd coupon %s: %w", days, row.CouponID, err))
				continue
			}
			if sent {
				out.RemindersSent++
			}
		}
	}
	return out, errors.Join(errs...)
}

func (s *Server) expireCommerceCouponCandidate(ctx context.Context, couponID string, now time.Time) (released, expired bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, false, err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	row, err := q.GetCommerceCouponForUpdate(ctx, couponID)
	if err != nil {
		return false, false, err
	}
	coupon, err := commerceCouponFromRow(ctx, q, row)
	if err != nil {
		return false, false, err
	}
	reservationID := coupon.ReservationID
	// 起点返金で解消済みのペアのクーポンは、確保期限切れでも available に戻さず取り消す（#1961）。
	if coupon.Status == commerce.CouponReserved || coupon.Status == commerce.CouponAvailable {
		dissolved, err := commerceCouponPairDissolved(ctx, q, couponID)
		if err != nil {
			return false, false, err
		}
		if dissolved {
			coupon.Status = commerce.CouponCanceled
			coupon.BalanceMinor = 0
			coupon.ReservedMinor = 0
			coupon.ReservationID, coupon.ReservedOrderID = "", ""
			coupon.ReservationEndsAt = time.Time{}
			if _, err := q.UpdateCommerceCoupon(ctx, commerceCouponUpdateParams(coupon)); err != nil {
				return false, false, err
			}
			if err := insertCommerceCouponEvent(ctx, q, couponID, "origin-void-release:"+couponID, "canceled", 0, "", now); err != nil {
				return false, false, err
			}
			if err := settleCommerceGrantCancelPending(ctx, q, row.Status, coupon); err != nil {
				return false, false, err
			}
			return false, false, tx.Commit(ctx)
		}
	}
	if coupon.Status == commerce.CouponReserved && now.After(coupon.ReservationEndsAt) {
		releasable, err := s.canReleaseExpiredUSDHold(ctx, q, coupon.ReservedOrderID)
		if err != nil || !releasable {
			return false, false, err
		}
	}
	heldOrder := coupon.ReservedOrderID
	if coupon.ExpireReservation(now) {
		released = coupon.Status == commerce.CouponAvailable
		expired = coupon.Status == commerce.CouponExpired
		// 払われずに切れた確保で差し引いていた紹介の相殺を戻す（本体 #2488。円は releaseReviewCoupon）。
		if err := restoreUnpaidUSDHoldOffset(ctx, q, heldOrder); err != nil {
			return false, false, err
		}
	} else if coupon.Expire(now) {
		expired = true
	} else {
		return false, false, tx.Commit(ctx)
	}
	if _, err := q.UpdateCommerceCoupon(ctx, commerceCouponUpdateParams(coupon)); err != nil {
		return false, false, err
	}
	kind, key := "released", "tick-release:"+reservationID
	if expired {
		kind, key = "expired", "tick-expire:"+couponID
	}
	if err := insertCommerceCouponEvent(ctx, q, couponID, key, kind, coupon.BalanceMinor, "", now); err != nil {
		return false, false, err
	}
	if err := settleCommerceGrantCancelPending(ctx, q, row.Status, coupon); err != nil {
		return false, false, err
	}
	return released, expired, tx.Commit(ctx)
}

func (s *Server) remindCommerceCouponExpiry(ctx context.Context, row db.CommerceCoupon, days int32, now time.Time) (bool, error) {
	coupon, err := commerceCouponFromRow(ctx, s.q, row)
	if err != nil {
		return false, err
	}
	// 実効期限 (時計停止込み) で判定する。停止中・停止超過で実効期限が
	// 窓の外なら通知せず、通知済み印も付けない。
	effective := coupon.EffectiveExpiry(now)
	if effective.IsZero() || !effective.After(now) || effective.After(now.Add(time.Duration(days)*24*time.Hour)) {
		return false, nil
	}
	marked, err := s.q.MarkCommerceCouponReminded(ctx, db.MarkCommerceCouponRemindedParams{
		CouponID: row.CouponID, Days: days, Now: now,
	})
	if err != nil || marked == 0 {
		return false, err
	}
	// owner_id には profiles への FK がなく、退会後もクーポン行は残る。
	// 通知先 notifications.recipient_id は profiles への FK を持つため、
	// 退会済み所有者には通知せず、当該窓の通知済み印だけ消費して終える（#2350）。
	if _, err := s.q.GetProfileByID(ctx, row.OwnerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	wanted, err := notificationWanted(ctx, s.q, row.OwnerID, notifyCoaching, true)
	if err != nil || !wanted {
		return true, err
	}
	title := fmt.Sprintf("紹介特典クーポンの有効期限まであと%d日以内です", days)
	body := fmt.Sprintf("%sクーポン（残高%s）の有効期限が近づいています。期限を過ぎると使えなくなります。",
		commerceCouponFaceLabel(coupon), commerceCouponAmountLabel(coupon.Terms.Currency, coupon.BalanceMinor))
	if coupon.Terms.DiscountPercent != nil {
		body = fmt.Sprintf("%d%%OFFクーポンの有効期限が近づいています。期限を過ぎると使えなくなります。", *coupon.Terms.DiscountPercent)
	}
	url, role := "/me/coaching/tickets", "player"
	title, body = localizeNotificationText(ctx, s.q, row.OwnerID, url, title, body)
	if err := s.q.InsertMessageNotification(ctx, db.InsertMessageNotificationParams{
		ID: uuid.New(), RecipientID: row.OwnerID, Title: &title, Body: &body, Url: &url, CoachingRole: &role,
	}); err != nil {
		return false, err
	}
	return true, nil
}

func commerceCouponFaceLabel(coupon commerce.Coupon) string {
	if coupon.Terms.DiscountPercent != nil {
		return fmt.Sprintf("%d%%OFF", *coupon.Terms.DiscountPercent)
	}
	return commerceCouponAmountLabel(coupon.Terms.Currency, coupon.Terms.FaceMinor)
}

func commerceCouponAmountLabel(currency commerce.CouponCurrency, minor int64) string {
	if currency == commerce.CurrencyUSD {
		return fmt.Sprintf("$%d.%02d", minor/100, minor%100)
	}
	return fmt.Sprintf("¥%d", minor)
}
