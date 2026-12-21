package consentlog

import "strings"

// 居住国・州収集と年齢ゲート（US-01 #1695）。
// 対象は日本と米国50州＋ワシントンDC。プエルトリコ・グアム等の準州と
// 米国・日本以外の申告は、登録・購入の時点で止める。
// 成年年齢ゲートは自主的な安全側基準であり、法的に必須であるかのように
// 説明しない。生年月日の実値はどこにも保持しない。

// usJurisdictions は米国50州＋ワシントンDC。
var usJurisdictions = map[string]bool{
	"AL": true, "AK": true, "AZ": true, "AR": true, "CA": true,
	"CO": true, "CT": true, "DE": true, "DC": true, "FL": true,
	"GA": true, "HI": true, "ID": true, "IL": true, "IN": true,
	"IA": true, "KS": true, "KY": true, "LA": true, "ME": true,
	"MD": true, "MA": true, "MI": true, "MN": true, "MS": true,
	"MO": true, "MT": true, "NE": true, "NV": true, "NH": true,
	"NJ": true, "NM": true, "NY": true, "NC": true, "ND": true,
	"OH": true, "OK": true, "OR": true, "PA": true, "RI": true,
	"SC": true, "SD": true, "TN": true, "TX": true, "UT": true,
	"VT": true, "VA": true, "WA": true, "WV": true, "WI": true,
	"WY": true,
}

// usTerritories は対象外の米国準州等。申告時点で登録・購入を止める。
var usTerritories = map[string]bool{
	"PR": true, "GU": true, "VI": true, "AS": true, "MP": true,
	"UM": true, "FM": true, "MH": true, "PW": true,
}

// IsUSJurisdiction は州コードが米国50州＋ワシントンDCのいずれかかを返す。
func IsUSJurisdiction(state string) bool {
	return usJurisdictions[strings.ToUpper(strings.TrimSpace(state))]
}

// IsUSTerritory は州コードが対象外の米国準州等かを返す。
func IsUSTerritory(state string) bool {
	return usTerritories[strings.ToUpper(strings.TrimSpace(state))]
}

// NormalizeResidence は申告居住地を正規化し、対象地域かを返す。
// 日本は州を持たない。米国は50州＋DCのみ。準州・米国外・日本外は対象外。
func NormalizeResidence(country, state string) (Residence, bool) {
	country = strings.ToUpper(strings.TrimSpace(country))
	state = strings.ToUpper(strings.TrimSpace(state))
	switch country {
	case "JP":
		if state != "" {
			return Residence{}, false
		}
		return Residence{Country: "JP"}, true
	case "US":
		if !IsUSJurisdiction(state) {
			return Residence{}, false
		}
		return Residence{Country: "US", State: state}, true
	default:
		return Residence{}, false
	}
}

// PurchaseGate は新規購入資格の判定材料。
type PurchaseGate struct {
	// USPurchaseEnabled は米国購入スイッチ。既定OFF。
	USPurchaseEnabled bool
	// Residence は申告居住地。未申告は空。
	Residence Residence
	// AdultAssessed は現在の申告居住地で成年判定が済んでいるか。
	// 日本申告では生年月日を聞かないため不要。
	AdultAssessed bool
	// ReassessmentPending は居住国・州の変更で再判定が完了していないか。
	// 完了まで購入資格を停止し、旧州資格で購入を続けられない。
	ReassessmentPending bool
	// ExistingOrder は進行中注文の履行か。スイッチOFFでも止めない。
	ExistingOrder bool
	// BirthDataUnderage は、プロフィールに保存済みの生年・生年月が申告州の成年基準未満を示すか（#2149）。
	// 成年判定の記録があっても、保存済みの生年が未成年を示す矛盾データでは米国の新規購入を止める。
	BirthDataUnderage bool
}

// PurchaseDecision は購入資格の判定結果。Reason は機械可読な理由。
type PurchaseDecision struct {
	Allowed bool
	Reason  string
}

// DecidePurchase は新規購入資格を判定する。日本人のみ制限は置かず、
// 日本申告と、スイッチONかつ成年判定済みの米国申告を対象とする。
// 準州・対象外・未申告・再判定未完了は止める。進行中注文の履行は
// 米国購入スイッチがOFFでも止めない。
func DecidePurchase(g PurchaseGate) PurchaseDecision {
	if g.ExistingOrder {
		return PurchaseDecision{Allowed: true, Reason: "existing_order"}
	}
	if g.ReassessmentPending {
		return PurchaseDecision{Reason: "residence_reassessment_pending"}
	}
	residence, ok := NormalizeResidence(g.Residence.Country, g.Residence.State)
	if !ok {
		if strings.EqualFold(g.Residence.Country, "US") && IsUSTerritory(g.Residence.State) {
			return PurchaseDecision{Reason: "us_territory_not_supported"}
		}
		if g.Residence.Country == "" {
			return PurchaseDecision{Reason: "residence_not_declared"}
		}
		return PurchaseDecision{Reason: "residence_not_supported"}
	}
	switch residence.Country {
	case "JP":
		return PurchaseDecision{Allowed: true, Reason: "jp_residence"}
	case "US":
		if !g.USPurchaseEnabled {
			return PurchaseDecision{Reason: "us_purchase_disabled"}
		}
		if !g.AdultAssessed {
			return PurchaseDecision{Reason: "age_assessment_required"}
		}
		if g.BirthDataUnderage {
			return PurchaseDecision{Reason: "us_birth_data_underage"}
		}
		return PurchaseDecision{Allowed: true, Reason: "us_residence"}
	default:
		return PurchaseDecision{Reason: "residence_not_supported"}
	}
}
