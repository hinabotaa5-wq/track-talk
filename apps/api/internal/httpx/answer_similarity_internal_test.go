package httpx

import (
	"strings"
	"testing"
)

// #2185：比べ方の単体テスト。短い回答は比べず、ほぼ同じ回答は高く、別の内容は低く出る。
func TestAnswerSimilarityScore(t *testing.T) {
	base := "スタートの一歩目で上体が早く起きています。腕を大きく後ろに引いて、前傾を三歩目まで保ちましょう。" +
		"壁押しドリルを十秒三セット行い、前傾の角度を体で覚えると、加速の局面が長くなります。" +
		"接地は体の真下に置き、足首を固めて地面を押す感覚を持つと、ピッチが上がっていきます。" +
		"次の動画では、真横から一歩目から十歩目までを撮ってもらえると、変化が確認しやすいです。"
	if got := answerSimilarity(base, base); got != 1 {
		t.Fatalf("same = %v", got)
	}
	// 句読点・空白・英字の大小だけ違うものは同じとみなす。
	if got := answerSimilarity(base, strings.ReplaceAll(base, "。", "！ ")); got != 1 {
		t.Fatalf("punctuation-only change = %v", got)
	}
	// 一部だけ書き換えた使い回しは、しきい値を超える。
	edited := strings.Replace(base, "十秒三セット", "十五秒二セット", 1)
	if got := answerSimilarity(base, edited); got < answerSimilarityThreshold {
		t.Fatalf("near duplicate = %v", got)
	}
	other := strings.Repeat("ハードル間の三歩のリズムが崩れています。抜き脚の膝を高く保ち、着地を体の真下にそろえましょう。", 3)
	if got := answerSimilarity(base, other); got >= 0.5 {
		t.Fatalf("different answer = %v", got)
	}
	// 短い回答は比べない（定型のあいさつだけの一致で誤検知しない）。
	short := "よく頑張りました。次も期待しています。"
	if got := answerSimilarity(short, short); got != 0 {
		t.Fatalf("short = %v", got)
	}
}
