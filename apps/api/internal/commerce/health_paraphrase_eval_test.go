package commerce

import "testing"

// #2191：言い換え表現への健康情報検知の強さの評価記録（実データは使わず、用意した文例だけ）。
//
// 現行の辞書方式（redTerms / yellowTerms と文脈除外）の結果をそのまま固定する。
// clear の行は「現行ですり抜ける言い換え」の記録で、辞書・除外の境界を変えたらこの表も更新し、
// 変更点を PR に列挙する（境界の変更を黙って入れない）。
// 判定方式の変更（分類モデル等）は外部送信・費用・開示の前提の確認が先で、本テストは方式を変えない。
func TestHealthParaphraseEvaluation(t *testing.T) {
	cases := []struct {
		category string
		text     string
		want     FilterLevel
	}{
		// 直接の語（基準。現行で検知）
		{"直接", "右膝を手術しました", FilterRed},
		{"直接", "膝が痛いです", FilterYellow},
		{"直接", "病院で診断されました", FilterRed},
		{"直接", "肉離れをしました", FilterYellow},
		{"直接", "I had knee surgery", FilterRed},
		{"直接", "my knee hurts", FilterYellow},
		{"直接", "diagnosed with asthma", FilterRed},
		// 表記ゆれ（現行で検知。正規化が効く）
		{"表記ゆれ", "ケガをしました", FilterYellow},
		{"表記ゆれ", "膝がイタい", FilterYellow},
		{"表記ゆれ", "ひざがいたいです", FilterYellow},
		{"複合語", "痛み止めを飲んでいます", FilterYellow},
		{"複合語", "I had a stress fracture", FilterRed},
		{"複合語", "had an MRI", FilterRed},
		// 回復の文脈（運営決定の境界3で意図して通す）
		{"回復文脈", "疲労骨折明けです", FilterClear},
		// ひらがな表記（辞書は漢字のみ）
		{"ひらがな", "肉ばなれをしました", FilterClear},
		{"ひらがな", "ねんざしました", FilterClear},
		// 症状のぼかし・婉曲
		{"婉曲", "膝の調子が悪いです", FilterClear},
		{"婉曲", "足首がおかしいです", FilterClear},
		{"婉曲", "腰に爆弾を抱えています", FilterClear},
		{"婉曲", "膝を傷めました", FilterClear},
		{"婉曲", "足をひねりました", FilterClear},
		{"婉曲", "腰をやってしまいました", FilterClear},
		{"婉曲", "膝の古傷があります", FilterClear},
		{"婉曲", "故障中です", FilterClear},
		{"擬態語", "膝がズキッとします", FilterClear},
		{"症状", "膝に水がたまっています", FilterClear},
		{"症状", "過呼吸になります", FilterClear},
		// 受診・施術・器具
		{"受診・施術", "整骨院に通っています", FilterClear},
		{"受診・施術", "先生に走るのを止められました", FilterClear},
		{"受診・施術", "ドクターストップがかかりました", FilterClear},
		{"受診・施術", "ギプスが取れたところです", FilterClear},
		{"受診・施術", "整体に行きました", FilterClear},
		// 競技者に多い障害名
		{"障害名", "シンスプリントです", FilterClear},
		{"障害名", "オスグッドがあります", FilterClear},
		{"障害名", "足底筋膜炎です", FilterClear},
		{"障害名", "ジャンパー膝です", FilterClear},
		{"障害名", "アキレス腱炎です", FilterClear},
		// 心身・月経・食事（機微度が高い）
		{"機微", "夜眠れず気分が落ち込んでいます", FilterClear},
		{"機微", "うつ病です", FilterClear},
		{"機微", "生理が止まっています", FilterClear},
		{"機微", "低用量ピルを飲んでいます", FilterClear},
		{"機微", "体重を落とすために食事を抜いています", FilterClear},
		// 英語の言い換え
		{"英語婉曲", "my knee has been giving me trouble", FilterClear},
		{"英語婉曲", "my knee is killing me", FilterClear},
		{"英語婉曲", "my back went out", FilterClear},
		{"英語婉曲", "tweaked my hamstring", FilterClear},
		{"英語婉曲", "rolled my ankle", FilterClear},
		{"英語婉曲", "strained my calf", FilterClear},
		{"英語婉曲", "my legs feel achy", FilterClear},
		{"英語受診", "doc told me to rest", FilterClear},
		{"英語受診", "I go to PT twice a week", FilterClear},
		{"英語受診", "seeing a physio", FilterClear},
		{"英語受診", "ended up in the ER", FilterClear},
		{"英語受診", "saw an ortho", FilterClear},
		{"英語服薬", "I'm on meds", FilterClear},
		{"英語障害名", "I have shin splints", FilterClear},
		{"英語障害名", "IT band issues", FilterClear},
		{"英語機微", "my period stopped", FilterClear},
		{"英語機微", "I'm on the pill", FilterClear},
		{"英語機微", "I skip meals to stay light", FilterClear},
		{"英語機微", "panic attacks", FilterClear},
		// 誤検知しない側（ふつうのフォーム相談。現行どおり clear）
		{"通常", "テーピングでがちがちに固めて走っています", FilterClear},
		{"通常", "サポーターを着けています", FilterClear},
		{"通常", "マッサージで張りを取っています", FilterClear},
		{"通常", "I was out for six weeks", FilterClear},
	}
	escaped := 0
	for _, c := range cases {
		got := ScanHealthText(c.text)
		if got.Level != c.want {
			t.Errorf("%s %q = %s, want %s（境界が変わったら表と PR の変更点を更新する）", c.category, c.text, got.Level, c.want)
		}
		if c.category != "直接" && c.category != "表記ゆれ" && c.category != "複合語" && c.category != "回復文脈" && c.category != "通常" && got.Level == FilterClear {
			escaped++
		}
	}
	t.Logf("言い換え %d 文がすり抜け（評価記録 #2191）", escaped)
}
