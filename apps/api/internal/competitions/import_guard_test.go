package competitions

import (
	"strings"
	"testing"
)

func TestCheckImportCount(t *testing.T) {
	rule := ImportCountRule{Label: "国際大会", MinBaseline: 10, CheckDrop: true, Max: 100}
	for _, tc := range []struct {
		name              string
		rule              ImportCountRule
		previous, fetched int
		allow             bool
		want              string
	}{
		{"通常の増減", rule, 40, 35, false, ""},
		{"半分ちょうどは通す", rule, 40, 20, false, ""},
		{"3倍ちょうどは通す", rule, 20, 60, false, ""},
		{"半分未満に減少", rule, 40, 19, false, "半分未満"},
		{"3倍超に増加", rule, 20, 61, false, "3倍"},
		{"前回が少ないときは比較しない", rule, 9, 90, false, ""},
		{"初回（前回0件）", rule, 0, 50, false, ""},
		{"上限超え", rule, 90, 101, false, "上限"},
		{"許可時は前回比較を外す", rule, 40, 5, true, ""},
		{"許可しても上限は外さない", rule, 40, 101, true, "上限"},
		{"減少を見ない取り込み", ImportCountRule{Label: "国内主要大会", MinBaseline: 10}, 40, 1, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckImportCount(tc.rule, tc.previous, tc.fetched, tc.allow)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "前回のデータを残しています") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
