package taxcalendar

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// 税務期限・預託・登録経路がカレンダーで管理されること。
func TestCalendarManagesDeadlinesDepositsAndRoutes(t *testing.T) {
	cal := NewCalendar()
	obligations := []Obligation{
		{ID: "sd-register", Kind: ObligationSalesTaxRegistration,
			Jurisdiction: "SD", DueDate: date(2027, 1, 10), Route: RouteStatePortal},
		{ID: "ky-filing", Kind: ObligationSalesTaxFiling,
			Jurisdiction: "KY", DueDate: date(2027, 1, 20), Route: RouteStatePortal},
		{ID: "deposit", Kind: ObligationWithholdingDeposit,
			Jurisdiction: "US", DueDate: date(2027, 1, 15),
			Route: RouteBankDeposit, DepositRequired: true},
		{ID: "form1042", Kind: ObligationForm1042Filing,
			Jurisdiction: "US", DueDate: date(2027, 3, 15), Route: RouteTaxAccountant},
		{ID: "ein", Kind: ObligationEINApplication,
			Jurisdiction: "US", DueDate: date(2027, 1, 5), Route: RouteFax},
	}
	for _, o := range obligations {
		if err := cal.Add(o); err != nil {
			t.Fatalf("Add(%s): %v", o.ID, err)
		}
	}
	// EIN は fax 以外の経路を受け付けない（電話申請は運営者拒否済み）。
	if err := cal.Add(Obligation{ID: "ein-phone", Kind: ObligationEINApplication,
		Jurisdiction: "US", DueDate: date(2027, 1, 5), Route: RouteInternalReview}); err == nil {
		t.Fatal("EIN application with non-fax route must be rejected")
	}
	upcoming := cal.Upcoming(date(2027, 1, 1), 31)
	if len(upcoming) != 4 {
		t.Fatalf("upcoming within January = %d, want 4", len(upcoming))
	}
	if upcoming[0].ID != "ein" || upcoming[3].ID != "ky-filing" {
		t.Fatalf("upcoming not sorted by due date: %+v", upcoming)
	}
	foundDeposit := false
	for _, o := range upcoming {
		if o.ID == "deposit" && o.DepositRequired && o.Route == RouteBankDeposit {
			foundDeposit = true
		}
	}
	if !foundDeposit {
		t.Fatal("deposit obligation with route must be managed in calendar")
	}
	if err := cal.Complete("ein", date(2027, 1, 4)); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if overdue := cal.Overdue(date(2027, 1, 12)); len(overdue) != 1 ||
		overdue[0].ID != "sd-register" {
		t.Fatalf("overdue = %+v, want only sd-register", overdue)
	}
}

// 暦年支払額がコーチ別に集計されること。
func TestCalendarYearTotalsByCoach(t *testing.T) {
	var ledger Ledger
	payments := []Payment{
		{CoachID: "glenn", PaidAt: date(2027, 2, 15), AmountCents: 3500, Currency: "USD"},
		{CoachID: "glenn", PaidAt: date(2027, 3, 15), AmountCents: 3500, Currency: "USD"},
		{CoachID: "glenn", PaidAt: date(2026, 12, 15), AmountCents: 3500, Currency: "USD"},
		{CoachID: "nigel", PaidAt: date(2027, 2, 15), AmountCents: 1400, Currency: "USD"},
		{CoachID: "matsuo", PaidAt: date(2027, 2, 15), AmountCents: 700, Currency: "JPY"},
	}
	for _, p := range payments {
		if err := ledger.Record(p); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	if got := ledger.CoachTotal("glenn", 2027, "USD"); got != 7000 {
		t.Fatalf("glenn 2027 total = %d, want 7000", got)
	}
	if got := ledger.CoachTotal("glenn", 2026, "USD"); got != 3500 {
		t.Fatalf("glenn 2026 total = %d, want 3500", got)
	}
	if got := ledger.CoachTotal("nigel", 2027, "USD"); got != 1400 {
		t.Fatalf("nigel 2027 total = %d, want 1400", got)
	}
	if got := ledger.CoachTotal("matsuo", 2027, "JPY"); got != 700 {
		t.Fatalf("matsuo 2027 total = %d, want 700", got)
	}
}

// 1099発行の仕組みが作られていないこと。
func TestNoForm1099Mechanism(t *testing.T) {
	if Form1099MechanismEnabled {
		t.Fatal("1099 mechanism must not be built")
	}
	required, basis := Form1099Required()
	if required {
		t.Fatal("Form 1099-NEC must not be required under the current form")
	}
	if basis == "" {
		t.Fatal("1099 basis must be recorded")
	}
	// 管理画面に出す根拠なので、関数名や内部向けの英文を含めない。
	if strings.Contains(basis, "RejudgmentTriggers") || strings.Contains(basis, "()") || regexp.MustCompile(`[A-Za-z]{3,}`).MatchString(basis) {
		t.Fatalf("1099 basis must be operator-facing Japanese without internal names: %q", basis)
	}
	if len(RejudgmentTriggers()) == 0 {
		t.Fatal("rejudgment triggers must be defined")
	}
	// ECI／PE と1099の根拠記録は分離して保持される。
	var records BasisRecords
	if err := records.Record(BasisRecord{Kind: BasisECIPE,
		Statement: "no PE under current form", RecordedAt: date(2026, 12, 13)}); err != nil {
		t.Fatalf("Record eci_pe: %v", err)
	}
	if err := records.Record(BasisRecord{Kind: BasisForm1099,
		Statement: basis, RecordedAt: date(2026, 12, 13)}); err != nil {
		t.Fatalf("Record form_1099: %v", err)
	}
	if len(records.ByKind(BasisECIPE)) != 1 || len(records.ByKind(BasisForm1099)) != 1 {
		t.Fatal("basis records must be kept separately by kind")
	}
}

// 外国人×米国役務の場合に源泉・1042判定が支払い前に発動すること。
func TestForeignUSServicesWithholdingBeforePayment(t *testing.T) {
	// 外国人×米国役務、体制未構築：支払い不可、判定が発動する。
	d := AssessPayment(CoachTaxProfile{CoachID: "glenn",
		TaxStatus: TaxStatusForeign, WorkCountry: "US"})
	if d.Allowed {
		t.Fatal("payment must not be allowed before withholding setup")
	}
	if !d.RequiresWithholding || d.WithholdingRatePct != 30 ||
		!d.RequiresForm1042 || !d.RequiresEIN || !d.RequiresDepositRoute {
		t.Fatalf("withholding/1042 judgment must trigger: %+v", d)
	}
	// 体制構築済みなら支払い可（源泉・1042は引き続き必要）。
	d = AssessPayment(CoachTaxProfile{CoachID: "glenn",
		TaxStatus: TaxStatusForeign, WorkCountry: "US",
		WithholdingSetupDone: true})
	if !d.Allowed || !d.RequiresWithholding || !d.RequiresForm1042 {
		t.Fatalf("payment after setup must be allowed with withholding: %+v", d)
	}
	// 税務身分未確認は支払い不可。
	d = AssessPayment(CoachTaxProfile{CoachID: "glenn", WorkCountry: "US"})
	if d.Allowed {
		t.Fatal("unconfirmed tax status must not be paid")
	}
	// 米国人は1042対象外で支払い可。
	d = AssessPayment(CoachTaxProfile{CoachID: "cravon",
		TaxStatus: TaxStatusUSPerson, WorkCountry: "US"})
	if !d.Allowed || d.RequiresWithholding || d.RequiresForm1042 {
		t.Fatalf("US person must be payable without 1042: %+v", d)
	}
	// 外国人でも米国外役務は源泉・1042判定の対象外。
	d = AssessPayment(CoachTaxProfile{CoachID: "elliot",
		TaxStatus: TaxStatusForeign, WorkCountry: "GB"})
	if !d.Allowed || d.RequiresWithholding || d.RequiresForm1042 {
		t.Fatalf("foreign non-US services must be payable without 1042: %+v", d)
	}
}

// 日本の消費税の非居住者証拠が7年保持されること。
func TestNonresidentEvidenceRetainedSevenYears(t *testing.T) {
	evidence := NonresidentEvidence{
		OrderID:                 "order-1",
		HasBuyerName:            true,
		HasUSAddress:            true,
		HasResidenceDeclaration: true,
		HasStripeBillingAddress: true,
		HasCardIssuingCountry:   true,
		HasPurchaseIPHistory:    true,
		HasTermsAudienceNotice:  true,
		TaxablePeriodEnd:        date(2027, 12, 31),
	}
	if !evidence.Complete() {
		t.Fatal("evidence set must be complete")
	}
	// 課税期間終了（2027-12-31）後2か月経過日（2028-02-29）から7年。
	want := date(2035, 2, 28)
	if got := evidence.RetentionUntil(); !got.Equal(want) {
		t.Fatalf("retention until = %s, want %s", got, want)
	}
	if evidence.CanDelete(date(2035, 2, 27)) {
		t.Fatal("evidence must not be deletable before retention expires")
	}
	if !evidence.CanDelete(date(2035, 3, 1)) {
		t.Fatal("evidence must be deletable after retention expires")
	}
	// 証拠が欠けている場合は保持期限を過ぎても削除しない。
	incomplete := evidence
	incomplete.HasPurchaseIPHistory = false
	if incomplete.Complete() || incomplete.CanDelete(date(2040, 1, 1)) {
		t.Fatal("incomplete evidence must not be deletable")
	}
}

// ドル建て記録とプレミアム前受金の認識（確定決定の追加確認）。
func TestOrderRecordAndPremiumDeferred(t *testing.T) {
	record := OrderTaxRecord{
		OrderID: "order-1", PaidAt: date(2027, 1, 10),
		DeliveredAt: date(2027, 1, 12), AmountUSDCents: 6500,
		DiscountUSDCents: 650, FeeUSDCents: 220, ReceivedJPY: 9360,
		TTMRate: 160.0, TTMDate: date(2027, 1, 12), Reconciled: true,
	}
	if err := record.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	record.TTMRate = 0
	if err := record.Validate(); err == nil {
		t.Fatal("record without recognition-date TTM must be invalid")
	}
	premium := PremiumDeferred{TotalJPY: 60000, Sessions: 6, Delivered: 2}
	if got := premium.RecognizedJPY(); got != 20000 {
		t.Fatalf("recognized = %d, want 20000", got)
	}
	if got := premium.DeferredJPY(); got != 40000 {
		t.Fatalf("deferred = %d, want 40000", got)
	}
	premium.RefundedJPY = 6000
	premium.RefundObligationExtinguished = true
	if got := premium.RecognizedJPY(); got != 54000 {
		t.Fatalf("recognized after expiry = %d, want 54000", got)
	}
	if got := premium.DeferredJPY(); got != 0 {
		t.Fatalf("deferred after expiry = %d, want 0", got)
	}
}
