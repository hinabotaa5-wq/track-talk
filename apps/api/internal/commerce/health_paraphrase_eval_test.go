package commerce

import "testing"

// #2191：言い換え表現への健康情報検知の強さの評価記録（実データは使わず、用意した文例だけ）。
//
// 辞書方式（redTerms / yellowTerms / healthBodyPartPhraseTerms と文脈除外）の結果を固定する。
// 初回の評価ですり抜けた言い換え47文は、運営決定（12/22）で方式を変えずに辞書へ取り込んだ。
// 辞書・除外の境界を変えたらこの表も更新し、変更点を PR に列挙する（境界の変更を黙って入れない）。
// 分類モデルへの変更は検知前の原文を外部に送ることになり開示と食い違うため採らない。
func TestHealthParaphraseEvaluation(t *testing.T) {
	cases := []struct {
		category string
		text     string
		want     FilterLevel
	}{
		{"通常", "もっと速く走っていたいです", FilterClear},
		{"通常", "ずっと上位にいたい", FilterClear},
		{"通常", "練習を続けていたかった", FilterClear},
		{"通常", "かけがえのない存在", FilterClear},
		{"通常", "言いたいことがあります", FilterClear},
		{"通常", "病院の先生ではなくコーチに聞きたい", FilterClear},
		{"通常", "フォームの癖を治療したい", FilterClear},
		{"通常", "スパイクのピンが故障した", FilterClear},
		{"直接", "足首がいたくて", FilterYellow}, {"直接", "腰がいたかった", FilterYellow},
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
		{"ひらがな", "肉ばなれをしました", FilterYellow},
		{"ひらがな", "ねんざしました", FilterYellow},
		// 症状のぼかし・婉曲
		{"婉曲", "膝の調子が悪いです", FilterYellow},
		{"婉曲", "足首がおかしいです", FilterYellow},
		{"婉曲", "腰に爆弾を抱えています", FilterYellow},
		{"婉曲", "膝を傷めました", FilterYellow},
		{"婉曲", "足をひねりました", FilterYellow},
		{"婉曲", "腰をやってしまいました", FilterYellow},
		{"婉曲", "膝の古傷があります", FilterYellow},
		{"婉曲", "故障中です", FilterYellow},
		{"擬態語", "膝がズキッとします", FilterYellow},
		{"症状", "膝に水がたまっています", FilterYellow},
		{"症状", "過呼吸になります", FilterYellow},
		// 受診・施術・器具
		{"受診・施術", "整骨院に通っています", FilterRed},
		{"受診・施術", "先生に走るのを止められました", FilterYellow},
		{"受診・施術", "ドクターストップがかかりました", FilterRed},
		{"受診・施術", "ギプスが取れたところです", FilterRed},
		{"受診・施術", "整体に行きました", FilterRed},
		// 競技者に多い障害名
		{"障害名", "シンスプリントです", FilterRed},
		{"障害名", "オスグッドがあります", FilterRed},
		{"障害名", "足底筋膜炎です", FilterRed},
		{"障害名", "ジャンパー膝です", FilterRed},
		{"障害名", "アキレス腱炎です", FilterRed},
		// 心身・月経・食事（機微度が高い）
		{"機微", "夜眠れず気分が落ち込んでいます", FilterYellow},
		{"機微", "うつ病です", FilterRed},
		{"機微", "生理が止まっています", FilterRed},
		{"機微", "低用量ピルを飲んでいます", FilterRed},
		{"機微", "体重を落とすために食事を抜いています", FilterYellow},
		// 英語の言い換え
		{"英語婉曲", "my knee has been giving me trouble", FilterYellow},
		{"英語婉曲", "my knee is killing me", FilterYellow},
		{"英語婉曲", "my back went out", FilterYellow},
		{"英語婉曲", "tweaked my hamstring", FilterYellow},
		{"英語婉曲", "rolled my ankle", FilterYellow},
		{"英語婉曲", "strained my calf", FilterYellow},
		{"英語婉曲", "my legs feel achy", FilterYellow},
		{"英語受診", "doc told me to rest", FilterRed},
		{"英語受診", "I go to PT twice a week", FilterRed},
		{"英語受診", "seeing a physio", FilterRed},
		{"英語受診", "ended up in the ER", FilterRed},
		{"英語受診", "saw an ortho", FilterRed},
		{"英語服薬", "I'm on meds", FilterRed},
		{"英語障害名", "I have shin splints", FilterRed},
		{"英語障害名", "IT band issues", FilterRed},
		{"英語機微", "my period stopped", FilterRed},
		{"英語機微", "I'm on the pill", FilterRed},
		{"英語機微", "I skip meals to stay light", FilterYellow},
		{"英語機微", "panic attacks", FilterRed},
		// 誤検知しない側（ふつうのフォーム相談。現行どおり clear）
		{"通常", "テーピングでがちがちに固めて走っています", FilterClear},
		{"通常", "サポーターを着けています", FilterClear},
		{"通常", "マッサージで張りを取っています", FilterClear},
		{"通常", "I was out for six weeks", FilterClear},
		// #2191 の辞書追加で誤検知しない側（体の部位なし・道具・慣用句・フォームの話）
		{"通常", "走りの調子が悪いです", FilterClear},
		{"通常", "腕を振る練習をやっています", FilterClear},
		{"通常", "腰をひねる動きを意識しています", FilterClear},
		{"通常", "首をひねって考えています", FilterClear},
		{"通常", "カメラが故障して撮れませんでした", FilterClear},
		// 「部位＋をやっ」が「やっと（ようやく）」「やっつける」に当たらない
		{"通常", "足をやっと高く上げられるようになりました", FilterClear},
		{"通常", "腰をやっと落とせるようになりました", FilterClear},
		{"通常", "足の裏をやっと意識できました", FilterClear},
		{"通常", "ハムをやっつけるトレーニングをしています", FilterClear},
		{"婉曲", "膝をやってしまってやっと走れるようになりました", FilterYellow},
		{"通常", "膝の調子は悪くないです", FilterClear},
		{"通常", "I tweaked my form", FilterClear},
		{"通常", "we went out for a run", FilterClear},
		{"通常", "rolled the ball back", FilterClear},
		{"通常", "this period of training", FilterClear},
		{"通常", "orthodox technique", FilterClear},
		{"通常", "this drill is killing me", FilterClear},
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
