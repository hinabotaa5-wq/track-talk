package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/jackc/pgx/v5"
)

// 取引条件の通知(フリーランス保護法3条)。運営者がフォーム添削とその追加質問をコーチに委託するたびに、
// その案件の9項目を、引き受ける前の打診の画面に出し、引き受けたら書き留め(coach_work_orders)、
// 同時にコーチのお知らせへ宛先付きで届けて、届けた記録を残す(coach_work_order_deliveries)。
// 公正取引委員会の Q&A(Q41)で認められている、受信者を特定した送信(アプリのメッセージ機能・URL の記載)に寄せるため。
// 弁護士の回答で「利用規約への同意だけでは足りず、案件ごとの明示が要る」とされたため。
// サポートプランはコーチが販売者なので、ここには入れない(要否は弁護士の回答 Q9 を待つ)。

// 通知の文面の版。文面を変えたら上げる。書き留めた通知は、そのときの版のまま残る。
// 4: お知らせ(ベル)の文面を「依頼が届いた」の1行だけにし、9項目の全文は依頼の画面にだけ出す形にした(本体 #609)。
// 5: 極短文面(本体 #625)。委託者・受託者は役割表示のみで個人名を出さない。3条の9要素は8行にまとめる(支払期日と支払方法は「支払」1行)。
// 7: 表示名を「1回プラン」から「スタンダードプラン」に改めた(本体 #1007)。
// 8: 表示名から「プラン」を外し「スタンダード」とした(本体 #1018)。
// 9: 返却後の確認質問への補足1回を、レビューの内容行に書き戻した(本体 #1181)。
// 10: コーチ報酬の繰り越しを累積型から「1回まで(翌々月15日に金額にかかわらず支払う)」に戻した(本体 #1501)。
// 11: 海外コーチ向けに英語の通知を追加し、支払期限を「翌月15日と完了30日目の早い方」にした。国内文面は不変。
// 12: 無料の確認質問の廃止に合わせ、レビューの内容行から補足1回の文を外した(本体 #1883)。既存の書き留めは当時の版のまま。
// 13: 海外コーチ向け通知に、適用される Terms of Engagement と Coach Contract Addendum
// (米国居住顧客の依頼)の版を明記する行を追加し、運営者名にローマ字を併記した。
// あわせて GB コーチの報酬行に英ポンド概算（表示レート ¥210 = £1、参考値）を追加した。
// 国内・米ドル文面は不変。
const workOrderTermsVersion = 13

// operatorName は Web の operatorName と同じ運営者名。両者を一致させること。
const operatorName = "中窪日向"

// operatorNameEn は英語の work order で併記するローマ字（Web の operatorNameEn と同じ）。
const operatorNameEn = "Hinata Nakakubo"

type workOrderItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type workOrderTerms struct {
	Items       []workOrderItem `json:"items"`
	AmountYen   int32           `json:"amount_yen"`
	DeliverBy   time.Time       `json:"deliver_by"`
	PaymentDue  time.Time       `json:"payment_due"`
	ConsignedAt time.Time       `json:"consigned_at"`
}

func jstDateTime(t time.Time) string {
	return t.In(jst.Zone).Format("2006年1月2日 15:04")
}

// payoutDate は、deliverBy までに確定した報酬を支払う日(日本時間の翌月15日)。
// 3,000円未満で繰り越したとき(1回まで)の支払日は翌々月15日で、「支払」行の文面で示す。
func payoutDate(deliverBy time.Time) time.Time {
	local := deliverBy.In(jst.Zone)
	return time.Date(local.Year(), local.Month()+1, 15, 0, 0, 0, 0, jst.Zone)
}

// overseasPayoutDate は海外コーチ向け通知の期限上限。納期の月の翌月15日と納期から30日後の早い方。
func overseasPayoutDate(deliverBy time.Time) time.Time {
	local := deliverBy.In(jst.Zone)
	nextMonth15 := time.Date(local.Year(), local.Month()+1, 15, 0, 0, 0, 0, jst.Zone)
	plus30 := local.AddDate(0, 0, 30)
	if plus30.Before(nextMonth15) {
		return plus30
	}
	return nextMonth15
}

// workOrderPaymentShort は、3条の明示の「支払期日」と「支払方法」を1行にまとめた極短文面(本体 #625)。
const workOrderPaymentShort = "月末締・翌月15日、¥3,000未満は繰越1回まで（翌々月15日に全額）。Stripe→登録口座、手数料運営負担。未登録分は登録後の支払日"

// buildWorkOrderTerms は、委託の内容から極短の8行を作る(本体 #625)。個人名は入れない。consignedAt は引き受けた時(打診中は今)。
func buildWorkOrderTerms(work string, amount int32, deliverBy, consignedAt time.Time) workOrderTerms {
	due := payoutDate(deliverBy)
	return workOrderTerms{
		AmountYen:   amount,
		DeliverBy:   deliverBy,
		PaymentDue:  due,
		ConsignedAt: consignedAt,
		Items: []workOrderItem{
			{"委託", "TrackTalk運営者／受託: 担当コーチ"},
			{"日", jstDateTime(consignedAt)},
			{"内容", work},
			{"期限", jstDateTime(deliverBy)},
			{"場所", "この画面"},
			{"検査", "なし（送信で受領）"},
			{"報酬", fmt.Sprintf("¥%d", amount)},
			{"支払", workOrderPaymentShort},
		},
	}
}

func jstEnglishDateTime(t time.Time) string {
	return t.In(jst.Zone).Format("2006-01-02 15:04 JST")
}

// overseasCoachForWorkOrder は既存の coach_profiles から国と氏名を読む。名前が空なら空のまま返し、表示側の既定（Coach）に任せる。
// 読み取り失敗時は国内扱いを返し、個別の委託処理は止めない。
func overseasCoachForWorkOrder(ctx context.Context, q *db.Queries, coachID uuid.UUID) (countryCode, coachName string, found bool) {
	cp, err := q.GetCoachProfile(ctx, coachID)
	if err != nil {
		return "", "", false
	}
	countryCode = cp.CountryCode
	coachName = cp.Name
	return countryCode, coachName, true
}

func buildOverseasWorkOrderTerms(work string, amount int32, deliverBy, consignedAt time.Time, countryCode, coachName string) workOrderTerms {
	currency := "USD"
	if countryCode == "GB" {
		currency = "GBP"
	}
	payment := fmt.Sprintf("Via Wise to your own Wise account, in %s. Paid no later than the earlier of the 15th of the month following completion and 30 days after you submit your response. No minimum payout and no carry-over. Transfer fees are borne by TrackTalk. Submitting your response in the app is the submission of the completed services; no separate invoice is needed.", currency)
	if coachName == "" {
		coachName = "Coach"
	}
	// 報酬額は円建てが正（R-16）。概算は表示レート（¥160 = US$1 / ¥210 = £1）での参考値。
	fee := fmt.Sprintf("¥%d (approx. US$%.2f at ¥160 = US$1, for reference only; the fee is the yen amount, converted by Wise when paid)", amount, float64(amount)/160)
	if currency == "GBP" {
		fee = fmt.Sprintf("¥%d (approx. £%.2f at ¥210 = £1, for reference only; the fee is the yen amount, converted by Wise when paid)", amount, float64(amount)/210)
	}
	return workOrderTerms{
		AmountYen:   amount,
		DeliverBy:   deliverBy,
		PaymentDue:  overseasPayoutDate(deliverBy),
		ConsignedAt: consignedAt,
		Items: []workOrderItem{
			{"Parties", fmt.Sprintf("TrackTalk (operator: %s (%s)) / Coach: %s", operatorNameEn, operatorName, coachName)},
			{"Date agreed", jstEnglishDateTime(consignedAt)},
			{"Services", work},
			{"Deadline", jstEnglishDateTime(deliverBy)},
			{"Place", "In the TrackTalk app"},
			{"Inspection", "None (submission is receipt)"},
			{"Fee", fee},
			{"Payment", payment},
			{"Terms", fmt.Sprintf("Terms of Engagement for Overseas Coaches (version %s). For orders from customers residing in the United States, the Coach Contract Addendum (United States orders) (version %s) also applies; its English version is the official version.", coachTermsVersion, usCoachAddendumVersion)},
		},
	}
}

func (s *Server) buildWorkOrderTermsForCoach(ctx context.Context, q *db.Queries, work string, amount int32, deliverBy, consignedAt time.Time, coachID uuid.UUID) workOrderTerms {
	countryCode, coachName, found := overseasCoachForWorkOrder(ctx, q, coachID)
	if found && countryCode != "" && countryCode != "JP" {
		return buildOverseasWorkOrderTerms(work, amount, deliverBy, consignedAt, countryCode, coachName)
	}
	return buildWorkOrderTerms(work, amount, deliverBy, consignedAt)
}

// reviewWorkOrderTerms は、フォーム添削の依頼の通知。報酬は依頼のときに確定した割引前の価格と報酬率から出す。
func (s *Server) reviewWorkOrderTerms(ctx context.Context, q *db.Queries, rr db.ReviewRequest, consignedAt time.Time) (workOrderTerms, error) {
	price, share := rr.BasePriceYen, int32(reviewSharePercent)
	work := fmt.Sprintf("スタンダード（%s）。競技に関する悩みに文章で回答", rr.Event)
	if rr.VideoPublicID != nil {
		work = fmt.Sprintf("動画1本の添削（%s）。相談に答えて文章で返却", rr.Event)
	}
	if rr.Plan == planPremium {
		groups, err := q.ListReviewRequestVideoGroups(ctx, rr.ID)
		if err != nil {
			return workOrderTerms{}, err
		}
		videos, err := q.ListReviewRequestVideos(ctx, rr.ID)
		if err != nil {
			return workOrderTerms{}, err
		}
		if premiumFormat(rr) == "video" {
			work = fmt.Sprintf("プレミアム（%s）。動画%d本を見て、動画ごとの回答を文章で返却", rr.Event, len(videos))
		} else {
			work = fmt.Sprintf("プレミアム（%s）。%dグループ・動画%d本を見て、グループごとの回答と最後のまとめを文章で返却", rr.Event, len(groups), len(videos))
		}
	}
	if rr.CoachID != nil {
		countryCode, coachName, found := overseasCoachForWorkOrder(ctx, q, *rr.CoachID)
		if found && countryCode != "" && countryCode != "JP" {
			var englishWork string
			if rr.Plan == planPremium {
				groups, err := q.ListReviewRequestVideoGroups(ctx, rr.ID)
				if err != nil {
					return workOrderTerms{}, err
				}
				videos, err := q.ListReviewRequestVideos(ctx, rr.ID)
				if err != nil {
					return workOrderTerms{}, err
				}
				if premiumFormat(rr) == "video" {
					englishWork = fmt.Sprintf("Premium (%s). Watch %d video(s) in total, and return written feedback for each video.", rr.Event, len(videos))
				} else {
					englishWork = fmt.Sprintf("Premium (%s). Watch %d group(s), %d video(s) in total, and return written feedback for each group plus one overall summary.", rr.Event, len(groups), len(videos))
				}
			} else if rr.VideoPublicID != nil {
				englishWork = fmt.Sprintf("Single video review (%s). Watch the video and return written feedback.", rr.Event)
			} else {
				englishWork = fmt.Sprintf("Standard (%s). Answer the athlete's question in writing.", rr.Event)
			}
			return buildOverseasWorkOrderTerms(englishWork, price*share/100, rr.DueAt, consignedAt, countryCode, coachName), nil
		}
	}
	return buildWorkOrderTerms(work, price*share/100, rr.DueAt, consignedAt), nil
}

// consultationWorkOrderTerms は、フォーム添削の追加質問の通知。回答の期限は引き受けてから12時間。
// 内容行は現行差分のまま(補足1回の文は入れない。本体 #625)。
func consultationWorkOrderTerms(c db.CoachingConsultation, consignedAt time.Time) workOrderTerms {
	deliverBy := consignedAt.Add(12 * time.Hour)
	if c.AnswerBy != nil {
		deliverBy = *c.AnswerBy
	}
	work := "スタンダードの追加質問。利用者の質問1件に、文章（実践動画は任意）で1回答える"
	return buildWorkOrderTerms(work, int32(int64(c.PriceYen)*int64(c.SharePercent)/100), deliverBy, consignedAt)
}

func (s *Server) consultationWorkOrderTermsForCoach(ctx context.Context, q *db.Queries, c db.CoachingConsultation, consignedAt time.Time) workOrderTerms {
	deliverBy := consignedAt.Add(12 * time.Hour)
	if c.AnswerBy != nil {
		deliverBy = *c.AnswerBy
	}
	amount := int32(int64(c.PriceYen) * int64(c.SharePercent) / 100)
	work := "スタンダードの追加質問。利用者の質問1件に、文章（実践動画は任意）で1回答える"
	if c.CoachID != nil {
		countryCode, coachName, found := overseasCoachForWorkOrder(ctx, q, *c.CoachID)
		if found && countryCode != "" && countryCode != "JP" {
			work = "Follow-up question to a standard review. Answer one question from the athlete in writing (a demonstration video is optional)."
			return buildOverseasWorkOrderTerms(work, amount, deliverBy, consignedAt, countryCode, coachName)
		}
	}
	return buildWorkOrderTerms(work, amount, deliverBy, consignedAt)
}

// saveWorkOrder は、引き受けた案件の通知を書き留め、同じトランザクションでコーチへ宛先付きで届ける。
// すでにあれば最初のものを残し、届け直さない。roomID は条件の全文を見られる依頼の画面の id。
// プッシュは送らない(依頼・追加相談が届いた知らせの側に一本化する。本体 #609)。
func saveWorkOrder(ctx context.Context, q *db.Queries, kind string, review, consultation *uuid.UUID, coachID, roomID uuid.UUID, terms workOrderTerms) error {
	raw, err := json.Marshal(terms)
	if err != nil {
		return err
	}
	wo, err := q.CreateCoachWorkOrder(ctx, db.CreateCoachWorkOrderParams{
		ID: uuid.New(), Kind: kind, ReviewRequestID: review, ConsultationID: consultation,
		CoachID: &coachID, TermsVersion: workOrderTermsVersion, Terms: raw,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return deliverWorkOrder(ctx, q, wo, coachID, roomID)
}

// workOrderNotice は、取引条件を届けるお知らせの見出し・本文・開く先。
// お知らせは「何が届いたか」の1行だけにして本文は空にし、9項目の全文は開く先の依頼の画面
// (コーチ本人だけが見られる)にだけ出す(本体 #609)。
// plan は添削の依頼の plan（standard／premium）。表題だけを出し分け、取引条件の本文と版は変えない（本体 #1996）。
func workOrderNotice(kind, plan string, roomID uuid.UUID) (title, body, url string) {
	title = reviewPlanLabel(plan) + "の依頼が届きました"
	if kind == "consultation" {
		title = "追加質問が届きました"
	}
	url = "/coach/requests/" + roomID.String() + "#work-order"
	return title, "", url
}

// deliverWorkOrder は、書き留めた通知をコーチのお知らせ(ベル)に入れ、届けた記録を残す。
// フリーランス保護法3条の電磁的方法による明示(受信者を特定した送信)にあたるので、
// 本人の通知の設定に関わらず届け、記録とあわせて引き受けと同じトランザクションで行う。
func deliverWorkOrder(ctx context.Context, q *db.Queries, wo db.CoachWorkOrder, coachID, roomID uuid.UUID) error {
	plan := ""
	if wo.Kind == "review" && wo.ReviewRequestID != nil {
		plan = reviewPlanByID(ctx, q, *wo.ReviewRequestID)
	}
	title, body, url := workOrderNotice(wo.Kind, plan, roomID)
	// 届ける文面と交付記録は同じ言語で残す（コーチ宛てなので登録国判定の言語、本体 #2097）。
	title, body = localizeNotificationText(ctx, q, coachID, url, title, body)
	if err := q.InsertWorkOrderNotification(ctx, db.InsertWorkOrderNotificationParams{
		ID: uuid.New(), RecipientID: coachID, Title: &title, Body: &body, Url: &url,
	}); err != nil {
		return err
	}
	_, err := q.CreateWorkOrderDelivery(ctx, db.CreateWorkOrderDeliveryParams{
		ID: uuid.New(), WorkOrderID: wo.ID, RecipientID: &coachID, TermsVersion: wo.TermsVersion,
		Title: title, Body: body, Url: url,
	})
	return err
}

func workOrderJSON(w db.CoachWorkOrder) map[string]any {
	return map[string]any{
		"id":            w.ID,
		"terms_version": w.TermsVersion,
		"terms":         json.RawMessage(w.Terms),
		"created_at":    w.CreatedAt,
	}
}

// workOrderWithDelivery は、書き留めた通知に、お知らせで届けた日時を添える(届けた記録がなければ添えない)。
func workOrderWithDelivery(ctx context.Context, q *db.Queries, w db.CoachWorkOrder) (map[string]any, error) {
	out := workOrderJSON(w)
	d, err := q.GetWorkOrderDelivery(ctx, w.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out["delivered_at"] = d.DeliveredAt
	return out, nil
}

// attachConsultationWorkOrder は、コーチに見せる追加質問に取引条件を付ける。
// 引き受ける前は今の条件(terms)、引き受けた後は書き留めた通知(work_order)。
func (s *Server) attachConsultationWorkOrder(ctx context.Context, out map[string]any, c db.CoachingConsultation) error {
	if c.Status == "offered" {
		out["terms"] = s.consultationWorkOrderTermsForCoach(ctx, s.q, c, time.Now())
		return nil
	}
	wo, err := s.q.GetConsultationWorkOrder(ctx, db.GetConsultationWorkOrderParams{ConsultationID: &c.ID, CoachID: c.CoachID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	order, err := workOrderWithDelivery(ctx, s.q, wo)
	if err != nil {
		return err
	}
	out["work_order"] = order
	return nil
}
