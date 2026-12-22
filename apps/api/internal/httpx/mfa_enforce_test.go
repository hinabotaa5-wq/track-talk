package httpx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// DB が無いとき(nil)は、二段階認証を調べずに通す。
func TestMFAEnrollmentNilPool(t *testing.T) {
	var m *MFAEnrollment
	if ok, err := m.Enrolled(context.Background(), uuid.New()); ok || err != nil {
		t.Fatalf("nil %v %v", ok, err)
	}
	if ok, err := NewMFAEnrollment(nil).Enrolled(context.Background(), uuid.New()); ok || err != nil {
		t.Fatalf("nil pool %v %v", ok, err)
	}
}

// fakeMFA は、probe と照会の結果を差し替えた MFAEnrollment と、進められる時計を返す。
func fakeMFA(probeErr error, enrolled *bool) (*MFAEnrollment, *time.Time, *int, *int) {
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	probes, lookups := 0, 0
	m := &MFAEnrollment{
		cache: map[uuid.UUID]mfaEnrollEntry{},
		now:   func() time.Time { return now },
		probeFn: func(context.Context) error {
			probes++
			return probeErr
		},
		lookupFn: func(context.Context, uuid.UUID) (bool, error) {
			lookups++
			return *enrolled, nil
		},
	}
	return m, &now, &probes, &lookups
}

// M-5: 未設定(false)は覚えない。覚えている間に設定した人の aal1 を通してしまうため、毎回聞く。
func TestMFAEnrollmentDoesNotCacheFalse(t *testing.T) {
	enrolled := false
	m, _, _, lookups := fakeMFA(nil, &enrolled)
	id := uuid.New()
	if ok, err := m.Enrolled(context.Background(), id); ok || err != nil {
		t.Fatalf("first %v %v", ok, err)
	}
	// その間に設定したら、次の呼び出しですぐ true になる。
	enrolled = true
	if ok, err := m.Enrolled(context.Background(), id); !ok || err != nil {
		t.Fatalf("after enroll %v %v", ok, err)
	}
	if *lookups != 2 {
		t.Fatalf("lookups %d want 2", *lookups)
	}
}

// M-5: 設定済み(true)は短い間だけ覚え、期限が来たら聞き直す（解除を長く引きずらない）。
func TestMFAEnrollmentCachesTrueBriefly(t *testing.T) {
	enrolled := true
	m, now, _, lookups := fakeMFA(nil, &enrolled)
	id := uuid.New()
	for range 3 {
		if ok, err := m.Enrolled(context.Background(), id); !ok || err != nil {
			t.Fatalf("enrolled %v %v", ok, err)
		}
	}
	if *lookups != 1 {
		t.Fatalf("lookups %d want 1 (cached)", *lookups)
	}
	// 解除して期限が過ぎたら、古い true で止め続けない。
	enrolled = false
	*now = now.Add(mfaEnrollTTL + time.Second)
	if ok, err := m.Enrolled(context.Background(), id); ok || err != nil {
		t.Fatalf("after unenroll %v %v", ok, err)
	}
	if *lookups != 2 {
		t.Fatalf("lookups %d want 2", *lookups)
	}
}

// M-6: probe で読めなくても止めるのは期限の間だけで、期限が来たら確かめ直して強制が戻る。
func TestMFAEnrollmentReprobesAfterDisableExpires(t *testing.T) {
	enrolled := true
	m, now, probes, _ := fakeMFA(&pgconn.PgError{Code: "42501"}, &enrolled)
	id := uuid.New()
	if ok, err := m.Enrolled(context.Background(), id); ok || err != nil {
		t.Fatalf("disabled %v %v", ok, err)
	}
	// 期限の間は probe し直さない。
	*now = now.Add(mfaProbeRetryAfter - time.Second)
	if ok, err := m.Enrolled(context.Background(), id); ok || err != nil {
		t.Fatalf("still disabled %v %v", ok, err)
	}
	if *probes != 1 {
		t.Fatalf("probes %d want 1", *probes)
	}
	// 権限を直して期限が過ぎたら、再起動しなくても判定に戻る。
	m.probeFn = func(context.Context) error { *probes++; return nil }
	*now = now.Add(2 * time.Second)
	if ok, err := m.Enrolled(context.Background(), id); !ok || err != nil {
		t.Fatalf("re-enabled %v %v", ok, err)
	}
	if *probes != 2 {
		t.Fatalf("probes %d want 2", *probes)
	}
}

// M-6: 期限が来てもまだ読めなければ、また期限を置いて止め、照会はしない。
func TestMFAEnrollmentReprobeStillUnreadable(t *testing.T) {
	enrolled := true
	m, now, probes, lookups := fakeMFA(&pgconn.PgError{Code: "42P01"}, &enrolled)
	id := uuid.New()
	if ok, err := m.Enrolled(context.Background(), id); ok || err != nil {
		t.Fatalf("disabled %v %v", ok, err)
	}
	*now = now.Add(mfaProbeRetryAfter + time.Second)
	if ok, err := m.Enrolled(context.Background(), id); ok || err != nil {
		t.Fatalf("still disabled %v %v", ok, err)
	}
	if *probes != 2 || *lookups != 0 {
		t.Fatalf("probes %d lookups %d want 2/0", *probes, *lookups)
	}
}

// probe の一時的な失敗は期限を置かず、次の呼び出しで確かめ直す（従来どおり）。
func TestMFAEnrollmentProbeTransientErrorRetriesNextCall(t *testing.T) {
	enrolled := true
	m, _, probes, _ := fakeMFA(errors.New("connection refused"), &enrolled)
	id := uuid.New()
	if _, err := m.Enrolled(context.Background(), id); err == nil {
		t.Fatal("want error")
	}
	m.probeFn = func(context.Context) error { *probes++; return nil }
	if ok, err := m.Enrolled(context.Background(), id); !ok || err != nil {
		t.Fatalf("retry %v %v", ok, err)
	}
	if *probes != 2 {
		t.Fatalf("probes %d want 2", *probes)
	}
}
