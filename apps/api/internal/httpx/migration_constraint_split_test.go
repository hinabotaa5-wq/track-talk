package httpx_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// 監査 C-01: 既存表への制約追加は NOT VALID で追加する migration と
// VALIDATE CONSTRAINT で検証する migration に分ける決まり（docs/cloud-run-deploy.md、
// 本体 #1468）が、000229・000231・000234 で再発していた。適用済み migration は
// 書き換えないため、000235 以降の up だけを機械的に検査して再発を止める。
// 同じファイルで新しく作る表への制約は対象外。
func TestMigrationConstraintSplitRule(t *testing.T) {
	files, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	alterAdd := regexp.MustCompile(`(?is)ALTER\s+TABLE\s+(?:ONLY\s+)?"?([a-z0-9_."]+)"?\s+[^;]*?ADD\s+CONSTRAINT`)
	createTable := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?([a-z0-9_."]+)"?`)
	for _, file := range files {
		base := filepath.Base(file)
		num, err := strconv.Atoi(base[:6])
		if err != nil || num <= 234 {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sql := string(raw)
		created := map[string]bool{}
		for _, m := range createTable.FindAllStringSubmatch(sql, -1) {
			created[strings.Trim(m[1], `"`)] = true
		}
		if strings.Contains(strings.ToUpper(sql), "VALIDATE CONSTRAINT") && alterAdd.MatchString(sql) {
			t.Errorf("%s: 制約の追加と VALIDATE が同じファイルにある。別の migration に分けること", base)
		}
		for _, stmt := range strings.Split(sql, ";") {
			m := alterAdd.FindStringSubmatch(stmt)
			if m == nil {
				continue
			}
			if created[strings.Trim(m[1], `"`)] {
				continue
			}
			if !strings.Contains(strings.ToUpper(stmt), "NOT VALID") {
				t.Errorf("%s: 既存表 %s への ADD CONSTRAINT に NOT VALID がない。追加と検証を分けること", base, m[1])
			}
		}
	}
}
