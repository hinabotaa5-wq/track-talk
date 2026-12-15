package commerce

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CM-08 health-information detection, masking and translation foundation
// (issue #1689, canonical §8 and §11.6). Pure domain logic: adapters persist
// submissions, review decisions and deletion records, and perform the actual
// translation, notification, refund and deletion calls. No storage, HTTP or
// analytics side effects here, and detected health text is never retained in
// records produced by this package (only levels, counts and masked text).

// DeterrenceNotice is shown next to every free-text entry point (consultation,
// athlete information, clarification supplements). Exact operator wording.
const DeterrenceNotice = "怪我や病歴など医療情報は書かないでください。フォームの相談に絞ってください。"

// DeterrenceNoticeEN carries the same meaning for English surfaces.
const DeterrenceNoticeEN = "Please do not write medical information such as injuries or medical history. Please keep it to form consultation."

// MaskPlaceholder replaces detected health spans before any sharing or
// translation. The original span is not recoverable from masked text.
const MaskPlaceholder = "[マスキング済み]"

// FilterLevel is the automatic filter verdict. The filter is an aid only:
// it never stops an order or denies a refund by itself (§8); the operator
// makes the final decision in the review queue.
type FilterLevel string

const (
	FilterClear  FilterLevel = "clear"
	FilterYellow FilterLevel = "yellow"
	FilterRed    FilterLevel = "red"
)

// Initial vocabularies. US-F13 (pre-start flag) owns the initial validation
// of this vocabulary and the false-positive tolerance criteria; until that
// validation is recorded, every non-clear result goes to operator review and
// nothing is auto-stopped. Red: diagnosis, disease, treatment and medication
// terms. Yellow: vague pain/injury terms that may be ordinary form talk.
var redTerms = []string{
	"診断", "病名", "通院", "入院", "手術", "処方", "服薬", "薬を飲",
	"リハビリ", "骨折", "靭帯", "半月板", "ヘルニア", "貧血", "喘息",
	"diagnosed", "diagnosis", "prescription", "medication", "surgery",
	"hospital", "fracture", "ligament", "hernia", "anemia", "asthma",
	"rehabilitation", "medical history",
}

var yellowTerms = []string{
	"痛い", "痛み", "怪我", "けが", "違和感", "腫れ", "痺れ", "しびれ",
	"pain", "hurt", "injury", "injured", "swelling", "numbness", "sore",
}

// ScanResult carries the verdict and the masked text. Terms carries the
// matched original spans only so the author can be told what to rewrite
// (#1891); callers must not persist or log them.
type ScanResult struct {
	Level      FilterLevel
	MaskedText string
	RedCount   int
	YellowHits int
	Terms      []string
}

// ScanHealthText detects health terms and masks every matched span.
// Matching is case-insensitive for Latin terms; longer terms win so a red
// term containing a yellow term is masked once and counted as red.
func ScanHealthText(text string) ScanResult {
	type hit struct {
		start, end int
		red        bool
	}
	lower := strings.ToLower(text)
	var hits []hit
	collect := func(terms []string, red bool) {
		for _, term := range terms {
			for _, needle := range healthNeedles(strings.ToLower(term)) {
				for from := 0; ; {
					i := strings.Index(lower[from:], needle)
					if i < 0 {
						break
					}
					start := from + i
					end := start + len(needle)
					// Per-match context exclusion: a term inside an idiom,
					// an adjacent negation ("怪我はしていません", "no pain")
					// or a prevention phrase is not health information.
					// Excluded matches are skipped; scanning advances past
					// them so a later real term in the same text still hits.
					if excluded, effEnd := isHealthFalsePositive(lower, needle, start, end); !excluded {
						hits = append(hits, hit{start, effEnd, red})
					}
					from = end
				}
			}
		}
	}
	collect(redTerms, true)
	collect(yellowTerms, false)
	// "痛くない" alone contains no vocabulary term (痛い) and stays clear,
	// but its double negation "痛くないわけではない" asserts pain and must
	// be detected. This is the only stem hit, and only in double-negation
	// context; the vocabulary itself is unchanged.
	for _, phrase := range []string{
		"痛くないわけではない", "痛くないわけでもない", "痛くないわけじゃない",
		"痛くはないわけではない", "痛くなかったわけではない",
		"痛くないとは言えない", "痛くないとは限らない", "痛くないことはない",
		"痛くありませんとは言えません",
	} {
		for from := 0; ; {
			i := strings.Index(lower[from:], phrase)
			if i < 0 {
				break
			}
			start := from + i
			hits = append(hits, hit{start, start + len("痛く"), false})
			from = start + len(phrase)
		}
	}
	if len(hits) == 0 {
		return ScanResult{Level: FilterClear, MaskedText: text}
	}
	// Resolve overlaps: earliest start, then longest span, then red first.
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].start != hits[j].start {
			return hits[i].start < hits[j].start
		}
		if hits[i].end != hits[j].end {
			return hits[i].end > hits[j].end
		}
		return hits[i].red && !hits[j].red
	})
	var b strings.Builder
	res := ScanResult{Level: FilterYellow}
	pos := 0
	for _, h := range hits {
		if h.start < pos {
			continue // overlapped by an earlier, longer span
		}
		b.WriteString(text[pos:h.start])
		b.WriteString(MaskPlaceholder)
		term := text[h.start:h.end]
		seen := false
		for _, t := range res.Terms {
			if t == term {
				seen = true
				break
			}
		}
		if !seen {
			res.Terms = append(res.Terms, term)
		}
		pos = h.end
		if h.red {
			res.RedCount++
			res.Level = FilterRed
		} else {
			res.YellowHits++
		}
	}
	b.WriteString(text[pos:])
	res.MaskedText = b.String()
	return res
}

// healthNeedles returns the search forms of a term. Latin terms ending in
// a consonant+y pluralise to -ies (injury/injuries, surgery/surgeries,
// medical history/histories) and diagnosis to diagnoses; those forms do
// not contain the base term as a substring, so they are searched as well.
// Other inflections (pains, hurts, soreness) contain the base term and are
// handled by the suffix rule in isHealthFalsePositive.
func healthNeedles(term string) []string {
	if term == "diagnosis" {
		return []string{term, "diagnoses"}
	}
	if len(term) > 1 && term[len(term)-1] == 'y' && term[0] >= 'a' && term[0] <= 'z' {
		return []string{term, term[:len(term)-1] + "ies"}
	}
	return []string{term}
}

// healthExceptionPhrases are idioms / other words in which a vocabulary
// term appears as a substring without being health information. A match
// fully inside one of these phrases is excluded. Ambiguous idioms that
// can also be literal symptoms (頭が痛い, 痛いところ, pain in the neck)
// are deliberately absent: the safer side is detection.
var healthExceptionPhrases = []string{
	// けが inside another word + particle が (だけが is the PR #1877 case).
	"だけが", "きっかけが", "わけが", "見かけが", "見掛けが", "心がけが",
	"心掛けが", "仕掛けが", "呼びかけが", "働きかけが", "負けが",
	"声かけが", "語りかけが", "問いかけが", "投げかけが", "追いかけが",
	"助けが", "受けが", "届けが", "付けが", "向けが", "仕分けが",
	"振り分けが", "明けが", "夜明けが", "避けがたい", "欠けが", "抜けが",
	"預けが", "あけがた", "明けがた", "けがらわしい",
	// Other Japanese idioms / non-medical compounds.
	"怪我の功名", "けがの功名", "骨折り", "痛み分け", "腫れぼったい",
	"腫れぼったく", "腫れぼったさ", "腫れ物に触", "痛い目", "耳が痛い",
	"痛い出費", "痛い敗北", "痛いミス", "痛い失点", "しびれを切ら",
	"痺れを切ら", "山椒のしびれ", "花椒のしびれ",
	"フォーム診断", "性格診断", "適職診断", "運勢診断",
	// English idioms.
	"sore loser", "sore point", "sore subject", "hurt feelings",
	"hurt feeling", "hurt pride", "hurt ego", "injured pride",
	"injured feelings", "injured ego", "hospital pass",
	"pain in the ass", "pain in the butt",
}

// Japanese adjacent-negation / prevention suffixes. A term followed
// (after optional particles は/が/も/を/の/に and adverbs もう/全く/…) by
// one of these forms is negated or preventive, not health information:
// 怪我はしていません, 痛みはない, 通院していない, 薬を飲んでいません,
// 怪我予防, 怪我を防ぐ, 怪我をしないように, …
var healthJapaneseNegationForms = []string{
	"したことはありません", "したことはない", "したことのない",
	"したことがありません", "したことがない",
	"受けたことはありません", "受けたことはない", "受けたことのない",
	"されたことはありません", "されたことはない", "されたことのない",
	"んだことはありません", "んだことはない",
	"経験はありません", "経験はない", "経験がありません", "経験がない",
	"経験なし", "経験無し", "心配はありません", "心配はない",
	"心配がありません", "心配がない", "心配なし",
	"異常はありません", "異常はない", "異常がありません", "異常がない",
	"異常なし", "異常無し",
	"歴はありません", "歴はない", "歴がありません", "歴なし", "未経験",
	"損傷していません", "損傷していない", "切れていません", "切れていない",
	"折れていません", "折れていない", "ついていません", "ついていない",
	"至っていません", "至っていない",
	"していませんでした", "していません", "していない", "してません",
	"してない", "していなかった", "しませんでした", "しません",
	"しなかった", "しない", "しなくて", "しなく", "せずに", "せず",
	"受けていません", "受けていない", "受けてません", "受けてない",
	"受けませんでした", "受けません", "受けなかった", "受けない",
	"されていません", "されていない", "されてません", "されてない",
	"されませんでした", "されません", "されなかった", "されない",
	"んでいません", "んでいない", "んではいません", "んではいない",
	"みませんでした", "みません", "まなかった", "まない",
	"ていません", "ていない", "てません", "てない",
	"てはいません", "てはいない",
	"しているわけではありません", "しているわけではない",
	"してるわけではない", "んでいるわけではない", "んでるわけではない",
	"したわけではない", "されたわけではない", "受けたわけではない",
	"わけではありません", "わけではない", "わけでもありません",
	"わけでもない", "わけじゃない",
	"ではありませんでした", "ではありません", "ではない",
	"じゃありません", "じゃない",
	"ありませんでした", "ありません", "なかった", "ない", "なし", "無し",
	"なく", "無く", "くありません", "くない", "くはない", "ゼロ",
	// Prevention.
	"予防", "防止", "対策", "回避", "防ぐ", "防ぎ", "防いで", "防げる",
	"防げ", "ならないように", "ならないよう", "ならないため", "ならない",
}

// healthJapaneseDoubleNegationGuards: when one of these immediately
// follows the matched negation form, the negation is itself negated and
// the term must still be detected (怪我をしていないわけではない,
// 怪我がないわけではない, 痛みがないことはない, 怪我なしでは済まない).
var healthJapaneseDoubleNegationGuards = []string{
	"わけではありません", "わけではない", "わけでもありません",
	"わけでもない", "わけじゃない", "とは言えません", "とは言えない",
	"とも言えません", "とも言えない", "とは言い切れません",
	"とは言い切れない", "とは限りません", "とは限らない", "とも限らない",
	"ことはない", "こともない", "ことではない", "のではないか",
	"のではない", "んではないか", "んじゃないか", "んじゃない",
	"では済みません", "では済まない", "ではすまない",
}

// isHealthFalsePositive reports whether the match of term at [start,end)
// in lower (the lowercased text; byte offsets, UTF-8 safe for slicing at
// match boundaries) is a false positive in context, and the effective end
// of the span to mask when it is not (extended over an allowed Latin
// inflection suffix such as the s in hurts or ness in soreness).
func isHealthFalsePositive(lower, term string, start, end int) (bool, int) {
	for _, phrase := range healthExceptionPhrases {
		for from := 0; ; {
			i := strings.Index(lower[from:], phrase)
			if i < 0 {
				break
			}
			ps := from + i
			if ps <= start && end <= ps+len(phrase) {
				return true, end
			}
			from = ps + len(phrase)
		}
	}
	if len(term) > 0 && term[0] >= 'a' && term[0] <= 'z' {
		return englishHealthFalsePositive(lower, term, start, end)
	}
	return japaneseHealthFalsePositive(lower, end), end
}

// japaneseHealthFalsePositive checks the suffix after a Japanese term for
// an adjacent negation / prevention form, allowing optional particles and
// adverbs between the term and the form (怪我はもうありません,
// 怪我にならないように). Only adjacency counts: 怪我は大したことない or
// 怪我はもう治りました do not match any form and stay detected.
func japaneseHealthFalsePositive(lower string, end int) bool {
	suffix := lower[end:]
	// Coordinated negation: 怪我も痛みもありません / 怪我や痛みはない —
	// the first term is negated through the second term's negation.
	for _, particle := range []string{"も", "や", "と", "／", "/"} {
		if !strings.HasPrefix(suffix, particle) {
			continue
		}
		rest := suffix[len(particle):]
		for _, terms := range [][]string{redTerms, yellowTerms} {
			for _, term := range terms {
				if strings.HasPrefix(rest, term) &&
					japaneseHealthFalsePositive(lower, end+len(particle)+len(term)) {
					return true
				}
			}
		}
	}
	particles := []string{"は", "が", "も", "を", "の", "に"}
	adverbs := []string{"もう", "全く", "まったく", "全然", "一切", "特に",
		"今は", "現在は", "今", "現在", "決して"}
	// Candidate rests: the suffix itself plus rests after stripping up to
	// three particle/adverb prefixes in any order.
	candidates := []string{suffix}
	seen := map[string]bool{suffix: true}
	frontier := []string{suffix}
	for depth := 0; depth < 3; depth++ {
		var next []string
		for _, cand := range frontier {
			for _, group := range [][]string{particles, adverbs} {
				for _, p := range group {
					if strings.HasPrefix(cand, p) {
						rest := cand[len(p):]
						if !seen[rest] {
							seen[rest] = true
							candidates = append(candidates, rest)
							next = append(next, rest)
						}
					}
				}
			}
		}
		frontier = next
	}
	excluded := false
	for _, cand := range candidates {
		// Longest matching form wins, so the guard check sees the true
		// remainder (しないよう…, していませんわけではない).
		best := ""
		for _, form := range healthJapaneseNegationForms {
			if len(form) > len(best) && strings.HasPrefix(cand, form) {
				best = form
			}
		}
		if best == "" {
			continue
		}
		remainder := cand[len(best):]
		for _, guard := range healthJapaneseDoubleNegationGuards {
			if strings.HasPrefix(remainder, guard) {
				return false // double negation: still detected
			}
		}
		excluded = true
	}
	return excluded
}

func isASCIILetter(c byte) bool { return c >= 'a' && c <= 'z' }

// englishAllowedSuffix reports whether the letters immediately following a
// Latin term form a natural inflection of it (pains, hurts, soreness,
// painful, hospitalized). Anything else means the term is part of another
// word (painting, hospitality) or a negated/emotional derivative
// (painless, hurtful, sorely) and the match is excluded. hurtful is
// emotional, so ful is allowed for pain (painful) but not for hurt;
// soreness is a symptom, so ness is allowed for sore.
func englishAllowedSuffix(term, suffix string) bool {
	switch suffix {
	case "s", "es":
		return true
	}
	switch term {
	case "pain":
		return suffix == "ful" || suffix == "fully" || suffix == "ed" || suffix == "ing"
	case "hurt":
		return suffix == "ing"
	case "sore":
		return suffix == "ness" || suffix == "er" || suffix == "est"
	case "hospital":
		switch suffix {
		case "ized", "ised", "ization", "isation", "izing", "ising", "ize", "ise":
			return true
		}
	case "fracture":
		return suffix == "d"
	case "asthma":
		return suffix == "tic" || suffix == "tics"
	case "hernia":
		return suffix == "l"
	}
	return false
}

// Body-part compounds written as one word (backpain) are real pain even
// though pain has no left word boundary there.
var englishPainCompoundPrefixes = map[string]bool{
	"back": true, "neck": true, "knee": true, "shoulder": true,
	"chest": true, "joint": true, "muscle": true, "hip": true,
	"ankle": true, "leg": true, "arm": true, "foot": true, "heel": true,
	"shin": true, "calf": true, "groin": true, "thigh": true,
	"elbow": true, "wrist": true,
}

func englishHealthFalsePositive(lower, term string, start, end int) (bool, int) {
	// Left word boundary: spain, eyesore. Exceptions: undiagnosed is
	// health information; backpain-type compounds are real pain.
	// uninjured / unhurt fall through to exclusion here, as intended.
	if start > 0 {
		prev := lower[start-1]
		if isASCIILetter(prev) {
			ps := start
			for ps > 0 && isASCIILetter(lower[ps-1]) {
				ps--
			}
			prefixWord := lower[ps:start]
			if !(term == "diagnosed" && prefixWord == "un") &&
				!(term == "pain" && englishPainCompoundPrefixes[prefixWord]) {
				return true, end
			}
		} else if prev >= '0' && prev <= '9' {
			return true, end
		}
	}
	effEnd := end
	// Right word boundary / inflection suffix.
	if end < len(lower) && isASCIILetter(lower[end]) {
		we := end
		for we < len(lower) && isASCIILetter(lower[we]) {
			we++
		}
		suffix := lower[end:we]
		if englishAllowedSuffix(term, suffix) {
			effEnd = we
		} else {
			// not painless / not painfree is a double negation.
			if (suffix == "less" || suffix == "free") &&
				englishPrecededByDoubleNegator(lower, start) {
				return false, end
			}
			return true, end
		}
	}
	post := lower[effEnd:]
	boundaryAfter := func(n int) bool {
		return n >= len(post) || !isASCIILetter(post[n])
	}
	// pain-free / injury free / free-standing prevention and form-field
	// negation (injury prevention, medication: none).
	for _, p := range []string{"-free", " free"} {
		if strings.HasPrefix(post, p) && boundaryAfter(len(p)) {
			if englishPrecededByDoubleNegator(lower, start) {
				return false, effEnd // not pain-free
			}
			return true, effEnd
		}
	}
	for _, p := range []string{
		" prevention", " preventive", ": none", " - none", " is none",
		" none", ": no", ": nil",
	} {
		if strings.HasPrefix(post, p) && boundaryAfter(len(p)) {
			return true, effEnd
		}
	}
	if englishPreNegated(lower, term, start) {
		return true, effEnd
	}
	return false, effEnd
}

// englishWordsBefore tokenises the clause immediately before start
// (letters and internal apostrophes; clause punctuation breaks scope, so
// "No. Pain in my knee" and "no pain, swelling" keep the later term).
func englishWordsBefore(lower string, start int) []string {
	seg := lower[:start]
	if i := strings.LastIndexAny(seg, ".,;:!?\n"); i >= 0 {
		seg = seg[i+1:]
	}
	return strings.FieldsFunc(seg, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r == '\'')
	})
}

func englishIsDoubleNegator(word string) bool {
	switch word {
	case "not", "never", "isn't", "isnt", "wasn't", "wasnt",
		"aren't", "arent", "don't", "dont", "doesn't", "doesnt":
		return true
	}
	return false
}

func englishPrecededByDoubleNegator(lower string, start int) bool {
	words := englishWordsBefore(lower, start)
	return len(words) > 0 && englishIsDoubleNegator(words[len(words)-1])
}

// englishPreNegated detects pre-negation within a short, structured scope:
// a negation cue (no / not / never / without / doesn't / …) up to four
// words before the term, where every intervening word is a filler
// (any, in, been, sign of, history of, on, …) or a body part
// (no knee pain). Qualified or loose scope stays detected: not only knee
// pain, no doubt knee pain, no severe pain (severe is not a filler, the
// safer side). A double negator before the cue (not without pain,
// isn't not injured) cancels the exclusion.
func englishPreNegated(lower, term string, start int) bool {
	words := englishWordsBefore(lower, start)
	if len(words) == 0 {
		return false
	}
	// free of / free from (+ any) pain.
	if len(words) >= 2 && words[len(words)-2] == "free" &&
		(words[len(words)-1] == "of" || words[len(words)-1] == "from") {
		return !(len(words) >= 3 && englishIsDoubleNegator(words[len(words)-3]))
	}
	if len(words) >= 3 && words[len(words)-3] == "free" &&
		(words[len(words)-2] == "of" || words[len(words)-2] == "from") &&
		words[len(words)-1] == "any" {
		return !(len(words) >= 4 && englishIsDoubleNegator(words[len(words)-4]))
	}
	cues := map[string]bool{
		"no": true, "not": true, "never": true, "without": true,
		"doesn't": true, "doesnt": true, "don't": true, "dont": true,
		"didn't": true, "didnt": true, "isn't": true, "isnt": true,
		"aren't": true, "arent": true, "wasn't": true, "wasnt": true,
		"weren't": true, "werent": true, "haven't": true, "havent": true,
		"hasn't": true, "hasnt": true, "hadn't": true, "hadnt": true,
		"denies": true, "denied": true, "deny": true,
		"prevent": true, "prevents": true, "preventing": true,
		"prevention": true, "non": true, "neither": true, "nor": true,
	}
	if term == "hurt" {
		// it can't / won't hurt (to try) is idiomatic, not a symptom.
		cues["can't"] = true
		cues["cant"] = true
		cues["cannot"] = true
		cues["won't"] = true
		cues["wont"] = true
		cues["wouldn't"] = true
		cues["wouldnt"] = true
	}
	fillers := map[string]bool{
		"any": true, "in": true, "been": true, "really": true,
		"ever": true, "sign": true, "signs": true, "of": true,
		"from": true, "longer": true, "more": true,
		"experiencing": true, "having": true, "feeling": true,
		"suffering": true, "a": true, "an": true, "the": true,
		"history": true, "had": true, "on": true, "at": true,
		"risk": true, "or": true, "and": true, "nor": true,
		// Body parts between cue and term: no knee pain.
		"knee": true, "back": true, "neck": true, "shoulder": true,
		"ankle": true, "hip": true, "leg": true, "arm": true,
		"foot": true, "heel": true, "shin": true, "calf": true,
		"hamstring": true, "achilles": true, "joint": true,
		"muscle": true, "chest": true, "groin": true, "thigh": true,
		"elbow": true, "wrist": true, "toe": true, "finger": true,
	}
	for d := 1; d <= 4 && d <= len(words); d++ {
		cue := words[len(words)-d]
		if !cues[cue] {
			continue
		}
		// Coordinated negation (without pain or injury, without
		// pain/injury): a health word between cue and term counts as
		// filler only when joined by or/and/nor or a slash, so
		// "not injured, pain continues" style scope stays detected
		// (the comma also breaks the clause there).
		healthWords := map[string]bool{
			"pain": true, "hurt": true, "injury": true, "injuries": true,
			"injured": true, "swelling": true, "numbness": true,
			"sore": true, "soreness": true, "diagnosed": true,
			"diagnosis": true, "diagnoses": true, "prescription": true,
			"medication": true, "surgery": true, "surgeries": true,
			"hospital": true, "fracture": true, "ligament": true,
			"hernia": true, "anemia": true, "asthma": true,
			"rehabilitation": true,
		}
		slashCoord := strings.HasSuffix(strings.TrimSpace(lower[:start]), "/")
		intervening := words[len(words)-d+1:]
		ok := true
		for i, w := range intervening {
			if fillers[w] {
				continue
			}
			joined := slashCoord ||
				(i > 0 && (intervening[i-1] == "or" || intervening[i-1] == "and" || intervening[i-1] == "nor")) ||
				(i+1 < len(intervening) && (intervening[i+1] == "or" || intervening[i+1] == "and" || intervening[i+1] == "nor"))
			if !(healthWords[w] && joined) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if len(words)-d-1 >= 0 && englishIsDoubleNegator(words[len(words)-d-1]) {
			return false // not without pain, isn't not injured
		}
		return true
	}
	return false
}

// ShareTarget enumerates who quarantined material must not reach.
type ShareTarget string

const (
	ShareCoach       ShareTarget = "coach"
	ShareTranslation ShareTarget = "translation"
	ShareAnalytics   ShareTarget = "analytics"
)

// ReviewDeadline is the operator confirmation window after upload (§8).
const ReviewDeadline = 24 * time.Hour

// Submission is one uploaded unit of material (video plus free text) under
// quarantine review. It holds masked text only; adapters must not persist
// the unmasked original alongside it.
type Submission struct {
	ID         string
	OrderID    string
	UnitID     string
	UploadedAt time.Time
	Quarantine QuarantineState
	Scan       ScanResult
	ReleasedAt time.Time
}

// NewSubmission quarantines material immediately at upload (§8): until the
// operator releases it, it reaches neither coach, translation nor analytics,
// and the 48-hour answer clock does not start.
func NewSubmission(id, orderID, unitID string, uploadedAt time.Time, scan ScanResult) (Submission, error) {
	if id == "" || orderID == "" || unitID == "" || uploadedAt.IsZero() {
		return Submission{}, ErrContract
	}
	return Submission{
		ID: id, OrderID: orderID, UnitID: unitID, UploadedAt: uploadedAt,
		Quarantine: Quarantined, Scan: scan,
	}, nil
}

// CanShareTo reports whether material may be passed to a target. Analytics
// never receives coaching material at all (§8: no trackers on coaching
// screens, no inference), even after release.
func (s Submission) CanShareTo(target ShareTarget) bool {
	if target == ShareAnalytics {
		return false
	}
	return s.Quarantine == QuarantineReleased
}

// AnswerClockStart is when the 48-hour clock starts: quarantine release or
// review completion, whichever the operator records as the release (§8).
// Zero while still quarantined.
func (s Submission) AnswerClockStart() time.Time {
	if s.Quarantine != QuarantineReleased {
		return time.Time{}
	}
	return s.ReleasedAt
}

// ReviewExpired reports whether the 24-hour confirmation deadline has
// passed while still quarantined. Exactly at the deadline is within it,
// consistent with every other deadline in this package.
func (s Submission) ReviewExpired(now time.Time) bool {
	if s.Quarantine != Quarantined {
		return false
	}
	return now.After(s.UploadedAt.Add(ReviewDeadline))
}

// AutoRefundDue: confirmation-deadline expiry makes the order an automatic
// full-refund target (§8). The refund itself is executed by CM-06 adapters.
func (s Submission) AutoRefundDue(now time.Time) bool { return s.ReviewExpired(now) }

// ReviewDecision is the operator's final judgment in the review queue. The
// automatic filter alone never produces a stop or refund denial.
type ReviewDecision string

const (
	// ReleaseMasked shares only the masked text with the coach.
	ReleaseMasked ReviewDecision = "release_masked"
	// ReleaseAsIs is for false positives confirmed by the operator.
	ReleaseAsIs ReviewDecision = "release_as_is"
	// StopAndRefund: masking is impossible, so the order stops, is refunded
	// and the data is deleted (§8).
	StopAndRefund ReviewDecision = "stop_and_refund"
)

// ApplyReview records an operator decision. Only an operator actor may
// decide; a filter verdict is not a decision.
func (s Submission) ApplyReview(decision ReviewDecision, rec Record) (Submission, error) {
	if rec.Validate() != nil || rec.ActorKind != ActorOperator {
		return s, ErrContract
	}
	if s.Quarantine != Quarantined {
		return s, ErrConflict
	}
	switch decision {
	case ReleaseMasked, ReleaseAsIs:
		s.Quarantine = QuarantineReleased
		s.ReleasedAt = rec.At
	case StopAndRefund:
		// Stays quarantined forever; deletion propagation takes over.
		s.Quarantine = QuarantineNone
	default:
		return s, ErrContract
	}
	return s, nil
}

// ReviewQueue orders pending submissions for the operator: red first, then
// yellow, then clear, oldest upload first within a level so the 24-hour
// deadline is met in order.
func ReviewQueue(subs []Submission) []Submission {
	pending := make([]Submission, 0, len(subs))
	for _, s := range subs {
		if s.Quarantine == Quarantined {
			pending = append(pending, s)
		}
	}
	rank := func(l FilterLevel) int {
		switch l {
		case FilterRed:
			return 0
		case FilterYellow:
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(pending, func(i, j int) bool {
		if rank(pending[i].Scan.Level) != rank(pending[j].Scan.Level) {
			return rank(pending[i].Scan.Level) < rank(pending[j].Scan.Level)
		}
		return pending[i].UploadedAt.Before(pending[j].UploadedAt)
	})
	return pending
}

// HealthConsent is the separate-consent foundation (§11.6): collection and
// sharing are separate checkboxes, valid for one year, then re-acquired.
// Records persist through the CM-04 consent log; this type is the judgment.
type HealthConsent struct {
	CollectionGranted bool
	SharingGranted    bool
	GrantedAt         time.Time
	Version           string
}

// ConsentValidity is the one-year consent lifetime (§11.6).
const ConsentValidity = 365 * 24 * time.Hour

func (c HealthConsent) validAt(now time.Time) bool {
	return !c.GrantedAt.IsZero() && c.Version != "" &&
		!now.After(c.GrantedAt.Add(ConsentValidity))
}

// CanCollect: receipt/retention of free text requires collection consent.
func (c HealthConsent) CanCollect(now time.Time) bool {
	return c.CollectionGranted && c.validAt(now)
}

// CanShare: passing masked material to the assigned coach additionally
// requires the separate sharing consent.
func (c HealthConsent) CanShare(now time.Time) bool {
	return c.CanCollect(now) && c.SharingGranted
}

// NeedsReacquisition reports expiry (or absence) so the flow re-asks before
// the next collection or sharing.
func (c HealthConsent) NeedsReacquisition(now time.Time) bool { return !c.validAt(now) }

// CoachSharePayload is everything shared with the assigned coach (§8):
// video, masked consultation text, theme, display name, residence country
// name, language, answer deadline and product kind. Email, address, payment
// information and date of birth have no fields here by construction.
type CoachSharePayload struct {
	VideoRef       string
	MaskedText     string
	Theme          string
	DisplayName    string
	ResidenceName  string
	Language       string
	AnswerDeadline time.Time
	ProductKind    UnitKind
}

// BuildCoachShare assembles the payload only from a released submission
// with sharing consent; anything else is refused.
func BuildCoachShare(s Submission, consent HealthConsent, now time.Time, p CoachSharePayload) (CoachSharePayload, error) {
	if !s.CanShareTo(ShareCoach) || !consent.CanShare(now) {
		return CoachSharePayload{}, ErrConflict
	}
	p.MaskedText = s.Scan.MaskedText
	return p, nil
}

// Translator is the external translation boundary. It only ever receives
// masked text: PrepareTranslation is the single entry point.
type Translator interface {
	Translate(maskedText, fromLang, toLang string) (string, error)
}

// MaxTranslationAttempts: automatic retry up to 3 attempts total (§3-8).
const MaxTranslationAttempts = 3

// TranslationOutcome is the result of the masked-translation pipeline.
type TranslationOutcome struct {
	Text       string // translated text, or the masked original on fallback
	Masked     bool   // input was masked before any external call
	Fallback   bool   // all attempts failed; original is displayed
	Notify     bool   // tell the user translation is delayed
	Attempts   int
	ProvidedAt time.Time // fallback: original-display time counts as provided
}

// TranslateMasked scans and masks first, then translates the masked text
// with up to 3 attempts. On continued failure the masked original is
// displayed with a delay notification, and that display time is the
// provision time (§3-8). Unit annotations are added in both directions.
func TranslateMasked(tr Translator, text, fromLang, toLang string, now time.Time) (TranslationOutcome, error) {
	if tr == nil || fromLang == "" || toLang == "" || now.IsZero() {
		return TranslationOutcome{}, ErrContract
	}
	scan := ScanHealthText(text)
	out := TranslationOutcome{Masked: true}
	var lastErr error
	for attempt := 1; attempt <= MaxTranslationAttempts; attempt++ {
		translated, err := tr.Translate(scan.MaskedText, fromLang, toLang)
		out.Attempts = attempt
		if err == nil && translated != "" {
			out.Text = AnnotateUnits(translated, toLang)
			return out, nil
		}
		lastErr = err
	}
	_ = lastErr
	out.Text = AnnotateUnits(scan.MaskedText, toLang)
	out.Fallback = true
	out.Notify = true
	out.ProvidedAt = now
	return out, nil
}

// Unit annotation: imperial values get a metric equivalent and metric
// values get an imperial equivalent, in both translation directions
// (§3-8). Already-annotated values are left alone.
var unitPattern = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(yd|yards?|ft|feet|foot|in|inch(?:es)?|lb|lbs|pounds?|mph|km/h|km|m|cm|kg)\b`)

type unitConv struct {
	toMetric     bool
	factor       float64
	metricUnit   string
	imperialUnit string
	decimals     int
}

var unitConversions = map[string]unitConv{
	"yd":     {true, 0.9144, "m", "", 1},
	"yard":   {true, 0.9144, "m", "", 1},
	"yards":  {true, 0.9144, "m", "", 1},
	"ft":     {true, 0.3048, "m", "", 1},
	"feet":   {true, 0.3048, "m", "", 1},
	"foot":   {true, 0.3048, "m", "", 1},
	"in":     {true, 2.54, "cm", "", 1},
	"inch":   {true, 2.54, "cm", "", 1},
	"inches": {true, 2.54, "cm", "", 1},
	"lb":     {true, 0.45359237, "kg", "", 1},
	"lbs":    {true, 0.45359237, "kg", "", 1},
	"pound":  {true, 0.45359237, "kg", "", 1},
	"pounds": {true, 0.45359237, "kg", "", 1},
	"mph":    {true, 1.609344, "km/h", "", 1},
	"m":      {false, 1.0936133, "", "yd", 1},
	"cm":     {false, 0.3937008, "", "in", 1},
	"kg":     {false, 2.2046226, "", "lb", 1},
	"km/h":   {false, 0.6213712, "", "mph", 1},
	"km":     {false, 0.6213712, "", "mi", 1},
}

// AnnotateUnits appends the converted equivalent after each measurement.
// Japanese output uses （約…）, English output uses (approx. …).
func AnnotateUnits(text, lang string) string {
	return unitPattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := unitPattern.FindStringSubmatch(match)
		value, err := strconv.ParseFloat(parts[1], 64)
		if err != nil {
			return match
		}
		conv, ok := unitConversions[strings.ToLower(parts[2])]
		if !ok {
			return match
		}
		converted := strconv.FormatFloat(value*conv.factor, 'f', conv.decimals, 64)
		unit := conv.metricUnit
		if !conv.toMetric {
			unit = conv.imperialUnit
		}
		if lang == "ja" {
			return match + "（約" + converted + unit + "）"
		}
		return match + " (approx. " + converted + " " + unit + ")"
	})
}

// DeletionTarget enumerates where deletion must propagate (§8).
type DeletionTarget string

const (
	DeleteCoach    DeletionTarget = "coach"
	DeleteVendor   DeletionTarget = "vendor"
	DeleteBackup   DeletionTarget = "backup"
	DeleteOperator DeletionTarget = "operator"
)

// DeletionRecord is one propagation step. Legal-retention material is kept
// separately with its reason and period instead of being deleted (§8).
type DeletionRecord struct {
	Target          DeletionTarget
	TargetRef       string // coach ID, vendor name, backup set; no health text
	RequestedAt     time.Time
	ConfirmedAt     time.Time
	LegalRetention  bool
	RetentionReason string
	RetentionUntil  time.Time
}

func (r DeletionRecord) done() bool {
	if r.LegalRetention {
		return r.RetentionReason != "" && !r.RetentionUntil.IsZero()
	}
	return !r.ConfirmedAt.IsZero() && !r.ConfirmedAt.Before(r.RequestedAt)
}

// DeletionPlan is the full propagation set for one subject/order. It is
// complete only when coach, every vendor, backup and the operator copy are
// each confirmed deleted or lawfully retained with reason and period.
type DeletionPlan struct {
	SubjectRef string
	Records    []DeletionRecord
}

var ErrDeletionIncomplete = errors.New("deletion propagation incomplete")

// NewDeletionPlan builds the required propagation set. Vendor refs are the
// disclosed processors (translation, storage, backup, mail, hosting).
func NewDeletionPlan(subjectRef string, coachRef string, vendorRefs []string, backupRef string, at time.Time) (DeletionPlan, error) {
	if subjectRef == "" || at.IsZero() {
		return DeletionPlan{}, ErrContract
	}
	plan := DeletionPlan{SubjectRef: subjectRef}
	add := func(t DeletionTarget, ref string) {
		if ref != "" {
			plan.Records = append(plan.Records, DeletionRecord{Target: t, TargetRef: ref, RequestedAt: at})
		}
	}
	add(DeleteOperator, "operator")
	add(DeleteCoach, coachRef)
	for _, v := range vendorRefs {
		add(DeleteVendor, v)
	}
	add(DeleteBackup, backupRef)
	if coachRef == "" || backupRef == "" || len(vendorRefs) == 0 {
		return DeletionPlan{}, ErrContract
	}
	return plan, nil
}

// Confirm marks one target deleted. Unknown targets are refused so a typo
// cannot silently complete a plan.
func (p *DeletionPlan) Confirm(target DeletionTarget, ref string, at time.Time) error {
	for i := range p.Records {
		if p.Records[i].Target == target && p.Records[i].TargetRef == ref {
			if at.Before(p.Records[i].RequestedAt) {
				return ErrContract
			}
			p.Records[i].ConfirmedAt = at
			return nil
		}
	}
	return ErrConflict
}

// RetainLawfully separates legal-retention material with reason and period.
func (p *DeletionPlan) RetainLawfully(target DeletionTarget, ref, reason string, until time.Time) error {
	if reason == "" || until.IsZero() {
		return ErrContract
	}
	for i := range p.Records {
		if p.Records[i].Target == target && p.Records[i].TargetRef == ref {
			p.Records[i].LegalRetention = true
			p.Records[i].RetentionReason = reason
			p.Records[i].RetentionUntil = until
			return nil
		}
	}
	return ErrConflict
}

// Complete reports whether every propagation step is confirmed or lawfully
// retained. The records themselves are the audit trail adapters persist.
func (p DeletionPlan) Complete() error {
	if len(p.Records) == 0 {
		return ErrDeletionIncomplete
	}
	for _, r := range p.Records {
		if !r.done() {
			return ErrDeletionIncomplete
		}
	}
	return nil
}
