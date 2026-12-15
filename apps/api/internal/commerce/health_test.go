package commerce

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var healthBase = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

func operatorRecord(at time.Time) Record {
	return Record{ID: "rec-1", IdempotencyKey: "k-1", ReasonCode: "health_review",
		ActorKind: ActorOperator, ActorID: "operator", At: at}
}

// Test item 1: quarantine blocks coach, translation and analytics; the
// 48-hour clock starts only at release; analytics never receives material.
func TestQuarantineBlocksSharing(t *testing.T) {
	sub, err := NewSubmission("s1", "o1", "u1", healthBase, ScanHealthText("スタートの姿勢を見てください"))
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []ShareTarget{ShareCoach, ShareTranslation, ShareAnalytics} {
		if sub.CanShareTo(target) {
			t.Fatalf("quarantined submission shared to %s", target)
		}
	}
	if !sub.AnswerClockStart().IsZero() {
		t.Fatal("48h clock started before release")
	}
	released, err := sub.ApplyReview(ReleaseMasked, operatorRecord(healthBase.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if !released.CanShareTo(ShareCoach) || !released.CanShareTo(ShareTranslation) {
		t.Fatal("released submission not shareable to coach/translation")
	}
	if released.CanShareTo(ShareAnalytics) {
		t.Fatal("analytics received coaching material")
	}
	if !released.AnswerClockStart().Equal(healthBase.Add(time.Hour)) {
		t.Fatal("48h clock start is not the release time")
	}
	// A filter verdict is not a decision: non-operator actors cannot release.
	if _, err := sub.ApplyReview(ReleaseMasked, Record{
		ID: "r", IdempotencyKey: "k", ReasonCode: "x",
		ActorKind: ActorSystem, ActorID: "filter", At: healthBase,
	}); err == nil {
		t.Fatal("system/filter actor released quarantine")
	}
}

// Test item 2: 24-hour confirmation deadline; exactly at it is within,
// past it is an automatic-refund target.
func TestReviewDeadlineAutoRefund(t *testing.T) {
	sub, _ := NewSubmission("s1", "o1", "u1", healthBase, ScanHealthText("フォーム相談"))
	if sub.AutoRefundDue(healthBase.Add(ReviewDeadline)) {
		t.Fatal("exactly at 24h treated as expired")
	}
	if !sub.AutoRefundDue(healthBase.Add(ReviewDeadline + time.Second)) {
		t.Fatal("past 24h not an automatic-refund target")
	}
	released, _ := sub.ApplyReview(ReleaseAsIs, operatorRecord(healthBase.Add(time.Hour)))
	if released.AutoRefundDue(healthBase.Add(48 * time.Hour)) {
		t.Fatal("released submission became refund target")
	}
}

type fakeTranslator struct {
	inputs   []string
	failures int
}

func (f *fakeTranslator) Translate(masked, from, to string) (string, error) {
	f.inputs = append(f.inputs, masked)
	if f.failures > 0 {
		f.failures--
		return "", errors.New("upstream unavailable")
	}
	return "translated: " + masked, nil
}

// Test item 3: masking happens before translation; the translator never
// sees the original health terms, in either language.
func TestMaskingBeforeTranslation(t *testing.T) {
	tr := &fakeTranslator{}
	out, err := TranslateMasked(tr, "膝の痛みと骨折の診断について、スタートを見て", "ja", "en", healthBase)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.inputs) != 1 {
		t.Fatalf("translator calls = %d", len(tr.inputs))
	}
	for _, term := range []string{"痛み", "骨折", "診断"} {
		if strings.Contains(tr.inputs[0], term) {
			t.Fatalf("unmasked term %q reached translator: %q", term, tr.inputs[0])
		}
	}
	if !strings.Contains(tr.inputs[0], MaskPlaceholder) || !out.Masked {
		t.Fatal("masked placeholder missing")
	}
	scan := ScanHealthText("I was diagnosed and take medication, my knee pain")
	if scan.Level != FilterRed || scan.RedCount != 2 || scan.YellowHits != 1 {
		t.Fatalf("scan = %+v", scan)
	}
	if got := ScanHealthText("スタートの前傾を直したい"); got.Level != FilterClear {
		t.Fatalf("clear text flagged: %+v", got)
	}
	if got := ScanHealthText("少し sore です"); got.Level != FilterYellow {
		t.Fatalf("yellow text = %+v", got)
	}
}

// Test item 4: 3 failed attempts fall back to the masked original with a
// notification, and the original-display time counts as provided.
func TestTranslationFallbackAfterThreeAttempts(t *testing.T) {
	tr := &fakeTranslator{failures: 99}
	out, err := TranslateMasked(tr, "スタートを見て", "ja", "en", healthBase)
	if err != nil {
		t.Fatal(err)
	}
	if out.Attempts != 3 || len(tr.inputs) != 3 {
		t.Fatalf("attempts = %d calls = %d", out.Attempts, len(tr.inputs))
	}
	if !out.Fallback || !out.Notify {
		t.Fatal("fallback/notification flags missing")
	}
	if !out.ProvidedAt.Equal(healthBase) {
		t.Fatal("provided time is not original-display time")
	}
	// Success on the third attempt is not a fallback.
	tr2 := &fakeTranslator{failures: 2}
	out2, _ := TranslateMasked(tr2, "スタートを見て", "ja", "en", healthBase)
	if out2.Fallback || out2.Attempts != 3 {
		t.Fatalf("third-attempt success = %+v", out2)
	}
}

// Test item 5: unit annotation in both directions.
func TestUnitAnnotationBothDirections(t *testing.T) {
	ja := AnnotateUnits("10 yd and 180 lb at 20 mph", "ja")
	for _, want := range []string{"10 yd（約9.1m）", "180 lb（約81.6kg）", "20 mph（約32.2km/h）"} {
		if !strings.Contains(ja, want) {
			t.Fatalf("ja annotation missing %q in %q", want, ja)
		}
	}
	en := AnnotateUnits("100 m in 10 cm steps, 70 kg, 36 km/h", "en")
	for _, want := range []string{"100 m (approx. 109.4 yd)", "70 kg (approx. 154.3 lb)", "36 km/h (approx. 22.4 mph)"} {
		if !strings.Contains(en, want) {
			t.Fatalf("en annotation missing %q in %q", want, en)
		}
	}
	if got := AnnotateUnits("no measurements here", "en"); got != "no measurements here" {
		t.Fatalf("plain text changed: %q", got)
	}
}

// Test item 6: deletion propagates to coach, vendors and backup, is
// recorded per target, and lawful retention is separated with reason/period.
func TestDeletionPropagation(t *testing.T) {
	plan, err := NewDeletionPlan("order-1", "coach-1",
		[]string{"translation-vendor", "storage-vendor"}, "backup-2026-12", healthBase)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Complete() == nil {
		t.Fatal("plan complete before any confirmation")
	}
	at := healthBase.Add(time.Hour)
	for _, c := range []struct {
		target DeletionTarget
		ref    string
	}{
		{DeleteOperator, "operator"},
		{DeleteCoach, "coach-1"},
		{DeleteVendor, "translation-vendor"},
		{DeleteVendor, "storage-vendor"},
	} {
		if err := plan.Confirm(c.target, c.ref, at); err != nil {
			t.Fatal(err)
		}
	}
	if plan.Complete() == nil {
		t.Fatal("plan complete before backup confirmation")
	}
	if err := plan.Confirm(DeleteBackup, "backup-2026-12", at); err != nil {
		t.Fatal(err)
	}
	if err := plan.Complete(); err != nil {
		t.Fatalf("plan not complete: %v", err)
	}
	if err := plan.Confirm(DeleteCoach, "unknown-coach", at); err == nil {
		t.Fatal("unknown target confirmed")
	}
	// Lawful retention completes a step only with reason and period.
	plan2, _ := NewDeletionPlan("order-2", "coach-1", []string{"v"}, "b", healthBase)
	if err := plan2.RetainLawfully(DeleteBackup, "b", "", healthBase); err == nil {
		t.Fatal("retention without reason accepted")
	}
	if err := plan2.RetainLawfully(DeleteBackup, "b", "tax records", healthBase.AddDate(7, 0, 0)); err != nil {
		t.Fatal(err)
	}
}

// Separate consent: collection and sharing are distinct, one-year validity.
func TestSeparateConsentAndExpiry(t *testing.T) {
	collectionOnly := HealthConsent{CollectionGranted: true, GrantedAt: healthBase, Version: "v1"}
	if !collectionOnly.CanCollect(healthBase) || collectionOnly.CanShare(healthBase) {
		t.Fatal("collection-only consent allowed sharing")
	}
	both := HealthConsent{CollectionGranted: true, SharingGranted: true, GrantedAt: healthBase, Version: "v1"}
	if !both.CanShare(healthBase.Add(ConsentValidity)) {
		t.Fatal("consent expired exactly at one year")
	}
	expired := healthBase.Add(ConsentValidity + time.Second)
	if both.CanShare(expired) || !both.NeedsReacquisition(expired) {
		t.Fatal("expired consent still usable")
	}
	// Coach payload requires release plus sharing consent, masked text only.
	sub, _ := NewSubmission("s1", "o1", "u1", healthBase, ScanHealthText("痛みがあります"))
	if _, err := BuildCoachShare(sub, both, healthBase, CoachSharePayload{}); err == nil {
		t.Fatal("quarantined submission built coach payload")
	}
	released, _ := sub.ApplyReview(ReleaseMasked, operatorRecord(healthBase))
	payload, err := BuildCoachShare(released, both, healthBase, CoachSharePayload{DisplayName: "athlete"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload.MaskedText, "痛み") {
		t.Fatalf("coach payload unmasked: %q", payload.MaskedText)
	}
	if _, err := BuildCoachShare(released, collectionOnly, healthBase, CoachSharePayload{}); err == nil {
		t.Fatal("payload built without sharing consent")
	}
}

// Review queue: red before yellow before clear, oldest first in a level.
func TestReviewQueueOrder(t *testing.T) {
	mk := func(id, text string, at time.Time) Submission {
		s, _ := NewSubmission(id, "o", "u", at, ScanHealthText(text))
		return s
	}
	queue := ReviewQueue([]Submission{
		mk("clear", "フォーム相談", healthBase),
		mk("yellow", "痛み", healthBase),
		mk("red-late", "骨折", healthBase.Add(time.Hour)),
		mk("red-early", "診断", healthBase),
	})
	want := []string{"red-early", "red-late", "yellow", "clear"}
	for i, id := range want {
		if queue[i].ID != id {
			t.Fatalf("queue[%d] = %s, want %s", i, queue[i].ID, id)
		}
	}
}

// 「だけが」の「けが」を健康情報と誤検知しない（本体 #1876）。本物の「けが」は引き続き検知する。
func TestHealthMaskingDakeGaFalsePositive(t *testing.T) {
	if got := ScanHealthText("私だけが映っています"); got.Level != FilterClear || got.MaskedText != "私だけが映っています" {
		t.Fatalf("だけが false positive: %+v", got)
	}
	if got := ScanHealthText("けがをしました"); got.Level != FilterYellow || !strings.Contains(got.MaskedText, MaskPlaceholder) {
		t.Fatalf("real けが not detected: %+v", got)
	}
	if got := ScanHealthText("足首のけがが痛い"); got.Level != FilterYellow || got.YellowHits != 2 {
		t.Fatalf("けが+痛い = %+v", got)
	}
}
