package httpx_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 旧形式の相談の訳（consultation_translations、000182）は 000230 で項目行へ移行済みで、
// 現行コードには書込・読取経路が無い。消す経路（相談本文のパージ）だけが参照してよい。
func TestLegacyConsultationTranslationsOnlyPurgeReferences(t *testing.T) {
	var hits []string
	// apps/api 全体（queries・internal・cmd）。migrations は履歴なので対象外。
	{
		root := "../.."
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				if info.Name() == "migrations" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, "_test.go") {
				return nil
			}
			if !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".sql") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(b), "\n") {
				code := strings.TrimSpace(line)
				if strings.HasPrefix(code, "--") || strings.HasPrefix(code, "//") || !strings.Contains(code, "consultation_translations") {
					continue
				}
				if !strings.Contains(code, "DELETE FROM consultation_translations") {
					hits = append(hits, path+":"+strconv.Itoa(i+1)+": "+code)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(hits) > 0 {
		t.Fatalf("consultation_translations の削除以外の参照:\n%s", strings.Join(hits, "\n"))
	}
}

func seedLegacyConsultationTranslation(t *testing.T, id string) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO consultation_translations(consultation_id,question_en,question_source_hash,answer_ja,answer_source_hash)
		VALUES($1,'LEGACY question','h','LEGACY answer','h')`, id)
}

func legacyConsultationTranslationCount(t *testing.T, id string) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM consultation_translations WHERE consultation_id=$1`, []any{id}, &n)
	return n
}

// 相談本文のパージで旧形式の訳も消え、期限前の相談の旧形式の訳は残る。
// デプロイ前に本文が消された相談（purged_at あり）に残る旧形式の訳も定期処理で回収する。
func TestPurgeConsultationsPurgesLegacyTranslations(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	textRetentionTransition(t, "31 days")
	draftIn := func() string {
		owner, _, root := endedCashRoom(t, h)
		return consultationDraft(t, h, owner, "/v1/coaching/contracts/"+root+"/consultations", uuid.NewString(), "旧形式の訳の保持確認").ID
	}
	expired := draftIn()
	execSQLArgs(t, `UPDATE coaching_consultations SET expires_at=now()-interval '1 hour' WHERE id=$1`, expired)
	seedLegacyConsultationTranslation(t, expired)
	seedWithdrawalTranslation(t, "consultation", expired)

	live := draftIn()
	execSQLArgs(t, `UPDATE coaching_consultations SET expires_at=now()+interval '1 day' WHERE id=$1`, live)
	seedLegacyConsultationTranslation(t, live)
	seedWithdrawalTranslation(t, "consultation", live)

	alreadyPurged := draftIn()
	execSQLArgs(t, `UPDATE coaching_consultations SET question='',purged_at=now()-interval '30 days',status='cancelled' WHERE id=$1`, alreadyPurged)
	seedLegacyConsultationTranslation(t, alreadyPurged)

	if r := tick(t, h, "tick-secret"); r.Code != http.StatusOK {
		t.Fatal(r.Body.String())
	}
	var purgedAt *string
	queryRowArgs(t, `SELECT purged_at::text FROM coaching_consultations WHERE id=$1`, []any{expired}, &purgedAt)
	if purgedAt == nil {
		t.Fatal("expired draft not purged")
	}
	if n := legacyConsultationTranslationCount(t, expired); n != 0 {
		t.Fatalf("expired legacy rows %d", n)
	}
	checkWithdrawalTranslation(t, "consultation", expired, 0)
	if n := legacyConsultationTranslationCount(t, alreadyPurged); n != 0 {
		t.Fatalf("already purged legacy rows %d", n)
	}
	if n := legacyConsultationTranslationCount(t, live); n != 1 {
		t.Fatalf("live legacy rows %d, want 1", n)
	}
	checkWithdrawalTranslation(t, "consultation", live, 1)
}
