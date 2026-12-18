package httpx_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/migrate"
)

// assertPaymentCountsDerivesMigration は payment-counts の想定版が migrations の最大番号から
// ビルド時に導かれる形のままであることを確かめる（本体 #1977 フェーズ2）。
// 以前は counts.py の EXPECTED_MIGRATION = N を migration 追加のたびに手で上げていた。
func assertPaymentCountsDerivesMigration(t *testing.T) {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..")
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if _, err := migrate.ExpectedVersion(); err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^EXPECTED_MIGRATION\s*=\s*[0-9]`).MatchString(read("deploy/cloud-run/payment-counts/counts.py")) {
		t.Fatal("deploy/cloud-run/payment-counts/counts.py に版数を直書きしないでください（Dockerfile の --build-arg EXPECTED_MIGRATION で渡す）")
	}
	if !strings.Contains(read("deploy/cloud-run/payment-counts/Dockerfile"), "ARG EXPECTED_MIGRATION") {
		t.Fatal("payment-counts の Dockerfile が EXPECTED_MIGRATION を build-arg で受け取っていない")
	}
	if !strings.Contains(read(".github/workflows/payment-counts.yml"), "scripts/latest-migration.sh") {
		t.Fatal("payment-counts.yml が想定版を scripts/latest-migration.sh から導いていない")
	}
}
