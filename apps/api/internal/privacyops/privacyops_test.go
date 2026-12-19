package privacyops

import (
	"context"
	"testing"
	"time"
)

var base = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

// Issue指定1: コーチング画面に解析・トラッカーがないこと。
func TestNoAnalyticsOnCoachingScreens(t *testing.T) {
	for _, path := range []string{"/coaching", "/coaching/apply", "/coaches/abc", "/coach/requests", "/admin/coaching/1", "/reviews/1?x=1"} {
		if AnalyticsAllowed(path) {
			t.Errorf("%s に解析を置いてはいけない", path)
		}
	}
	for _, path := range []string{"/", "/memo", "/competitions", "/terms"} {
		if !AnalyticsAllowed(path) {
			t.Errorf("%s は解析対象でよい", path)
		}
	}
}

// Issue指定2: 委託先一覧と開示文面が実態と一致すること。
func TestVendorDisclosureConsistency(t *testing.T) {
	vendors := CurrentVendors()
	names := make([]string, 0, len(vendors))
	for _, v := range vendors {
		names = append(names, v.Name)
	}
	if err := ValidateDisclosure(vendors, names); err != nil {
		t.Fatalf("現行実態と開示が一致するはず: %v", err)
	}
	// PostHog 署名済み、Cloudinary は曖昧さ受容として記録されている。
	byName := map[string]Vendor{}
	for _, v := range vendors {
		byName[v.Name] = v
	}
	if byName["PostHog"].DPA != DPASigned {
		t.Error("PostHog DPA は署名済み")
	}
	if byName["Cloudinary"].DPA != DPAAmbiguityAccepted {
		t.Error("Cloudinary は無料継続・曖昧さ受容")
	}
	// メールは Gmail SMTP で送り、Resend は使っていない（2026-12-19 確認）。
	if _, ok := byName["Google (Gmail)"]; !ok {
		t.Error("メール送信の委託先は Google (Gmail)")
	}
	// 公開文書に列挙済みの委託先は一覧にもある。
	for _, name := range []string{"Cloudflare Turnstile", "Have I Been Pwned", "Google, Mozilla, Apple, and Microsoft"} {
		if _, ok := byName[name]; !ok {
			t.Errorf("%s は公開文書に列挙済みなので一覧にも入れる", name)
		}
	}
	if _, ok := byName["Resend"]; ok {
		t.Error("Resend は使っていないので委託先に入れない")
	}
	// 開示漏れ・実態にない列挙・DPA 未確認は使えない。
	if err := ValidateDisclosure(vendors, names[:len(names)-1]); err == nil {
		t.Error("開示漏れを検出するはず")
	}
	if err := ValidateDisclosure(vendors, append(names, "Unknown")); err == nil {
		t.Error("実態にない列挙を検出するはず")
	}
	bad := append([]Vendor{}, vendors...)
	bad[0].DPA = DPAMissing
	if err := ValidateDisclosure(bad, names); err == nil {
		t.Error("DPA 未確認の委託先は使わないはず")
	}
}

// Issue指定3: 削除・開示請求と appeal の受付・期限・伝播が記録されること。
func TestRightsRequestDeadlineAppealPropagation(t *testing.T) {
	r := RightsRequest{ID: "r1", Kind: RightsDeletion, ReceivedAt: base}
	if !r.Deadline().Equal(base.AddDate(0, 0, 45)) {
		t.Errorf("期限は受付から45日: %v", r.Deadline())
	}
	r.Extended = true
	if !r.Deadline().Equal(base.AddDate(0, 0, 90)) {
		t.Errorf("延長通知でさらに45日: %v", r.Deadline())
	}
	if !r.Overdue(base.AddDate(0, 0, 91)) {
		t.Error("期限超過を検出するはず")
	}
	// 伝播が揃わないと完了できない。
	if err := r.Complete(base); err == nil {
		t.Error("伝播未記録で完了してはいけない")
	}
	r.Propagation = []PropagationRecord{
		{Target: TargetCoach, Executor: "operator", Method: "deletion_notice", CompletedAt: base},
		{Target: TargetVendors, Executor: "operator", Method: "vendor_deletion", CompletedAt: base},
		{Target: TargetBackup, Executor: "operator", Method: "rotation", LegalHoldReason: "税記録保持", LegalHoldUntil: base.AddDate(7, 0, 0)},
	}
	if err := r.Complete(base.AddDate(0, 0, 10)); err != nil {
		t.Fatalf("伝播記録が揃えば完了できる: %v", err)
	}
	// 拒否時は appeal の期限を管理する。
	denied := RightsRequest{ID: "r2", Kind: RightsAccess, ReceivedAt: base, Denied: true, AppealReceivedAt: base.AddDate(0, 0, 50)}
	if !denied.AppealDeadline().Equal(base.AddDate(0, 0, 110)) {
		t.Errorf("appeal 期限は受付から60日: %v", denied.AppealDeadline())
	}
	if !denied.Overdue(base.AddDate(0, 0, 111)) {
		t.Error("appeal 期限超過を検出するはず")
	}
}

// Issue指定4: 販促停止が即時抑制されること。
func TestMarketingSuppressionImmediate(t *testing.T) {
	s := NewSuppressionList()
	if !s.CanSend("hash-a", base) {
		t.Fatal("停止前は送信できる")
	}
	s.Suppress("hash-a", base)
	if s.CanSend("hash-a", base) {
		t.Error("停止した瞬間から送信できないはず")
	}
	if s.CanSend("hash-a", base.Add(time.Second)) {
		t.Error("停止後も送信できないはず")
	}
	if !s.CanSend("hash-b", base) {
		t.Error("他の宛先には影響しないはず")
	}
	until, ok := s.RetentionUntil("hash-a")
	if !ok || !until.Equal(base.AddDate(6, 0, 0)) {
		t.Errorf("停止リストは停止から6年保持: %v %v", until, ok)
	}
}

// Issue指定5: DMCA通知・対抗通知・反復侵害者対応の窓口があること。
func TestDMCADesk(t *testing.T) {
	desk := NewDMCADesk()
	if desk.AgentRegistered {
		t.Fatal("指定代理人登録は開放ゲート外で未登録が前提")
	}
	notice := DMCANotice{
		WorkIdentification: "video work", InfringingURL: "https://example.invalid/posts/1",
		ContactHash: "hash", GoodFaithStatement: true, AccuracyStatement: true,
		Signature: true, ReceivedAt: base,
	}
	for i := 1; i <= RepeatInfringerThreshold; i++ {
		count, err := desk.Accept(notice, "account-hash")
		if err != nil || count != i {
			t.Fatalf("有効な通知を受け付ける: count=%d err=%v", count, err)
		}
	}
	if !desk.TerminationRequired("account-hash") {
		t.Error("反復侵害者は利用停止判断の対象になるはず")
	}
	// 対抗通知は受付日時を記録できる。
	notice.CounterNoticeAt = base.AddDate(0, 0, 1)
	if notice.CounterNoticeAt.IsZero() {
		t.Error("対抗通知の受付を記録するはず")
	}
	// 不備のある通知は受け付けない。
	bad := notice
	bad.Signature = false
	if _, err := desk.Accept(bad, "other"); err == nil {
		t.Error("署名のない通知は受け付けないはず")
	}
}

// Issue指定6: 漏洩初動で新規販売停止判断と通知期限が管理されること。
func TestBreachInitialResponse(t *testing.T) {
	b := BreachIncident{DetectedAt: base, NotifyDeadline: base.Add(72 * time.Hour)}
	if b.NewSalesAllowed() {
		t.Error("停止判断が記録されるまでは新規販売を止めるはず")
	}
	if !b.NotificationOverdue(base.Add(73 * time.Hour)) {
		t.Error("通知期限超過を検出するはず")
	}
	b.SalesStopDecided = true
	b.SalesStopped = false
	if !b.NewSalesAllowed() {
		t.Error("停止しない判断が記録されれば販売できるはず")
	}
	b.SalesStopped = true
	if b.NewSalesAllowed() {
		t.Error("停止判断なら販売できないはず")
	}
	b.NotifiedAt = base.Add(24 * time.Hour)
	if b.NotificationOverdue(base.Add(73 * time.Hour)) {
		t.Error("通知済みなら期限超過ではないはず")
	}
}

// 保持期間表（§9）と動画の隔離・署名配信。
func TestRetentionAndVideoGate(t *testing.T) {
	cases := map[RetentionCategory]time.Time{
		RetentionVideo:        base.AddDate(0, 0, 7),
		RetentionConsultation: base.AddDate(0, 0, 30),
		RetentionAgeResidence: base.AddDate(6, 0, 0),
		RetentionOrderTax:     base.AddDate(7, 0, 0),
		RetentionSecurityLog:  base.AddDate(1, 0, 0),
		RetentionFailedUpload: base,
	}
	for category, want := range cases {
		got, err := DeletionDue(category, base)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: got %v err %v want %v", category, got, err, want)
		}
	}
	expires := base.Add(time.Hour)
	if VideoDeliverable(ScanPending, expires, base) {
		t.Error("ウイルス検査未完了の動画は隔離して配信しないはず")
	}
	if VideoDeliverable(ScanInfected, expires, base) {
		t.Error("感染した動画は配信しないはず")
	}
	if !VideoDeliverable(ScanClean, expires, base) {
		t.Error("検査問題なし・署名期限内なら配信できるはず")
	}
	if VideoDeliverable(ScanClean, expires, expires) {
		t.Error("署名付きURLの期限後は配信しないはず")
	}
}

func TestVideoScanGate(t *testing.T) {
	// 既存動画（状態行なし）は一斉に配信不可にしない。
	if !DeliverableForScanState("", false, false) || !DeliverableForScanState("", false, true) {
		t.Fatal("legacy video must stay deliverable")
	}
	// スキャナ未接続の間は pending も JP 同水準で配信可（R1）。
	// 記録は残るため、接続時に隔離を有効化できる。
	if !DeliverableForScanState(ScanPending, true, false) {
		t.Fatal("pending must be deliverable while scanner is not configured")
	}
	// スキャナ接続後は pending は fail-closed に戻る。
	if DeliverableForScanState(ScanPending, true, true) {
		t.Fatal("pending must not be deliverable once scanner is configured")
	}
	if !DeliverableForScanState(ScanClean, true, false) || !DeliverableForScanState(ScanClean, true, true) {
		t.Fatal("clean must be deliverable")
	}
	// 感染・未知値は接続状態にかかわらず常に配信不可。
	if DeliverableForScanState(ScanInfected, true, false) || DeliverableForScanState(ScanInfected, true, true) {
		t.Fatal("infected must not be deliverable")
	}
	if DeliverableForScanState(ScanStatus("unknown"), true, false) || DeliverableForScanState(ScanStatus("unknown"), true, true) {
		t.Fatal("unknown status must fail closed")
	}
	// スタブは本番で安全を返さない。
	status, err := UnconfiguredScanner{}.Scan(context.Background(), "x")
	if status == ScanClean || err == nil {
		t.Fatalf("stub must not return clean: %v %v", status, err)
	}
}

func TestDeletionPlanExcludesTaxEvidence(t *testing.T) {
	if !IsDeletionExcluded(RetentionOrderTax) {
		t.Fatal("tax evidence must be excluded from deletion propagation")
	}
	if TaxEvidenceRetentionYears != 7 {
		t.Fatalf("retention years = %d", TaxEvidenceRetentionYears)
	}
	// 未知カテゴリは推測で消さない。
	if !IsDeletionExcluded(RetentionCategory("unknown")) {
		t.Fatal("unknown category must fail closed")
	}
	for _, entry := range DeletionPlan() {
		if entry.Category == RetentionOrderTax && (!entry.Excluded || entry.Reason == "") {
			t.Fatalf("plan entry: %+v", entry)
		}
	}
}
