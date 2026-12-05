package httpx

import "testing"

func TestLooksLikeContact(t *testing.T) {
	blocked := []string{
		"詳しくは https://example.com を見てください",
		"www.example.jp",
		"youtube.com で探してみて",
		"coach@example.com に送って",
		"インスタの @track_coach をフォローして",
		"090-1234-5678 に電話して",
		"０９０１２３４５６７８",
		"IDは tt123 です",
		// 区切りや字形を変えたもの
		"090/1234/5678",
		"(090) 1234 5678",
		"+81 90 1234 5678",
		"0 9 0 1 2 3 4 5 6 7 8",
		"090−1234−5678",
		"090―1234―5678",
		"+81 (0)90 1234 5678",
		"1 090-1234-5678",
		"2024 090-1234-5678",
		"10/20 090-1234-5678",
		"番号 1234 0120-123-456",
		"090・1234・5678",
		"090\u200b1234\u200b5678",
		"〇九〇一二三四五六七八",
		"①②③④⑤⑥⑦⑧⑨⓪",
		"0\ufe0f\u20e39\ufe0f\u20e30\ufe0f\u20e31\ufe0f\u20e32\ufe0f\u20e33\ufe0f\u20e34\ufe0f\u20e35\ufe0f\u20e36\ufe0f\u20e37\ufe0f\u20e3",
		"@\u200btaro_run",
		"insta: taro_run",
		"LINE ID は tt_coach",
		"ラインID教えて",
		"line: taro_run",
		"linktr.ee/taro",
		"taro.dev",
	}
	for _, s := range blocked {
		if !looksLikeContact(s) {
			t.Errorf("should block: %q", s)
		}
	}
	allowed := []string{
		"スタートラインに手をつく位置を、指1本ぶん前にしましょう",
		"1台目までを8歩で行けています。110mハードルは13秒台を目指せます",
		"100m 10秒95、200m 21秒80",
		"ラインを意識して、真っすぐ走りましょう",
		"腕振りは肘を90度に保つ",
		"ミニハードル5台を1.5m間隔で並べて、3セット",
		"200mを12.1 12.3 12.5 12.6 12.8のように上げていく",
		"一緒に一本ずつ、三回やりましょう",
		"フィニッシュラインまで走り切る",
		"ラインの内側を走る",
		"1000/800/600/400 のピラミッド",
		"100・200・400・800 を1本ずつ",
		"2017/2018/2019 インターハイ出場",
		"2016・2017・2018 県大会優勝",
		"400m×10 (68 68 67 67 66)",
		"ラップ 72 72 72 72 70",
		"200m×5 r=200 (30 31 31 30 29)",
		"1500m 4:05 (61-66-67-71)",
		"インターハイ 2019 2020 2021",
		"05/10/2024 関東大会",
		"020 040 060 080 100",
		"08/12 08/19 08/26 09/02",
		"2024/08/12〜2024/08/19 合宿",
		"2024-09-01 2024-09-08",
		"2012/03/04 2013/05/06",
		"2024-08-01 〜 2024-08-05",
	}
	for _, s := range allowed {
		if looksLikeContact(s) {
			t.Errorf("should allow: %q", s)
		}
	}
	// 勧誘に使われやすい言葉は止めずに警告だけにする（2026-11-09 運営者決定、本体 #485）。
	warned := []string{
		"LINE で送ってください", "ｌｉｎｅ交換しましょう", "DMください", "インスタで動画を見せて", "ins\u200btagram で",
		"インス\u200bタ見て", "𝐢𝐧𝐬𝐭𝐚𝐠𝐫𝐚𝐦", "ライン交換しよ", "らいんで話そう", "Facebook で探して", "フェイスブックで",
		"スレッズで", "threads やってる", "直接連絡してください", "個人レッスンもやっています", "外でやりとりしませんか", "連絡先を教えて",
	}
	for _, s := range warned {
		if looksLikeContact(s) {
			t.Errorf("should not block (warn only): %q", s)
		}
		if !looksLikeSolicitation(s) {
			t.Errorf("should warn: %q", s)
		}
	}
	for _, s := range allowed {
		if looksLikeSolicitation(s) {
			t.Errorf("should not warn: %q", s)
		}
	}
}

// 本体 #1153：コーチの添削回答では、自分のレッスンや公開している SNS・ホームページへの案内は警告しない。
// 私的な誘導は引き続き警告する。Web の lib/solicitation.test.ts と同じ例で、分類が食い違わないことを確かめる。
func TestLooksLikePrivateSolicitation(t *testing.T) {
	allowed := []string{
		"個人レッスンもやっています",
		"Instagramで練習動画を公開しています",
		"続きは私のレッスンでも見ます。プロフィールのリンクを見てください",
		"個別指導も受け付けています",
		"個別レッスンでも見られます",
		"インスタに練習メニューを載せています",
		"TikTok でドリルの動画を出しています",
		"Facebook とスレッズでも発信しています",
		"スタートラインに手をつく位置を、指1本ぶん前にしましょう",
		// 本体 #1291：英語の通常文の "line"（陸上の基本語彙）は警告しない。Web の solicitation.test.ts と同じ例。
		"Wall push drill: hands on a wall, drive one knee up and hold 2 seconds. Fixes sitting back. 3 sets of 5 each leg, focus on a straight line from head to heel.",
		"Keep a straight line from head to heel.",
		"Start behind the line.",
		"Cross the finish line tall.",
		"Line up behind the blocks.",
	}
	warned := []string{
		"LINE交換しましょう",
		"DMください",
		"直接連絡してください",
		"連絡先を教えて",
		"外でやりとりしませんか",
		"ラインで話そう",
		"ｌｉｎｅ で送ってください",
		"インスタのDMで質問してください",
		"インスタで連絡ください",
		"Instagram からメッセージをください",
		"メアドを教えてください",
		"電話番号を送ります",
		"直接指導しますよ",
		"個別に連絡します",
		"ほかで会いましょう",
		"インスタのメッセージ機能で相談してね",
		// 本体 #1160：言い換え（助詞の違い・間に短い語を挟む形・SNS での相談）。Web の solicitation.test.ts と同じ例（W16〜W21）。
		"インスタまで連絡ください",
		"Instagramにてご連絡ください",
		"インスタでお話ししましょう",
		"インスタで気軽にメッセージください",
		"ツイッターでつながりましょう",
		"インスタ見てフォローして、そこで相談受けます",
		// 本体 #1291：アプリの LINE を指す文脈の英語は引き続き警告する。Web の solicitation.test.ts と同じ例。
		"Message me on LINE.",
		"Add me on LINE and let's talk there.",
		"Message me on line after this.",
	}
	// 本体 #1160：公開アカウントへのフォローのお願いや、別の文での公開コメント欄の案内は警告しない（A10・A11、Web と同じ例）。
	allowed = append(allowed,
		"インスタでフォローをお願いします",
		"Instagramで練習動画を公開しています。質問はコメント欄で受け付けています",
	)
	// 本体 #1160：見えない文字（Cf・Me・異体字セレクタ）を挟んでも警告する。Web の solicitation.test.ts と同じ例（N1〜N9）。
	invisibleWarned := []string{
		"L\u00adINE交換しましょう",
		"D\u00adMください",
		"連\u00ad絡先を教えて",
		"直\u2061接連絡して",
		"L\u202eINE交換",
		"インスタ\u00adで連絡ください",
		"D\u200bMください",
		"LINE\ufe0f交換しましょう",
		"D\u20e3Mください",
	}
	for _, s := range invisibleWarned {
		if !looksLikePrivateSolicitation(s) {
			t.Errorf("should warn in coach response: %q", s)
		}
		if !looksLikeSolicitation(s) {
			t.Errorf("general solicitation should warn: %q", s)
		}
		if looksLikeContact(s) {
			t.Errorf("should not block (warn only): %q", s)
		}
	}
	for _, s := range allowed {
		if looksLikePrivateSolicitation(s) {
			t.Errorf("should not warn in coach response: %q", s)
		}
		if looksLikeContact(s) {
			t.Errorf("should not block: %q", s)
		}
	}
	for _, s := range warned {
		if !looksLikePrivateSolicitation(s) {
			t.Errorf("should warn in coach response: %q", s)
		}
		if looksLikeContact(s) {
			t.Errorf("should not block (warn only): %q", s)
		}
	}
	// 既存の全面警告（他の接点）は従来どおり、公開先の案内でも警告する。
	for _, s := range []string{"個人レッスンもやっています", "Instagramで練習動画を公開しています", "個別指導も受け付けています"} {
		if !looksLikeSolicitation(s) {
			t.Errorf("general solicitation should still warn: %q", s)
		}
	}
	// 連絡先そのものは従来どおり送信不可。
	for _, s := range []string{"https://instagram.com/coach", "coach.jp", "coach@example.com", "090-1234-5678", "@coach_tt", "ID: coach123", "インスタ: coach_tt"} {
		if !looksLikeContact(s) {
			t.Errorf("should block: %q", s)
		}
	}
}
