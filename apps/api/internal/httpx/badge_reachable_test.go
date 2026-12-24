package httpx_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// 本体 #2408：アプリアイコンのバッジは、利用者が既読にできる未読だけを数える。
// 役割付きのコーチング通知の行き先の全種類について、「バッジに数えるか」と「既読化の経路があり、受信者がその画面を開けて
// 開くと既読になるか」が一致することを表で固定する。
//
// 行き先を足す・既読化の呼び出し（coachingReadOnSuccess）を足す・外すときは、
// queries/notifications.sql の CountUnreadNotificationsForBadge とこの表を一緒に直すこと。
func TestBadgeCountsOnlyReachableCoachingUnread(t *testing.T) {
	type fixture struct {
		me, other                                        uuid.UUID
		myCoachReview, otherCoachReview, heldCoachReview uuid.UUID
		myRequest, otherRequest                          uuid.UUID
		myConsult                                        uuid.UUID
		coachContract, playerContract                    uuid.UUID
	}
	type tc struct {
		name  string
		kind  string // 既定は message
		role  string
		url   func(f fixture) string
		rr    func(f fixture) *uuid.UUID // review_request_id
		count bool
		// count が真のとき、開くと既読になる画面の API。空なら既読化を確かめない（表の行き先が画面と同じ形であることは
		// 個別のテストで担保済みのもの）。
		read func(f fixture) string
	}
	s := func(v string) func(fixture) string { return func(fixture) string { return v } }
	missing := uuid.NewString()
	cases := []tc{
		// コーチ宛て（受信者は承認済みコーチ）
		{name: "coach /coach", role: "coach", url: s("/coach"), count: true, read: s("/v1/coach/me")},
		{name: "coach /coach/apply", role: "coach", url: s("/coach/apply"), count: true, read: s("/v1/coach/me")},
		{name: "coach /coach/reviewing", role: "coach", url: s("/coach/reviewing"), count: true, read: s("/v1/coach/me")},
		{name: "coach /coach/price", role: "coach", url: s("/coach/price"), count: true, read: s("/v1/coach/me/prices")},
		{name: "coach /coach/feedback", role: "coach", url: s("/coach/feedback"), count: true, read: s("/v1/coach/feedback")},
		{name: "coach /coach/feedback#latest", role: "coach", url: s("/coach/feedback#latest"), count: true, read: s("/v1/coach/feedback")},
		// クエリ文字列付きは既読化（完全一致）でも一致しないので、数えない。
		{name: "coach /coach/feedback?x=1", role: "coach", url: s("/coach/feedback?x=1")},
		// 既読化の経路がない行き先。
		{name: "coach /coach/payouts", role: "coach", url: s("/coach/payouts")},
		{name: "coach /coach/support-consults", role: "coach", url: s("/coach/support-consults")},
		{name: "coach /coach/contracts", role: "coach", url: s("/coach/contracts")},
		// 依頼：担当で開ける状態のものだけ。
		{name: "coach /coach/requests/{mine}", role: "coach", url: func(f fixture) string { return "/coach/requests/" + f.myCoachReview.String() },
			count: true, read: func(f fixture) string { return "/v1/coach/requests/" + f.myCoachReview.String() }},
		{name: "coach /coach/requests/{other coach}", role: "coach", url: func(f fixture) string { return "/coach/requests/" + f.otherCoachReview.String() }},
		{name: "coach /coach/requests/{missing}", role: "coach", url: s("/coach/requests/" + missing)},
		{name: "coach /coach/requests/{held}", role: "coach", url: func(f fixture) string { return "/coach/requests/" + f.heldCoachReview.String() }},
		{name: "coach review_resubmitted {mine}", kind: "review_resubmitted", role: "coach", rr: func(f fixture) *uuid.UUID { return &f.myCoachReview },
			count: true, read: func(f fixture) string { return "/v1/coach/requests/" + f.myCoachReview.String() }},
		{name: "coach review_nomination_ended {other coach}", kind: "review_nomination_ended", role: "coach", rr: func(f fixture) *uuid.UUID { return &f.otherCoachReview }},
		// 契約：当事者の契約が残っているものだけ。
		{name: "coach /coach/support-contracts/{mine}", role: "coach", url: func(f fixture) string { return "/coach/support-contracts/" + f.coachContract.String() }, count: true},
		{name: "coach /coach/support-contracts/{missing}", role: "coach", url: s("/coach/support-contracts/" + missing)},
		{name: "coach /coaching/personal/{mine}", role: "coach", url: func(f fixture) string { return "/coaching/personal/" + f.coachContract.String() },
			count: true, read: func(f fixture) string { return "/v1/coaching/contracts/" + f.coachContract.String() }},
		{name: "coach /coaching/personal/{as player}", role: "coach", url: func(f fixture) string { return "/coaching/personal/" + f.playerContract.String() }},
		{name: "coach /coaching/personal/{missing}", role: "coach", url: s("/coaching/personal/" + missing)},

		// 選手宛て
		{name: "player /me/coaching", role: "player", url: s("/me/coaching"), count: true, read: s("/v1/me/coaching")},
		{name: "player /me/coaching/tickets", role: "player", url: s("/me/coaching/tickets"), count: true, read: s("/v1/me/coaching/coupons")},
		{name: "player /me/coaching/other", role: "player", url: s("/me/coaching/other")},
		{name: "player /coaching/requests/{mine}", role: "player", url: func(f fixture) string { return "/coaching/requests/" + f.myRequest.String() },
			count: true, read: func(f fixture) string { return "/v1/coaching/requests/" + f.myRequest.String() }},
		{name: "player /coaching/requests/{other}", role: "player", url: func(f fixture) string { return "/coaching/requests/" + f.otherRequest.String() }},
		{name: "player /coaching/requests/{missing}", role: "player", url: s("/coaching/requests/" + missing)},
		{name: "player review_returned {mine}", kind: "review_returned", role: "player", rr: func(f fixture) *uuid.UUID { return &f.myRequest },
			count: true, read: func(f fixture) string { return "/v1/coaching/requests/" + f.myRequest.String() }},
		{name: "player /coaching/support-consults/{mine}", role: "player", url: func(f fixture) string { return "/coaching/support-consults/" + f.myConsult.String() },
			count: true, read: func(f fixture) string { return "/v1/support-consults/" + f.myConsult.String() }},
		{name: "player /coaching/support-consults/{missing}", role: "player", url: s("/coaching/support-consults/" + missing)},
		{name: "player /coaching/personal/{mine}", role: "player", url: func(f fixture) string { return "/coaching/personal/" + f.playerContract.String() },
			count: true, read: func(f fixture) string { return "/v1/coaching/contracts/" + f.playerContract.String() }},
		{name: "player /coaching/personal/{as coach}", role: "player", url: func(f fixture) string { return "/coaching/personal/" + f.coachContract.String() }},
		{name: "player /coaching/personal/{missing}", role: "player", url: s("/coaching/personal/" + missing)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newBadgeHarness(t)
			f := fixture{me: b.userID, other: uuid.New()}
			seedCoachStatus(t, f.me, "approved")
			seedCoachStatus(t, f.other, "approved")
			f.myCoachReview = circleReview(t, uuid.New(), f.me, "in_review")
			f.otherCoachReview = circleReview(t, uuid.New(), f.other, "in_review")
			f.heldCoachReview = circleReview(t, uuid.New(), f.me, "returned")
			actionSeed(t, `UPDATE review_requests SET health_hold_at=now() WHERE id=$1`, f.heldCoachReview)
			f.myRequest = circleReview(t, f.me, f.other, "returned")
			f.otherRequest = circleReview(t, uuid.New(), f.other, "returned")
			seedActionSupport(t, f.me, f.other, "requested")
			queryRowArgs(t, `SELECT id FROM support_consults WHERE athlete_id=$1`, []any{f.me}, &f.myConsult)
			seedActionContract(t, uuid.New(), f.me, "active")
			queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE coach_id=$1`, []any{f.me}, &f.coachContract)
			seedActionContract(t, f.me, f.other, "active")
			queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1`, []any{f.me}, &f.playerContract)

			kind := c.kind
			if kind == "" {
				kind = "message"
			}
			url := ""
			if c.url != nil {
				url = c.url(f)
			}
			var rr *uuid.UUID
			if c.rr != nil {
				rr = c.rr(f)
			}
			id := circleNotice(t, f.me, kind, c.role, url, rr)
			want := int64(0)
			if c.count {
				want = 1
			}
			// 役割付きはベルに出ない（ベルの件数・未読数は0のまま）。バッジだけが変わる。
			expectCounts(t, b.h, b.tok, 0, 0, want)
			if n := b.announce(t, "お知らせ"); n != float64(want+1) {
				t.Fatalf("push unread_count %v, want %d", n, want+1)
			}
			if !c.count || c.read == nil {
				circleUnread(t, id, true)
				return
			}
			if rec := doJSON(t, b.h, http.MethodGet, c.read(f), b.tok, nil); rec.Code != http.StatusOK {
				t.Fatalf("open %s: %d %s", c.read(f), rec.Code, rec.Body.String())
			}
			circleUnread(t, id, false)
			_, _, badge := notificationCounts(t, b.h, b.tok)
			if badge != 1 { // 残るのはお知らせ1件（ベル）だけ。
				t.Fatalf("badge after open %d, want 1", badge)
			}
		})
	}
}
