package httpx

import (
	"testing"
	"time"
)

// 集約の判定: 最初の1件は即時、窓内は保留、窓明けの次は保留件数を併記して即時。
func TestOperatorNoticeAggregatorWindow(t *testing.T) {
	var a operatorNoticeAggregator
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if send, agg := a.decide(now, operatorNoticeInquiry, false); !send || agg != 0 {
		t.Fatalf("first = %v,%d want true,0", send, agg)
	}
	for i := 0; i < 3; i++ {
		if send, _ := a.decide(now.Add(time.Minute), operatorNoticeInquiry, false); send {
			t.Fatalf("within window %d sent, want held", i)
		}
	}
	// 種類が違えば窓も別。
	if send, _ := a.decide(now.Add(time.Minute), operatorNoticeReport, false); !send {
		t.Fatal("report first held, want sent")
	}
	// 窓明けの次は保留3件を併記して送る。
	if send, agg := a.decide(now.Add(16*time.Minute), operatorNoticeInquiry, false); !send || agg != 3 {
		t.Fatalf("after window = %v,%d want true,3", send, agg)
	}
}

// tickの集約送信: 窓を過ぎた保留分だけを1回取り出し、再tickでは出ない。
func TestOperatorNoticeAggregatorFlush(t *testing.T) {
	var a operatorNoticeAggregator
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	a.decide(now, operatorNoticeReport, false)
	a.decide(now.Add(time.Minute), operatorNoticeReport, false)
	a.decide(now.Add(2*time.Minute), operatorNoticeReport, false)
	if due := a.flushDue(now.Add(10 * time.Minute)); len(due) != 0 {
		t.Fatalf("flush within window = %v, want empty", due)
	}
	due := a.flushDue(now.Add(16 * time.Minute))
	if due[operatorNoticeReport] != 2 {
		t.Fatalf("flush = %v, want report:2", due)
	}
	if due := a.flushDue(now.Add(17 * time.Minute)); len(due) != 0 {
		t.Fatalf("second flush = %v, want empty", due)
	}
}

// 全体天井: 60通/24時間に達したら保留し、24時間過ぎて空けば集約で送れる。
// 緊急分は天井到達後も即時送信する。
func TestOperatorNoticeAggregatorCeiling(t *testing.T) {
	var a operatorNoticeAggregator
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for i := 0; i < operatorNoticeDailyCeiling; i++ {
		at := now.Add(time.Duration(i) * operatorNoticeAggregateWindow)
		kind := operatorNoticeInquiry
		if i%2 == 1 {
			kind = operatorNoticeReport
		}
		if send, _ := a.decide(at, kind, false); !send {
			t.Fatalf("send %d held before ceiling", i)
		}
	}
	after := now.Add(time.Duration(operatorNoticeDailyCeiling) * operatorNoticeAggregateWindow)
	if send, _ := a.decide(after, operatorNoticeInquiry, false); send {
		t.Fatal("sent beyond ceiling, want held")
	}
	if send, _ := a.decide(after, operatorNoticeReport, true); !send {
		t.Fatal("urgent held by ceiling, want sent")
	}
	// 最後の送信から24時間過ぎれば天井が空き、保留分を集約で出せる。
	due := a.flushDue(after.Add(24*time.Hour + time.Minute))
	if due[operatorNoticeInquiry] != 1 {
		t.Fatalf("flush after ceiling window = %v, want inquiry:1", due)
	}
}

// 送信失敗分は保留に戻り、集約で再送できる。
func TestOperatorNoticeAggregatorHoldBack(t *testing.T) {
	var a operatorNoticeAggregator
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	a.decide(now, operatorNoticeInquiry, false)
	a.holdBack(operatorNoticeInquiry, 1)
	if due := a.flushDue(now.Add(16 * time.Minute)); due[operatorNoticeInquiry] != 1 {
		t.Fatalf("flush after holdBack = %v, want inquiry:1", due)
	}
}
