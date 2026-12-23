package httpx

import (
	"os"
	"strings"
	"testing"
)

// US 同意の版は Web（lib/us-legal.ts の usLegalVersions）と一致させる。
func TestUSConsentVersionsMatchWeb(t *testing.T) {
	src, err := os.ReadFile("../../../web/lib/us-legal.ts")
	if err != nil {
		t.Fatal(err)
	}
	for document, version := range usConsentVersions() {
		if !strings.Contains(string(src), document+`: "`+version+`"`) {
			t.Fatalf("Web version differs for %s", document)
		}
	}
}

func TestCoachTermsVersionMatchesWeb(t *testing.T) {
	src, err := os.ReadFile("../../../web/lib/coach-terms.ts")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `export const coachTermsVersion = "`+coachTermsVersion+`"`) {
		t.Fatalf("Web coach terms version differs from %s", coachTermsVersion)
	}
}
