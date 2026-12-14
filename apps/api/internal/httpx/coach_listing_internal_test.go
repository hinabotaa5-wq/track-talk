package httpx

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

func listingRow(id uuid.UUID, approved time.Time, onDuty bool, limit *int32, active int32) db.ListCoachListingCandidatesRow {
	return db.ListCoachListingCandidatesRow{
		ProfileID: id, ReviewedAt: &approved, OnDuty: onDuty,
		CapacityLimit: limit, StandardPriceSet: true, ActiveSingles: active,
	}
}

func TestOrderCoachListingJPAndUS(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limit := int32(2)
	rows := []db.ListCoachListingCandidatesRow{
		listingRow(a, base, true, &limit, 2), // 容量満杯
		listingRow(b, base.Add(time.Hour), true, nil, 99),
		listingRow(c, base.Add(2*time.Hour), false, nil, 0), // 受付停止
	}
	jp := orderCoachListing(rows, "JP", base)
	if len(jp) != 3 || jp[0].CoachID != a || jp[1].CoachID != b || jp[2].CoachID != c {
		t.Fatalf("JP order changed: %+v", jp)
	}
	if !jp[0].Entry.CapacityFull || jp[0].Entry.StandardPurchasable {
		t.Fatalf("capacity full coach must not be standard-purchasable: %+v", jp[0].Entry)
	}
	if jp[1].Entry.CapacityFull {
		t.Fatalf("unconfigured limit must never fill: %+v", jp[1].Entry)
	}
	// US: 資格ある2名 (a,b) が日次回転し、受付停止の c は末尾に残る。
	day1 := orderCoachListing(rows, "US", coachListingRotationEpoch)
	day2 := orderCoachListing(rows, "US", coachListingRotationEpoch.Add(24*time.Hour))
	if day1[2].CoachID != c || day2[2].CoachID != c {
		t.Fatalf("unqualified coach must stay last: %v %v", day1, day2)
	}
	if day1[0].CoachID == day2[0].CoachID {
		t.Fatalf("US order must rotate daily: %v %v", day1[0].CoachID, day2[0].CoachID)
	}
}

func TestJSTSnapshotDate(t *testing.T) {
	// JST 2026-12-14 00:30 = UTC 2026-12-13 15:30。
	got := jstSnapshotDate(time.Date(2026, 12, 13, 15, 30, 0, 0, time.UTC))
	want := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("jstSnapshotDate = %v, want %v", got, want)
	}
}

func TestCoachListingSnapshotIdempotent(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, `TRUNCATE coach_listing_snapshots`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	first, err := s.ensureCoachListingSnapshots(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.ensureCoachListingSnapshots(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if second != 0 {
		t.Fatalf("second snapshot run wrote %d rows, want 0 (first=%d)", second, first)
	}
}
