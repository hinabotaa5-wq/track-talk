// Package consentlog は同意ログ汎用化と年齢判定記録分離（CM-04 #1685）の
// 純粋ロジックを持つ。生年月日の実値は判定の瞬間だけ扱い、どこにも保持しない。
package consentlog

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// MethodSelfDeclaredDOB は年齢確認方法（生年月日の自己申告）。
const MethodSelfDeclaredDOB = "self_declared_dob"

// Result は年齢判定結果。
type Result string

const (
	ResultAdult    Result = "adult"
	ResultUnderage Result = "underage"
)

// ThresholdAge は申告国・州の成年基準を返す。対象外の国は ok=false。
// 米国は18歳、AL・NEは19歳、MSは21歳。日本は18歳。
// これは自主的な安全側基準であり、法的に必須であるかのように説明しない。
func ThresholdAge(country, state string) (int, bool) {
	switch strings.ToUpper(country) {
	case "JP":
		return 18, true
	case "US":
		// 対象は50州＋ワシントンDCのみ。準州・不明な州コードは対象外。
		if !IsUSJurisdiction(state) {
			return 0, false
		}
		switch strings.ToUpper(strings.TrimSpace(state)) {
		case "AL", "NE":
			return 19, true
		case "MS":
			return 21, true
		default:
			return 18, true
		}
	default:
		return 0, false
	}
}

// Assessment は年齢判定の記録内容。生年月日の実値を含まない。
type Assessment struct {
	Country      string
	State        string
	ThresholdAge int
	Result       Result
	Method       string
}

// Assess は生年月日を一時処理して判定する。dob は呼び出し側でも保持しないこと。
// 誕生日当日は基準を満たす（期限ちょうどは期限内）。
func Assess(dob time.Time, country, state string, now time.Time) (Assessment, error) {
	threshold, ok := ThresholdAge(country, state)
	if !ok {
		return Assessment{}, errors.New("unsupported residence")
	}
	if dob.IsZero() || dob.After(now) {
		return Assessment{}, errors.New("invalid date of birth")
	}
	adultFrom := time.Date(dob.Year()+threshold, dob.Month(), dob.Day(), 0, 0, 0, 0, now.Location())
	result := ResultUnderage
	if !now.Before(adultFrom) {
		result = ResultAdult
	}
	return Assessment{
		Country:      strings.ToUpper(country),
		State:        strings.ToUpper(state),
		ThresholdAge: threshold,
		Result:       result,
		Method:       MethodSelfDeclaredDOB,
	}, nil
}

// RetryAllowed は生年月日再入力の可否を返す。同一識別子で再入力は1回まで、
// 2回目以降（直近24時間の基準未満が2件以上）は24時間受け付けない。
func RetryAllowed(recentUnderageCount int64) bool {
	return recentUnderageCount < 2
}

var kindPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Record は汎用同意ログ1行分の検証対象。
type Record struct {
	Kind           string
	Version        string
	Language       string
	JudgmentResult string
}

// Validate は同意ログの区別・版・言語・判定結果を検証する。
func (r Record) Validate() error {
	if !kindPattern.MatchString(r.Kind) {
		return errors.New("invalid consent kind")
	}
	if strings.TrimSpace(r.Version) == "" {
		return errors.New("consent version required")
	}
	if r.Language != "ja" && r.Language != "en" {
		return errors.New("consent language must be ja or en")
	}
	switch r.JudgmentResult {
	case "", "consented", "declined", "withdrawn", "adult", "underage":
	default:
		return errors.New("invalid judgment result")
	}
	return nil
}

// Residence は申告居住地。
type Residence struct {
	Country string
	State   string
}

// RequiresReconsent は居住国・州の変更で、変更先の規約・プライバシー同意と
// 年齢判定の再取得が要るかを返す。同一居住地の再申告では要らない。
func RequiresReconsent(from, to Residence) bool {
	return !strings.EqualFold(from.Country, to.Country) ||
		!strings.EqualFold(from.State, to.State)
}
