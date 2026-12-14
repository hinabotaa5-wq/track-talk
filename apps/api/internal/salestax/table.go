package salestax

// stateOrder は50州＋DCの州コード順です。
var stateOrder = []string{
	"AL", "AK", "AZ", "AR", "CA", "CO", "CT", "DE", "DC", "FL", "GA", "HI", "ID", "IL", "IN", "IA", "KS", "KY", "LA", "ME", "MD", "MA", "MI", "MN", "MS", "MO", "MT", "NE", "NV", "NH", "NJ", "NM", "NY", "NC", "ND", "OH", "OK", "OR", "PA", "RI", "SC", "SD", "TN", "TX", "UT", "VT", "VA", "WA", "WV", "WI", "WY",
}

// stateRules は州別判定表（分類・nexus閾値・登録要否）です。
// 出典はゲート処理ファイル §1 判定表（2026-12-12、閾値は二次情報集約
// 2026-11-23時点）。最終確定は米国税理士の判定メモ待ちであり、未確定州は
// ExpectedNonTaxable の見込みがあっても未確定として扱います。登録着手時
// （閾値80%到達時）に州当局の一次情報で再確認すること。
var stateRules = map[string]StateRule{
	"AL": {Code: "AL", Name: "Alabama", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 25000000, NexusMode: NexusAmountOnly, NexusPeriod: "前暦年", Note: "二次情報では非課税見込み"},
	"AK": {Code: "AK", Name: "Alaska", Classification: ClassUndetermined, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年（ARSSTC加盟地方）", Note: "地方税。州登録では地方税が徴収されないことを実測で確認"},
	"AZ": {Code: "AZ", Name: "Arizona", Classification: ClassSellerTax, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "TPT分類制だが本件は対象外見込み。Cravon就労州"},
	"AR": {Code: "AR", Name: "Arkansas", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"CA": {Code: "CA", Name: "California", Classification: ClassNonTaxable, NexusThresholdCents: 50000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "一次情報で非課税。CA在住コーチは使わない"},
	"CO": {Code: "CO", Name: "Colorado", Classification: ClassUndetermined, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "home rule地方税。Denver市税分がStripe Taxで落ちることを実測で確認"},
	"CT": {Code: "CT", Name: "Connecticut", Classification: ClassUndetermined, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountAndTx, NexusPeriod: "9月30日終了の12か月", Note: "miscellaneous personal services該当性が未確定"},
	"DE": {Code: "DE", Name: "Delaware", Classification: ClassNoSalesTax, NexusMode: NexusNone, Note: "sales taxなし。GRTは別体系"},
	"DC": {Code: "DC", Name: "District of Columbia", Classification: ClassNonTaxable, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "一次情報で非課税見込み"},
	"FL": {Code: "FL", Name: "Florida", Classification: ClassNonTaxable, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "前暦年", Note: "一次情報で非課税。Glenn就労州"},
	"GA": {Code: "GA", Name: "Georgia", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"HI": {Code: "HI", Name: "Hawaii", Classification: ClassSellerTax, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", RegisterAtThreshold: true, Note: "GET売主課税。T=0固定、価格内コスト"},
	"ID": {Code: "ID", Name: "Idaho", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"IL": {Code: "IL", Name: "Illinois", Classification: ClassNonTaxable, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "直前12か月", Note: "一次情報で非課税"},
	"IN": {Code: "IN", Name: "Indiana", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"IA": {Code: "IA", Name: "Iowa", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み。Stripe指導コードでは課税される"},
	"KS": {Code: "KS", Name: "Kansas", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"KY": {Code: "KY", Name: "Kentucky", Classification: ClassBuyerTaxable, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", RegisterAtThreshold: true, Note: "買主課税確定。州6%、地方なし"},
	"LA": {Code: "LA", Name: "Louisiana", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"ME": {Code: "ME", Name: "Maine", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"MD": {Code: "MD", Name: "Maryland", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"MA": {Code: "MA", Name: "Massachusetts", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"MI": {Code: "MI", Name: "Michigan", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "前暦年", Note: "二次情報では非課税見込み"},
	"MN": {Code: "MN", Name: "Minnesota", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "直前12か月", Note: "二次情報では非課税見込み"},
	"MS": {Code: "MS", Name: "Mississippi", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 25000000, NexusMode: NexusAmountOnly, NexusPeriod: "直前12か月", Note: "二次情報では非課税見込み"},
	"MO": {Code: "MO", Name: "Missouri", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "直前12か月", Note: "二次情報では非課税見込み"},
	"MT": {Code: "MT", Name: "Montana", Classification: ClassNoSalesTax, NexusMode: NexusNone, Note: "sales taxなし"},
	"NE": {Code: "NE", Name: "Nebraska", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"NV": {Code: "NV", Name: "Nevada", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"NH": {Code: "NH", Name: "New Hampshire", Classification: ClassNoSalesTax, NexusMode: NexusNone, Note: "sales taxなし"},
	"NJ": {Code: "NJ", Name: "New Jersey", Classification: ClassNonTaxable, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "一次情報で非課税"},
	"NM": {Code: "NM", Name: "New Mexico", Classification: ClassSellerTax, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "前暦年", RegisterAtThreshold: true, Note: "GRT売主課税。T=0固定、価格内コスト"},
	"NY": {Code: "NY", Name: "New York", Classification: ClassNonTaxable, NexusThresholdCents: 50000000, NexusTxThreshold: 100, NexusMode: NexusAmountAndTx, NexusPeriod: "直前4 sales tax quarters", Note: "一次情報で非課税。Nigel就労州"},
	"NC": {Code: "NC", Name: "North Carolina", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"ND": {Code: "ND", Name: "North Dakota", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"OH": {Code: "OH", Name: "Ohio", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "非課税見込み（二次情報中心）"},
	"OK": {Code: "OK", Name: "Oklahoma", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"OR": {Code: "OR", Name: "Oregon", Classification: ClassNoSalesTax, NexusMode: NexusNone, Note: "sales taxなし。CATは別体系"},
	"PA": {Code: "PA", Name: "Pennsylvania", Classification: ClassUndetermined, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "前暦年", OpenUnderThreshold: true, RegisterAtThreshold: true, Note: "当局回答では買主課税（2026-12-15 PA当局回答、有形動産該当。正式ruling文書ではない）。前暦年PA売上$100,000超で翌年4月1日までに登録し同日から徴収、それまでは税額0で販売可。分類のBuyerTaxable化は登録・徴収開始時に行う"},
	"RI": {Code: "RI", Name: "Rhode Island", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "前暦年", Note: "二次情報では非課税見込み"},
	"SC": {Code: "SC", Name: "South Carolina", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"SD": {Code: "SD", Name: "South Dakota", Classification: ClassBuyerTaxable, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", RegisterAtThreshold: true, Note: "買主課税確定。州4.2%＋municipal 1〜2%"},
	"TN": {Code: "TN", Name: "Tennessee", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "直前12か月", Note: "二次情報では非課税見込み"},
	"TX": {Code: "TX", Name: "Texas", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 50000000, NexusMode: NexusAmountOnly, NexusPeriod: "直前12か月", Note: "非課税見込み（一次情報あり、要最終確認）"},
	"UT": {Code: "UT", Name: "Utah", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"VT": {Code: "VT", Name: "Vermont", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "月次課税期間前12か月", Note: "二次情報では非課税見込み"},
	"VA": {Code: "VA", Name: "Virginia", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"WA": {Code: "WA", Name: "Washington", Classification: ClassUndetermined, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "DAS該当性が未確定。B&Oは売主課税で別途費用計上"},
	"WV": {Code: "WV", Name: "West Virginia", Classification: ClassUndetermined, NexusThresholdCents: 10000000, NexusTxThreshold: 200, NexusMode: NexusAmountOrTx, NexusPeriod: "当年または前年", OpenUnderThreshold: true, Note: "役務原則課税で課税見込み、例外該当性が未確定。閾値未満で販売可（2026-12-14 運営者決定）"},
	"WI": {Code: "WI", Name: "Wisconsin", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
	"WY": {Code: "WY", Name: "Wyoming", Classification: ClassUndetermined, ExpectedNonTaxable: true, NexusThresholdCents: 10000000, NexusMode: NexusAmountOnly, NexusPeriod: "当年または前年", Note: "二次情報では非課税見込み"},
}
