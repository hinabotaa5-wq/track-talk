package salestax

import "fmt"

// StripeTaxCode は Stripe Tax の商品税コード候補です。
// 最終コードは税理士判定待ちであり、ここでは実測した候補だけを扱います。
// txcd_00000000（Nontaxable）は全州無税化するため使用禁止です。
type StripeTaxCode string

const (
	CodeGeneralServices   StripeTaxCode = "txcd_20030000" // General - Services
	CodeSportInstruction  StripeTaxCode = "txcd_50021103" // Fee For Sport Instruction Classes（in-person定義）
	CodePersonalTraining  StripeTaxCode = "txcd_50021003" // Fee for Personal Training/Fitness Classes（in-person定義）
	CodeTutoring          StripeTaxCode = "txcd_20060059" // Tutoring
	CodeConsulting        StripeTaxCode = "txcd_20060048" // Consulting Services
)

// CandidateCodes は実測した候補コードの一覧です。
var CandidateCodes = []StripeTaxCode{
	CodeGeneralServices,
	CodeSportInstruction,
	CodePersonalTraining,
	CodeTutoring,
	CodeConsulting,
}

// measuredTaxCentsAt100USD は Stripe Tax 実測（2026-12-13、サンドボックス、
// 起点＝買主州、基準$100、代表住所）の税額です。記載のない法域・コードは
// 実測0です。既定形（本社JP・起点指定なし）では一般役務／スポーツ指導／
// 個人指導／家庭教師が全51法域で0になることも実測済みであり、この表は
// 「役務が買主州で提供された場合」の州別課税範囲を示す測定条件の結果です。
// 実装で起点に買主住所を入れてよいという意味ではありません。
var measuredTaxCentsAt100USD = map[string]map[StripeTaxCode]int64{
	"CT": {CodeSportInstruction: 635, CodePersonalTraining: 635, CodeConsulting: 635},
	"HI": {CodeGeneralServices: 472, CodeSportInstruction: 471, CodePersonalTraining: 471, CodeTutoring: 471, CodeConsulting: 471},
	"IA": {CodeSportInstruction: 700, CodePersonalTraining: 700},
	"KY": {CodeSportInstruction: 600, CodePersonalTraining: 600},
	"NM": {CodeGeneralServices: 763, CodeSportInstruction: 763, CodePersonalTraining: 763, CodeTutoring: 762, CodeConsulting: 762},
	"NY": {CodeSportInstruction: 450, CodePersonalTraining: 450},
	"SD": {CodeGeneralServices: 620, CodeSportInstruction: 620, CodePersonalTraining: 620, CodeConsulting: 620},
	"WA": {CodePersonalTraining: 1055},
	"WV": {CodeGeneralServices: 700, CodeSportInstruction: 700, CodePersonalTraining: 700, CodeTutoring: 700, CodeConsulting: 700},
}

// ExpectedStripeTaxCents は実測期待値表の税額（$100基準、起点＝買主州）を
// 返します。50州＋DCと候補コード以外は ok=false です。
func ExpectedStripeTaxCents(state string, code StripeTaxCode) (int64, bool) {
	rule, ok := Rule(state)
	if !ok {
		return 0, false
	}
	known := false
	for _, c := range CandidateCodes {
		if c == code {
			known = true
			break
		}
	}
	if !known {
		return 0, false
	}
	return measuredTaxCentsAt100USD[rule.Code][code], true
}

// VerifyStripeMeasurement は Stripe Tax の計算結果が実測期待値表と
// 一致するか検証します。税率改定等でずれた場合は、判定表ではなく
// 実測をやり直して表を更新すること。
func VerifyStripeMeasurement(state string, code StripeTaxCode, taxCentsAt100USD int64) error {
	want, ok := ExpectedStripeTaxCents(state, code)
	if !ok {
		return fmt.Errorf("salestax: unknown state or code %s %s", state, code)
	}
	if taxCentsAt100USD != want {
		return fmt.Errorf("salestax: stripe tax mismatch %s %s: got %d want %d (cents at $100)",
			state, code, taxCentsAt100USD, want)
	}
	return nil
}

// CodeReproducesBuyerTaxable は候補コードが買主課税確定州（SD・KY）の
// 両方で課税されるかを実測表で判定します。一般役務は KY を取りこぼすため
// false、スポーツ指導／個人指導は true です。ただし後者は非課税州
// （NY 等）でも課税されるため、コード選択だけで判定表は再現できません。
// 分類は自前判定表で持ち、コードは税額計算にだけ使う前提です。
func CodeReproducesBuyerTaxable(code StripeTaxCode) bool {
	for _, state := range []string{"SD", "KY"} {
		v, ok := ExpectedStripeTaxCents(state, code)
		if !ok || v <= 0 {
			return false
		}
	}
	return true
}
