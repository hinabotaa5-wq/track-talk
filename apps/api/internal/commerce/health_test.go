package commerce

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var healthBase = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

func operatorRecord(at time.Time) Record {
	return Record{ID: "rec-1", IdempotencyKey: "k-1", ReasonCode: "health_review",
		ActorKind: ActorOperator, ActorID: "operator", At: at}
}

// Test item 1: quarantine blocks coach, translation and analytics; the
// 48-hour clock starts only at release; analytics never receives material.
func TestQuarantineBlocksSharing(t *testing.T) {
	sub, err := NewSubmission("s1", "o1", "u1", healthBase, ScanHealthText("スタートの姿勢を見てください"))
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []ShareTarget{ShareCoach, ShareTranslation, ShareAnalytics} {
		if sub.CanShareTo(target) {
			t.Fatalf("quarantined submission shared to %s", target)
		}
	}
	if !sub.AnswerClockStart().IsZero() {
		t.Fatal("48h clock started before release")
	}
	released, err := sub.ApplyReview(ReleaseMasked, operatorRecord(healthBase.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if !released.CanShareTo(ShareCoach) || !released.CanShareTo(ShareTranslation) {
		t.Fatal("released submission not shareable to coach/translation")
	}
	if released.CanShareTo(ShareAnalytics) {
		t.Fatal("analytics received coaching material")
	}
	if !released.AnswerClockStart().Equal(healthBase.Add(time.Hour)) {
		t.Fatal("48h clock start is not the release time")
	}
	// A filter verdict is not a decision: non-operator actors cannot release.
	if _, err := sub.ApplyReview(ReleaseMasked, Record{
		ID: "r", IdempotencyKey: "k", ReasonCode: "x",
		ActorKind: ActorSystem, ActorID: "filter", At: healthBase,
	}); err == nil {
		t.Fatal("system/filter actor released quarantine")
	}
}

// Test item 2: 24-hour confirmation deadline; exactly at it is within,
// past it is an automatic-refund target.
func TestReviewDeadlineAutoRefund(t *testing.T) {
	sub, _ := NewSubmission("s1", "o1", "u1", healthBase, ScanHealthText("フォーム相談"))
	if sub.AutoRefundDue(healthBase.Add(ReviewDeadline)) {
		t.Fatal("exactly at 24h treated as expired")
	}
	if !sub.AutoRefundDue(healthBase.Add(ReviewDeadline + time.Second)) {
		t.Fatal("past 24h not an automatic-refund target")
	}
	released, _ := sub.ApplyReview(ReleaseAsIs, operatorRecord(healthBase.Add(time.Hour)))
	if released.AutoRefundDue(healthBase.Add(48 * time.Hour)) {
		t.Fatal("released submission became refund target")
	}
}

type fakeTranslator struct {
	inputs   []string
	failures int
}

func (f *fakeTranslator) Translate(masked, from, to string) (string, error) {
	f.inputs = append(f.inputs, masked)
	if f.failures > 0 {
		f.failures--
		return "", errors.New("upstream unavailable")
	}
	return "translated: " + masked, nil
}

// Test item 3: masking happens before translation; the translator never
// sees the original health terms, in either language.
func TestMaskingBeforeTranslation(t *testing.T) {
	tr := &fakeTranslator{}
	out, err := TranslateMasked(tr, "膝の痛みと骨折の診断について、スタートを見て", "ja", "en", healthBase)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.inputs) != 1 {
		t.Fatalf("translator calls = %d", len(tr.inputs))
	}
	for _, term := range []string{"痛み", "骨折", "診断"} {
		if strings.Contains(tr.inputs[0], term) {
			t.Fatalf("unmasked term %q reached translator: %q", term, tr.inputs[0])
		}
	}
	if !strings.Contains(tr.inputs[0], MaskPlaceholder) || !out.Masked {
		t.Fatal("masked placeholder missing")
	}
	scan := ScanHealthText("I was diagnosed and take medication, my knee pain")
	if scan.Level != FilterRed || scan.RedCount != 2 || scan.YellowHits != 1 {
		t.Fatalf("scan = %+v", scan)
	}
	if got := ScanHealthText("スタートの前傾を直したい"); got.Level != FilterClear {
		t.Fatalf("clear text flagged: %+v", got)
	}
	if got := ScanHealthText("少し sore です"); got.Level != FilterYellow {
		t.Fatalf("yellow text = %+v", got)
	}
}

// Test item 4: 3 failed attempts fall back to the masked original with a
// notification, and the original-display time counts as provided.
func TestTranslationFallbackAfterThreeAttempts(t *testing.T) {
	tr := &fakeTranslator{failures: 99}
	out, err := TranslateMasked(tr, "スタートを見て", "ja", "en", healthBase)
	if err != nil {
		t.Fatal(err)
	}
	if out.Attempts != 3 || len(tr.inputs) != 3 {
		t.Fatalf("attempts = %d calls = %d", out.Attempts, len(tr.inputs))
	}
	if !out.Fallback || !out.Notify {
		t.Fatal("fallback/notification flags missing")
	}
	if !out.ProvidedAt.Equal(healthBase) {
		t.Fatal("provided time is not original-display time")
	}
	// Success on the third attempt is not a fallback.
	tr2 := &fakeTranslator{failures: 2}
	out2, _ := TranslateMasked(tr2, "スタートを見て", "ja", "en", healthBase)
	if out2.Fallback || out2.Attempts != 3 {
		t.Fatalf("third-attempt success = %+v", out2)
	}
}

// Test item 5: unit annotation in both directions.
func TestUnitAnnotationBothDirections(t *testing.T) {
	ja := AnnotateUnits("10 yd and 180 lb at 20 mph", "ja")
	for _, want := range []string{"10 yd（約9.1m）", "180 lb（約81.6kg）", "20 mph（約32.2km/h）"} {
		if !strings.Contains(ja, want) {
			t.Fatalf("ja annotation missing %q in %q", want, ja)
		}
	}
	en := AnnotateUnits("100 m in 10 cm steps, 70 kg, 36 km/h", "en")
	for _, want := range []string{"100 m (approx. 109.4 yd)", "70 kg (approx. 154.3 lb)", "36 km/h (approx. 22.4 mph)"} {
		if !strings.Contains(en, want) {
			t.Fatalf("en annotation missing %q in %q", want, en)
		}
	}
	if got := AnnotateUnits("no measurements here", "en"); got != "no measurements here" {
		t.Fatalf("plain text changed: %q", got)
	}
}

// Test item 6: deletion propagates to coach, vendors and backup, is
// recorded per target, and lawful retention is separated with reason/period.
func TestDeletionPropagation(t *testing.T) {
	plan, err := NewDeletionPlan("order-1", "coach-1",
		[]string{"translation-vendor", "storage-vendor"}, "backup-2026-12", healthBase)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Complete() == nil {
		t.Fatal("plan complete before any confirmation")
	}
	at := healthBase.Add(time.Hour)
	for _, c := range []struct {
		target DeletionTarget
		ref    string
	}{
		{DeleteOperator, "operator"},
		{DeleteCoach, "coach-1"},
		{DeleteVendor, "translation-vendor"},
		{DeleteVendor, "storage-vendor"},
	} {
		if err := plan.Confirm(c.target, c.ref, at); err != nil {
			t.Fatal(err)
		}
	}
	if plan.Complete() == nil {
		t.Fatal("plan complete before backup confirmation")
	}
	if err := plan.Confirm(DeleteBackup, "backup-2026-12", at); err != nil {
		t.Fatal(err)
	}
	if err := plan.Complete(); err != nil {
		t.Fatalf("plan not complete: %v", err)
	}
	if err := plan.Confirm(DeleteCoach, "unknown-coach", at); err == nil {
		t.Fatal("unknown target confirmed")
	}
	// Lawful retention completes a step only with reason and period.
	plan2, _ := NewDeletionPlan("order-2", "coach-1", []string{"v"}, "b", healthBase)
	if err := plan2.RetainLawfully(DeleteBackup, "b", "", healthBase); err == nil {
		t.Fatal("retention without reason accepted")
	}
	if err := plan2.RetainLawfully(DeleteBackup, "b", "tax records", healthBase.AddDate(7, 0, 0)); err != nil {
		t.Fatal(err)
	}
}

// Separate consent: collection and sharing are distinct, one-year validity.
func TestSeparateConsentAndExpiry(t *testing.T) {
	collectionOnly := HealthConsent{CollectionGranted: true, GrantedAt: healthBase, Version: "v1"}
	if !collectionOnly.CanCollect(healthBase) || collectionOnly.CanShare(healthBase) {
		t.Fatal("collection-only consent allowed sharing")
	}
	both := HealthConsent{CollectionGranted: true, SharingGranted: true, GrantedAt: healthBase, Version: "v1"}
	if !both.CanShare(healthBase.Add(ConsentValidity)) {
		t.Fatal("consent expired exactly at one year")
	}
	expired := healthBase.Add(ConsentValidity + time.Second)
	if both.CanShare(expired) || !both.NeedsReacquisition(expired) {
		t.Fatal("expired consent still usable")
	}
	// Coach payload requires release plus sharing consent, masked text only.
	sub, _ := NewSubmission("s1", "o1", "u1", healthBase, ScanHealthText("痛みがあります"))
	if _, err := BuildCoachShare(sub, both, healthBase, CoachSharePayload{}); err == nil {
		t.Fatal("quarantined submission built coach payload")
	}
	released, _ := sub.ApplyReview(ReleaseMasked, operatorRecord(healthBase))
	payload, err := BuildCoachShare(released, both, healthBase, CoachSharePayload{DisplayName: "athlete"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload.MaskedText, "痛み") {
		t.Fatalf("coach payload unmasked: %q", payload.MaskedText)
	}
	if _, err := BuildCoachShare(released, collectionOnly, healthBase, CoachSharePayload{}); err == nil {
		t.Fatal("payload built without sharing consent")
	}
}

// Review queue: red before yellow before clear, oldest first in a level.
func TestReviewQueueOrder(t *testing.T) {
	mk := func(id, text string, at time.Time) Submission {
		s, _ := NewSubmission(id, "o", "u", at, ScanHealthText(text))
		return s
	}
	queue := ReviewQueue([]Submission{
		mk("clear", "フォーム相談", healthBase),
		mk("yellow", "痛み", healthBase),
		mk("red-late", "骨折", healthBase.Add(time.Hour)),
		mk("red-early", "診断", healthBase),
	})
	want := []string{"red-early", "red-late", "yellow", "clear"}
	for i, id := range want {
		if queue[i].ID != id {
			t.Fatalf("queue[%d] = %s, want %s", i, queue[i].ID, id)
		}
	}
}

// 「だけが」の「けが」を健康情報と誤検知しない（本体 #1876）。本物の「けが」は引き続き検知する。
func TestHealthMaskingDakeGaFalsePositive(t *testing.T) {
	if got := ScanHealthText("私だけが映っています"); got.Level != FilterClear || got.MaskedText != "私だけが映っています" {
		t.Fatalf("だけが false positive: %+v", got)
	}
	if got := ScanHealthText("けがをしました"); got.Level != FilterYellow || !strings.Contains(got.MaskedText, MaskPlaceholder) {
		t.Fatalf("real けが not detected: %+v", got)
	}
	if got := ScanHealthText("足首のけがが痛い"); got.Level != FilterYellow || got.YellowHits != 2 {
		t.Fatalf("けが+痛い = %+v", got)
	}
}

// False-positive exclusions (issue #1883): idioms / other words containing
// a term, adjacent Japanese negation and prevention, English word
// boundaries and pre-negation must stay clear with the text unchanged.
func TestHealthFalsePositiveExclusions(t *testing.T) {
	clear := []string{
		// Japanese exception phrases (term inside another word/idiom).
		"私だけが映っています",
		"走るきっかけが欲しいです",
		"わけがわかりません",
		"見かけが変わりました",
		"心がけが大事です",
		"仕掛けが面白いです",
		"呼びかけが届きました",
		"働きかけが効きました",
		"負けが込んでいます",
		"あけがたに走りました",
		"フォーム診断を受けたいです",
		"腫れぼったい顔です",
		"痛い目に遭いました",
		"耳が痛い話です",
		"助けが必要です",
		"怪我の功名ですね",
		"骨折り損でした",
		"しびれを切らして待ちました",
		"性格診断をしました",
		"腫れ物に触るような扱いです",
		"痛み分けに終わりました",
		"避けがたい事情です",
		"夜明けが近いです",
		"声かけが大事です",
		"仕分けが終わりました",
		// Japanese adjacent negation.
		"怪我はしていません",
		"怪我はしていないです",
		"怪我はしません",
		"怪我をしなかったです",
		"怪我なしです",
		"怪我はありません",
		"怪我はないです",
		"怪我がありません",
		"怪我もありません",
		"痛みはないです",
		"痛みなしです",
		"痛みはありません",
		"通院はしていません",
		"入院はしていません",
		"薬を飲んでいません",
		"骨折していません",
		"骨折はしていません",
		"手術は受けていません",
		"診断されたことはありません",
		"入院したことはありません",
		"怪我をしたことはありません",
		"違和感はありません",
		"腫れはありません",
		"腫れていません",
		"しびれていません",
		"痛みはもうありません",
		"怪我は全くありません",
		"リハビリはしていません",
		"服薬していません",
		"処方はありません",
		"ヘルニアではありません",
		"怪我ではありません",
		"痛いわけではないです",
		"怪我歴なしです",
		"入院未経験です",
		"薬を飲んだことはありません",
		"診断は受けていません",
		"病名はついていません",
		"靭帯は切れていません",
		"怪我も痛みもありません",
		"怪我や痛みはないです",
		// Japanese prevention.
		"怪我予防のストレッチです",
		"怪我防止に気をつけています",
		"怪我を防ぐためのフォームです",
		"怪我をしないように気をつけています",
		"怪我をしないために対策しています",
		"骨折予防について知りたいです",
		"怪我にならないように走ります",
		"怪我をせずに完走しました",
		// English word boundaries / derivatives.
		"I am painting today",
		"I visited Spain",
		"Thank you for your hospitality",
		"That was a hurtful comment",
		"It is painless now",
		"I am uninjured",
		"He is a sore loser",
		"Those are hurt feelings",
		"It was a hospital pass",
		"It is sorely needed",
		"That building is an eyesore",
		// English pre-negation / free / prevention.
		"I have no pain",
		"I am not injured",
		"I was never injured",
		"I run without pain",
		"I run without injury",
		"It doesn't hurt",
		"There is no injury",
		"I am pain-free",
		"I am injury-free",
		"I am free of pain",
		"I have no knee pain",
		"I have never been injured",
		"I am not in pain",
		"Injury prevention is important",
		"I have no sign of injury",
		"I am not on medication",
		"I have no medical history",
		"I run without any pain",
		"It never hurts",
		"No pains at all",
		"I run without pain or injury",
		"I have neither pain nor injury",
		"Medication: none",
	}
	for _, text := range clear {
		got := ScanHealthText(text)
		if got.Level != FilterClear || got.MaskedText != text ||
			got.RedCount != 0 || got.YellowHits != 0 {
			t.Errorf("clear case %q: got %+v, want clear and unchanged", text, got)
		}
	}
}

// Real health cases must still be detected and masked, including double
// negations and texts mixing an excluded match with a real one.
func TestHealthRealCasesStillDetected(t *testing.T) {
	cases := []struct {
		text  string
		level FilterLevel
	}{
		// Japanese real cases.
		{"怪我をしました", FilterYellow},
		{"足首のけがが痛い", FilterYellow},
		{"膝が痛い", FilterYellow},
		{"骨折しました", FilterRed},
		{"診断されました", FilterRed},
		{"通院しています", FilterRed},
		{"薬を飲んでいます", FilterRed},
		{"痛みがあります", FilterYellow},
		{"入院しています", FilterRed},
		{"手術を受けました", FilterRed},
		{"リハビリ中です", FilterRed},
		{"しびれがあります", FilterYellow},
		{"医師に診断されました", FilterRed},
		// Japanese double negation must still be detected.
		{"怪我をしていないわけではない", FilterYellow},
		{"痛くないわけではない", FilterYellow},
		{"怪我がないわけではない", FilterYellow},
		{"痛みがないわけでもない", FilterYellow},
		// Excluded match plus a real one in the same text.
		{"怪我はしていないが膝が痛い", FilterYellow},
		{"怪我はないけど腫れている", FilterYellow},
		{"骨折はしていませんが痛みがあります", FilterYellow},
		{"フォーム診断ではなく医師の診断です", FilterRed},
		{"私だけが映っていて膝が痛いです", FilterYellow},
		// English real cases, incl. inflection suffixes.
		{"My knee pain is bad", FilterYellow},
		{"I was diagnosed", FilterRed},
		{"I take medication", FilterRed},
		{"I injured my ankle", FilterYellow},
		{"It hurts when I run", FilterYellow},
		{"I have soreness in my calf", FilterYellow},
		{"I have pains in my legs", FilterYellow},
		{"I have injuries", FilterYellow},
		{"I had surgeries", FilterRed},
		{"I received diagnoses", FilterRed},
		{"My knee is painful", FilterYellow},
		{"My knee is hurting", FilterYellow},
		{"I was hospitalized", FilterRed},
		{"I have backpain", FilterYellow},
		{"My condition is undiagnosed", FilterRed},
		{"I went for a hospital visit", FilterRed},
		{"My medical history is long", FilterRed},
		{"I have a fracture", FilterRed},
		{"Pain in my knee", FilterYellow},
		{"I have a sore throat", FilterYellow},
		{"I hurt my knee", FilterYellow},
		// English double negation / qualified scope stays detected.
		{"I am not without pain", FilterYellow},
		{"I am not pain-free", FilterYellow},
		{"I have no pain but swelling", FilterYellow},
		{"I have not only knee pain but stiffness", FilterYellow},
	}
	for _, tc := range cases {
		got := ScanHealthText(tc.text)
		if got.Level != tc.level {
			t.Errorf("detected case %q: level = %s, want %s (%+v)",
				tc.text, got.Level, tc.level, got)
		}
		if !strings.Contains(got.MaskedText, MaskPlaceholder) {
			t.Errorf("detected case %q: masked text %q has no placeholder",
				tc.text, got.MaskedText)
		}
	}
}

// Issue #1931: dictionary / context-exclusion / normalisation fixes.
// Boundary decisions (2026-12-17): muscle soreness passes, a bare
// 違和感 passes (body-part co-occurrence only), a past injury stated as
// healed/returned/over passes, hypotheticals pass, third-person health
// information is detected. Two pre-existing cases changed under these
// decisions: 違和感があります and 怪我はもう治りました are now clear.
func TestHealthIssue1931(t *testing.T) {
	clear := []string{
		"接地に違和感があります",
		"フォームに違和感があるので見てください",
		"スパイクに違和感があります",
		"Could you give me a form diagnosis?",
		"My biggest pain point is the first three steps",
		"The track is next to a hospital",
		"I work at a hospital and run after my shift",
		"I am not taking any medication",
		"I do not take medication",
		"I have never taken medication for running",
		"No pain, swelling, or injury",
		"怪我などしていません",
		"特に痛いところはありません",
		"怪我をした経験はありません",
		"怪我を避けるためにフォームを直したいです",
		"怪我しにくい接地を教えてください",
		"耳の痛い指摘も歓迎します",
		"この敗北は痛いですが、次に活かしたいです",
		"That false start was painful to watch",
		"How do I avoid hamstring injuries?",
		"Zero injuries this season is my goal",
		"病院の隣にある競技場で撮影しました",
		"薬指の位置が気になります",
		"No pain, no gain",
		"脚が鉛のように重いです",
		"筋肉痛があります",
		"My muscles are sore after training",
		"脚の張りが取れません",
		"My legs feel tight today",
		"生理周期に合わせて練習量を調整しています",
		"アイシングをしてから寝ています",
		"膝サポーターを着けて走っています",
		"I wear a knee brace when I sprint",
		"もし怪我をしたらどうすればいいですか",
		"怪我をしない走り方を教えてください",
		"違和感があります",
		"3年前に骨折しましたが今は完治しています",
		"怪我明けのスタートを見てください",
		"怪我はもう治りました",
	}
	for _, text := range clear {
		got := ScanHealthText(text)
		if got.Level != FilterClear || got.MaskedText != text ||
			got.RedCount != 0 || got.YellowHits != 0 {
			t.Errorf("clear case %q: got %+v, want clear and unchanged", text, got)
		}
	}
	detected := []string{
		"膝が痛くて全力で走れません",
		"走ると膝が痛かったです",
		"腰痛があって前傾が保てません",
		"頭痛がひどくて練習を休みました",
		"先週、肉離れをしました",
		"足首を捻挫してから接地が怖いです",
		"病院に行って診てもらいました",
		"整形外科でレントゲンを撮りました",
		"ケガをして走れません",
		"膝がいたいです",
		"ｹｶﾞをして走れません",
		"膝に違和感があります",
		"I sprained my ankle last month",
		"I pulled my hamstring",
		"I tore my ACL last year",
		"I am in physical therapy",
		"My doctor told me to rest",
		"I have diabetes",
		"My knee aches when I sprint",
		"My hammy is acting up again",
		"My knee flared up after practice",
		"I take painkillers before races",
		"膝のMRIを撮りました",
		"友達が骨折して大会に出られません",
		"妊娠中です",
		"無月経で婦人科に通っています",
		"生理痛がひどいです",
		"膝が痛いときは休んだ方がいいですか",
		"My throat is sore",
	}
	for _, text := range detected {
		got := ScanHealthText(text)
		if got.Level == FilterClear {
			t.Errorf("detected case %q: got clear (%+v)", text, got)
		}
		if !strings.Contains(got.MaskedText, MaskPlaceholder) {
			t.Errorf("detected case %q: masked text %q has no placeholder",
				text, got.MaskedText)
		}
	}
	// Normalisation masks only the original span and keeps the original
	// spelling in Terms.
	got := ScanHealthText("ｹｶﾞをして走れません")
	if got.MaskedText != MaskPlaceholder+"をして走れません" {
		t.Errorf("half-width kana masked text = %q", got.MaskedText)
	}
	if len(got.Terms) != 1 || got.Terms[0] != "ｹｶﾞ" {
		t.Errorf("half-width kana terms = %v", got.Terms)
	}
	got = ScanHealthText("ケガをして走れません")
	if got.MaskedText != MaskPlaceholder+"をして走れません" ||
		len(got.Terms) != 1 || got.Terms[0] != "ケガ" {
		t.Errorf("katakana case = %+v", got)
	}
}

func TestHealthAmbiguousItaiKega(t *testing.T) {
	for _, tc := range []struct {
		text  string
		level FilterLevel
		terms string
	}{
		{"もっと速く走っていたいです", FilterClear, ""},
		{"ずっと上位にいたい", FilterClear, ""},
		{"練習を続けていたかった", FilterClear, ""},
		{"かけがえのない存在", FilterClear, ""},
		{"見ていたい", FilterClear, ""},
		{"続けていたくて", FilterClear, ""},
		{"笑顔でいたい", FilterClear, ""},
		{"上位にいたかった", FilterClear, ""},
		{"ここにいたい", FilterClear, ""},
		{"ここいたい", FilterClear, ""},
		{"言いたいことがあります", FilterClear, ""},
		{"会いたくて", FilterClear, ""},
		{"買いたかった", FilterClear, ""},
		{"使いたい", FilterClear, ""},
		{"笑いたい", FilterClear, ""},
		{"いいたい", FilterClear, ""},
		{"あいたい", FilterClear, ""},
		{"つかいたい", FilterClear, ""},
		{"本をかいたい", FilterClear, ""},
		{"膝がいたくない", FilterClear, ""},
		{"いたくなかった", FilterClear, ""},
		{"言いたくない", FilterClear, ""},
		{"耳がいたい話", FilterClear, ""},
		{"いたいほど嬉しい", FilterClear, ""},
		{"いたく感動しました", FilterClear, ""},
		{"病院の先生ではなくコーチに聞きたい", FilterClear, ""},
		{"フォームの癖を治療したい", FilterClear, ""},
		{"スパイクのピンが故障した", FilterClear, ""},
		{"けが明けです", FilterClear, ""},
		{"膝がいたい", FilterYellow, ""},
		{"ひざがいたいです", FilterYellow, ""},
		{"足首がいたくて走れません", FilterYellow, ""},
		{"腰がいたかった", FilterYellow, ""},
		{"頭がいたい", FilterYellow, ""},
		{"あたまいたい", FilterYellow, ""},
		{"おなかいたい", FilterYellow, ""},
		{"せなかいたい", FilterYellow, ""},
		{"膝いたい", FilterYellow, ""},
		{"関節いたい", FilterYellow, ""},
		{"筋肉いたい", FilterYellow, ""},
		{"傷いたい", FilterYellow, ""},
		{"右膝の内側がいたい", FilterYellow, ""},
		{"いたいです、走れません", FilterYellow, ""},
		{"いたくて走れない", FilterYellow, ""},
		{"走るといたい", FilterYellow, ""},
		{"曲げると足首がいたい", FilterYellow, ""},
		{"膝がいたくないわけではない", FilterYellow, ""},
		{"けがをしました", FilterYellow, ""},
		{"ケガをして走れません", FilterYellow, ""},
		{"足首のけがが痛い", FilterYellow, ""},
		{"けがが治りません", FilterYellow, ""},
		{"病院の先生に診てもらいました", FilterRed, ""},
		{"膝を治療したい", FilterRed, ""},
		{"故障中です", FilterYellow, ""},
		{"膝が故障した", FilterYellow, ""},
		{"もっと速く走っていたいけど膝がいたい", FilterYellow, "いたい"},
		{"かけがえのない仲間と走りたいが、けがをしました", FilterYellow, "けが"},
		{"病院の先生ではなく病院で診断されました", FilterRed, "病院,診断"},
		{"フォームの癖を治療したいし、膝も治療中です", FilterRed, "治療"},
		{"スパイクのピンが故障して、膝がいたい", FilterYellow, "いたい"},
		{"しびれていたい", FilterYellow, "しびれ"},
	} {
		r := ScanHealthText(tc.text)
		if r.Level != tc.level || (r.MaskedText == tc.text) != (tc.level == FilterClear) || tc.level == FilterClear && r.YellowHits+r.RedCount != 0 {
			t.Errorf("%s: %+v", tc.text, r)
		}
		if tc.terms != "" && (strings.Join(r.Terms, ",") != tc.terms || r.YellowHits+r.RedCount != len(r.Terms) || tc.level == FilterRed && r.YellowHits != 0) {
			t.Errorf("%s: %+v", tc.text, r)
		}
	}
}
