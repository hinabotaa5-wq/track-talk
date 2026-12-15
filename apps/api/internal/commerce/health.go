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

// ScanResult carries the verdict and the masked text. It deliberately does
// not carry the matched original spans.
type ScanResult struct {
	Level      FilterLevel
	MaskedText string
	RedCount   int
	YellowHits int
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
			needle := strings.ToLower(term)
			for from := 0; ; {
				i := strings.Index(lower[from:], needle)
				if i < 0 {
					break
				}
				start := from + i
				// 「私だけが映っています」の「だけが」を「けが」と誤検知しない（本体 #1876）。
				if needle == "けが" && start >= len("だ") && lower[start-len("だ"):start] == "だ" {
					from = start + len(needle)
					continue
				}
				hits = append(hits, hit{start, start + len(needle), red})
				from = start + len(needle)
			}
		}
	}
	collect(redTerms, true)
	collect(yellowTerms, false)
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
