package httpx

// #2088 紹介両方20%OFF：紹介された方=初回購入20%割引、紹介した方=
// 友達1人ごとに20%OFFクーポン1枚（pending→履行完了で available、
// 期限は有効化から6か月。#2142で48時間待ちを廃止）。1購入の割引は1種類だけ。

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

const referralDiscountPercent int16 = 20

var referralDiscountReasons = map[string]string{
	"invalid":            "紹介コードが正しくありません",
	"self":               "自分の紹介コードは使えません",
	"already_counted":    "この紹介コードではすでに数えられているため、割引は使えません",
	"not_first_purchase": "紹介コードの20%割引は初回購入だけ使えます",
}

// referralDiscountError は割引が使えない理由付きの明示エラー。
func referralDiscountError(reason string) error {
	msg := referralDiscountReasons[reason]
	if msg == "" {
		msg = "紹介コードの割引は使えません"
	}
	return &ticketRuleError{"referral_discount_unavailable:" + reason, msg + "。コードを外すか、定価での購入を確認してください"}
}

// resolveReferralDiscount は明示要求された紹介コード割引を判定する。
// 使えなければ理由付きエラーを返す（黙って定価にしない）。
func resolveReferralDiscount(ctx context.Context, q *db.Queries, buyer uuid.UUID, input string) (uuid.UUID, string, error) {
	code := normalizeReferralCode(input)
	if len(code) != 6 {
		return uuid.Nil, "", referralDiscountError("invalid")
	}
	referrer, reason, err := q.ReferralDiscountEligibility(ctx, buyer, code)
	if err != nil {
		return uuid.Nil, "", err
	}
	if reason != "" {
		return uuid.Nil, "", referralDiscountError(reason)
	}
	return referrer, code, nil
}

// stackingError は紹介コード割引とクーポンの重ねがけを断る。
func stackingError() error {
	return &ticketRuleError{"discount_stacking_not_allowed",
		"紹介コードの20%割引とクーポンは併用できません。どちらか1つを選んでください"}
}

// recordCoachingReferral は capture 時に紹介を記録する（新制度）。
// コードが有効ならカウント＋pendingクーポン1枚を作り、自分のコードは
// その購入では発行しない。数えられなければ起点としてコードを発行する。
// クーポン利用購入（支払額0円・クーポン割引あり）は対象外で、呼び出し側が
// fullPrice 相当の判定で分ける。紹介コード割引購入は対象になる。
func recordCoachingReferral(ctx context.Context, q *db.Queries, buyer, paymentID *uuid.UUID, code *string) error {
	if buyer == nil || paymentID == nil {
		return nil
	}
	// クーポン利用購入は紹介対象にならない（紹介コード割引購入は対象）。
	kind, discountYen, err := q.PaymentDiscount(ctx, *paymentID)
	if err != nil {
		return err
	}
	couponPurchase := discountYen > 0 && (kind == nil || *kind != "referral_code")
	counted := false
	if code != nil && !couponPurchase {
		owner, err := q.ReferralCodeOwner(ctx, *code)
		if err != nil {
			return err
		}
		if owner != nil && *owner != *buyer {
			inserted, err := q.InsertReferralCount(ctx, *owner, *buyer, *paymentID, *code)
			if err != nil {
				return err
			}
			if inserted {
				counted = true
				created, err := q.CreateDomesticReferralGrant(ctx, *owner, *buyer, *paymentID)
				if err != nil {
					return err
				}
				if created {
					if err := notifyReferralGrantCreated(ctx, q, *owner); err != nil {
						return err
					}
				}
			}
		}
	}
	if !counted {
		if couponPurchase {
			return nil
		}
		// すでにこの支払いで数えられていれば発行しない（再送）。
		if code != nil {
			owner, err := q.ReferralCodeOwner(ctx, *code)
			if err == nil && owner != nil && *owner != *buyer {
				// カウント済み（重複）の場合は起点にしない。
				if _, reason, err := q.ReferralDiscountEligibility(ctx, *buyer, *code); err == nil && reason == "already_counted" {
					return nil
				}
			}
		}
		return q.IssueCoachingReferralOrigin(ctx, db.IssueCoachingReferralOriginParams{Owner: *buyer, PaymentID: paymentID})
	}
	return nil
}

// notifyReferralGrantCreated は付与直後に有効化を試みる（#2142：回答返却時点で
// 使える）。返却済みならその場で有効化して「プレゼント」通知、未返却なら
// 「付与待ち」通知を送る。
func notifyReferralGrantCreated(ctx context.Context, q *db.Queries, owner uuid.UUID) error {
	owners, err := q.ActivateDueReferralGrants(ctx, owner)
	if err != nil {
		return err
	}
	if len(owners) == 0 {
		return notifyReferralPending(ctx, q, owner)
	}
	for _, id := range owners {
		if err := notifyReferralAvailable(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

func notifyReferralPending(ctx context.Context, q *db.Queries, owner uuid.UUID) error {
	wanted, err := notificationWanted(ctx, q, owner, notifyCoaching, true)
	if err != nil || !wanted {
		return err
	}
	title := "紹介特典：20%OFFクーポン1枚が付与待ちです"
	body := "友達の購入が確定しました。コーチから回答が返却された時点で、20%OFFクーポン1枚が使えるようになります。有効化から6か月有効／最低利用額・割引上限なし／本人のみ／現金への払戻しはできません／1回の申込に1枚まで。返金・チャージバックの場合は取り消されます。"
	url, role := "/me/coaching/tickets", "player"
	title, body = localizeNotificationText(ctx, q, owner, url, title, body)
	return q.InsertMessageNotification(ctx, db.InsertMessageNotificationParams{
		ID: uuid.New(), RecipientID: owner, Title: &title, Body: &body, Url: &url, CoachingRole: &role,
	})
}

func notifyReferralAvailable(ctx context.Context, q *db.Queries, owner uuid.UUID) error {
	wanted, err := notificationWanted(ctx, q, owner, notifyCoaching, true)
	if err != nil || !wanted {
		return err
	}
	title := "紹介特典：20%OFFクーポン1枚をプレゼントしました"
	body := referralRewardTerms
	url, role := "/me/coaching/tickets", "player"
	title, body = localizeNotificationText(ctx, q, owner, url, title, body)
	return q.InsertMessageNotification(ctx, db.InsertMessageNotificationParams{
		ID: uuid.New(), RecipientID: owner, Title: &title, Body: &body, Url: &url, CoachingRole: &role,
	})
}

// activateReferralGrants は tick と読み取り・使用時点の追いつきで呼ぶ。
func (s *Server) activateReferralGrants(ctx context.Context, owner uuid.UUID) error {
	var owners []uuid.UUID
	err := s.tx(ctx, func(q *db.Queries) error {
		var err error
		owners, err = q.ActivateDueReferralGrants(ctx, owner)
		if err != nil {
			return err
		}
		for _, id := range owners {
			if err := notifyReferralAvailable(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}

var errReferralStacking = errors.New("discount stacking")
