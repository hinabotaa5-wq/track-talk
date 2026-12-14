package httpx

import (
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/salestax"
	"github.com/hinata/track-talk/apps/api/internal/taxcalendar"
)

func TestValidateTaxObligationEINFaxOnly(t *testing.T) {
	due := time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)
	if err := validateTaxObligation("ein-1", "ein_application", "US", "state_portal", due, false); err == nil {
		t.Fatal("EIN non-fax route accepted")
	}
	if err := validateTaxObligation("ein-1", "ein_application", "US", "fax", due, false); err != nil {
		t.Fatalf("EIN fax rejected: %v", err)
	}
}

func TestTaxDeadlineNotificationKeySharedWithA19(t *testing.T) {
	due := time.Date(2027, 4, 20, 0, 0, 0, 0, time.UTC)
	filing := salestax.FilingObligation{
		State: "PA", PeriodEnd: time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC),
		DueDate: due,
	}
	sourceKey := salesTaxFilingSourceKey(filing)
	if sourceKey != "sales_tax_filing:PA:2027-03-31:2027-04-20" {
		t.Fatalf("source key %q", sourceKey)
	}
	row := db.TaxObligation{
		SourceKey: sourceKey, Kind: "sales_tax_filing",
		Jurisdiction: "PA", DueDate: due,
	}
	// Identical to A19's notification key: no double notification.
	if got := taxDeadlineNotificationKey(row); got != sourceKey {
		t.Fatalf("key %q", got)
	}
	row.Kind = "withholding_deposit"
	if got := taxDeadlineNotificationKey(row); got != "tax_obligation:"+sourceKey {
		t.Fatalf("key %q", got)
	}
}

func TestAssessPaymentFailClosed(t *testing.T) {
	// Unconfirmed tax status or work country never allows payment.
	for _, profile := range []taxcalendar.CoachTaxProfile{
		{TaxStatus: taxcalendar.TaxStatusUnconfirmed, WorkCountry: "US"},
		{TaxStatus: taxcalendar.TaxStatusForeign, WorkCountry: ""},
		{TaxStatus: taxcalendar.TaxStatusForeign, WorkCountry: "US"},
	} {
		if decision := taxcalendar.AssessPayment(profile); decision.Allowed {
			t.Fatalf("allowed %+v", profile)
		}
	}
	decision := taxcalendar.AssessPayment(taxcalendar.CoachTaxProfile{
		TaxStatus: taxcalendar.TaxStatusForeign, WorkCountry: "US",
		WithholdingSetupDone: true,
	})
	if !decision.Allowed || !decision.RequiresWithholding ||
		decision.WithholdingRatePct != 30 || !decision.RequiresForm1042 {
		t.Fatalf("decision %+v", decision)
	}
}

func TestCoachTaxProfileFromMatrixFailClosed(t *testing.T) {
	missing := coachTaxProfileFromMatrix("coach-1", nil)
	if missing.TaxStatus != taxcalendar.TaxStatusUnconfirmed ||
		taxcalendar.AssessPayment(missing).Allowed {
		t.Fatalf("missing matrix allowed: %+v", missing)
	}
	row := &db.CoachMatrixRecord{
		TaxStatus: "foreign", WorkCountry: "US", WithholdingSetupDone: true,
	}
	profile := coachTaxProfileFromMatrix("coach-1", row)
	decision := taxcalendar.AssessPayment(profile)
	if !decision.Allowed || decision.WithholdingRatePct != 30 {
		t.Fatalf("matrix profile decision %+v", decision)
	}
}
