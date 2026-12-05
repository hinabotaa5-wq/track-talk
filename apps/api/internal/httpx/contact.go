package httpx

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"golang.org/x/text/width"
)

// 添削の返答で、コーチと利用者が直接やりとりするための連絡先らしき文字列を見つける。
// 送る前にその場で止めて直してもらう（online-coaching/design-review.md の「2-3」）。
// 字形の違い(全角・飾り文字・丸数字・漢数字)と見えない文字をそろえてから調べる。
// 見落としより止めすぎを選ぶが、陸上の用語(スタートライン、ラップの「12.1 12.3」など)では止めない。
// 「at」「dot」と書く、何通かに分けて送るといった言い換えまでは追わない(通報と運営の確認で拾う)。

// 連絡先そのもの（URL・メール・電話・SNS の ID の形）。見つけたら送れない。
// 2026-11-09 の運営者決定（本体 #485）：勧誘に使われやすい言葉（LINE・インスタ・DM・直接連絡など）は止めずに警告だけにする。
// 誤検出で通常のやりとりを壊さないため、言葉だけの段階では止めない（looksLikeSolicitation、画面で送信前に警告する）。
var contactPatterns = []*regexp.Regexp{
	// URL とドメイン
	regexp.MustCompile(`(?i)https?://|www\.`),
	regexp.MustCompile(`(?i)\b[a-z0-9-]+\.(com|net|org|jp|io|me|co|app|link|ly|gg|tv|ee|dev|xyz|info|page|site|blog)\b`),
	// メールアドレス
	regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}`),
	// SNS のアカウント名（@ のあとに英数字）
	regexp.MustCompile(`(?i)@[a-z0-9_.]{3,}`),
	// ID を書いたもの（「ID: xxx」「IDは xxx」、アプリ名のあとに「:」と英数字）
	regexp.MustCompile(`(?i)\bID\s*[:：は]`),
	regexp.MustCompile(`(?i)(\bline\b|ライン|らいん|instagram|\binsta\b|インスタ|twitter|\bx\b|tiktok|discord|kakao|カカオ|facebook|threads)\s*(id|ｉｄ)?\s*[:：]\s*[a-z0-9_.]{3,}`),
	regexp.MustCompile(`(?i)(\bline\b|ライン|らいん)\s*(id|ｉｄ)`),
}

// 外部の連絡手段への誘導に使われやすい言葉。送信は止めず、画面で送る前に警告する（Web の lib/solicitation.ts と同じ並び）。
var solicitationPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bline\b|らいん|ライン\s*(交換|教え|追加|やって|で話|でやり|で連絡|で送)|instagram|\binsta\b|インスタ|twitter|ツイッター|tiktok|ティックトック|discord|ディスコード|カカオ|kakao|facebook|フェイスブック|threads|スレッズ`),
	regexp.MustCompile(`(?i)\bDM\b|ＤＭ|メアド|メールアドレス|電話番号|連絡先|直接(連絡|やりとり|やり取り|取引|指導|会)|個人レッスン|個別(レッスン|指導|に連絡)|(外|ほか|他)で(やりとり|やり取り|連絡|会)`),
}

// looksLikeSolicitation は、外部の連絡手段への誘導に使われやすい言葉があれば true を返す（警告だけで、送信は止めない）。
func looksLikeSolicitation(s string) bool {
	folded := normalizeForContact(s)
	for _, re := range solicitationPatterns {
		if re.MatchString(folded) {
			return true
		}
	}
	return false
}

// コーチの添削回答（スタンダード／プレミアム）用の分類（本体 #1153、2026-12-03 運営者決定）。
// 自分のレッスン・コースや、公開している SNS・ホームページへの案内（個人レッスン・個別指導・SNS 名の言及）は警告しない。
// 個別に連絡を取り合う私的な誘導だけを警告の対象にする（Web の lib/solicitation.ts の privatePatterns と同じ並び）。
// SNS で連絡は、助詞の違い（まで・にて・と）や間に短い語を挟む言い換え、SNS での相談・質問も拾う（本体 #1160）。
// 連絡先そのもの（looksLikeContact）は別に送信不可のまま。
var privateSolicitationPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)らいん|ライン\s*(交換|教え|追加|やって|で話|でやり|で連絡|で送)`),
	// 英語の "line" は、アプリの LINE を指す文脈があるときだけ拾う（本体 #1291）。
	// 陸上の通常文（a straight line / finish line 等）では警告しない。大文字の LINE はアプリ名として書かれた形。
	regexp.MustCompile(`\bLINE\b`),
	regexp.MustCompile(`(?i)\bline\b\s*(で|の|に|へ|から|まで|と|を|は|も|交換|追加|教えて|ください)`),
	regexp.MustCompile(`(?i)\b(on|via|through|over)\s+line\b|\bline\s+(app|account)\b`),
	regexp.MustCompile(`(?i)\bDM\b|ＤＭ|メアド|メールアドレス|電話番号|連絡先|直接(連絡|やりとり|やり取り|取引|指導|会)|個別に連絡|(外|ほか|他)で(やりとり|やり取り|連絡|会)`),
	regexp.MustCompile(`(?i)(instagram|\binsta\b|インスタ|twitter|ツイッター|tiktok|ティックトック|discord|ディスコード|カカオ|kakao|facebook|フェイスブック|threads|スレッズ)\s*(の|で|にて|に|から|へ|まで|と)?[^。、\n]{0,6}?(連絡|メッセージ|メッセ|やりとり|やり取り|話そ|話し|相互フォロー|フォロー返し|つなが|相談|質問)`),
	// 同じ文（。・改行まで）の中に SNS 名と相談・質問がある形。公開投稿の説明でも警告することがあるが、迷う表現は警告側に倒す（本体 #1160）。
	regexp.MustCompile(`(?i)(instagram|\binsta\b|インスタ|twitter|ツイッター|tiktok|ティックトック|discord|ディスコード|カカオ|kakao|facebook|フェイスブック|threads|スレッズ)[^。\n]*(相談|質問)`),
}

// looksLikePrivateSolicitation は、コーチの添削回答に私的な誘導らしき言葉があれば true を返す（警告だけで、送信は止めない）。
func looksLikePrivateSolicitation(s string) bool {
	folded := normalizeForContact(s)
	for _, re := range privateSolicitationPatterns {
		if re.MatchString(folded) {
			return true
		}
	}
	return false
}

// looksLikeContact は、文章に連絡先らしき文字列があれば true を返す。
func looksLikeContact(s string) bool {
	folded := normalizeForContact(s)
	if looksLikePhone(folded) {
		return true
	}
	for _, re := range contactPatterns {
		if re.MatchString(folded) {
			return true
		}
	}
	return false
}

// 区切りでつながった数字の並び。ラップを「.」で書くので「.」は区切りに入れない。
// 日本語入力の全角ハイフン(−)やダッシュ(‐〜―)、波線も区切りにする。
var digitGroup = regexp.MustCompile(`\d+`)

var digitRun = regexp.MustCompile(`\d(?:[\s\-\x{2010}-\x{2015}\x{2212}ー~〜()_/・]*\d)*`)

// looksLikePhone は、電話番号らしい数字の並びがあれば true を返す。
// 区切りのない10桁以上の数字か、0 か 81 で始まる連続した4つまでの区切りで10〜13桁になり、
// 4桁以上の区切りを含むもの(090-1234-5678、+81 (0)90 1234 5678)か、1桁ずつ空けたものを電話番号とみなす。
// ラップ(68 68 67 67 66)や年の並び(2019 2020 2021)、日付(08/12 08/19)は止めない。
func looksLikePhone(s string) bool {
	for _, run := range digitRun.FindAllString(s, -1) {
		idx := digitGroup.FindAllStringIndex(run, -1)
		groups := make([]string, len(idx))
		for i, m := range idx {
			groups[i] = run[m[0]:m[1]]
		}
		single := true
		for _, g := range groups {
			if len(g) >= 10 {
				return true
			}
			single = single && len(g) == 1
		}
		if single && len(groups) >= 10 && groups[0] == "0" {
			return true
		}
		// 番号の前に付くのは国番号や1〜3桁の数字くらいなので、空白や「〜」のあとから数えて4桁目までに
		// 始まるものだけ調べる。「2024/08/12〜2024/08/19」の途中の「08 12 2024 08」を番号と見ないため。
		prefix := 0
		for i, g := range groups {
			if i > 0 {
				prefix += len(groups[i-1])
				if strings.ContainsAny(run[idx[i-1][1]:idx[i][0]], " \t\n〜~") {
					prefix = 0
				}
			}
			if prefix > 3 {
				continue
			}
			if g[0] != '0' && !strings.HasPrefix(g, "81") {
				continue
			}
			digits, long := 0, false
			for j := i; j < len(groups) && j < i+4; j++ {
				digits += len(groups[j])
				long = long || len(groups[j]) >= 4
				if digits >= 10 && digits <= 13 && long {
					return true
				}
			}
		}
	}
	return false
}

var kanjiDigits = strings.NewReplacer("〇", "0", "零", "0", "一", "1", "二", "2", "三", "3", "四", "4", "五", "5", "六", "6", "七", "7", "八", "8", "九", "9")

// normalizeForContact は、NFKC で字形をそろえ(飾り文字・丸数字・全角)、見えない文字と絵文字の飾りを除き、
// 漢数字を数字にする。漢数字が10字以上続く普通の文はないので、電話番号の判定にしか効かない。
func normalizeForContact(s string) string {
	s = norm.NFKC.String(width.Fold.String(s))
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Variation_Selector, r) {
			return -1
		}
		return r
	}, s)
	return kanjiDigits.Replace(s)
}
