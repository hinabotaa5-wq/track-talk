package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

type retentionNotice struct {
	ID        uuid.UUID
	RootType  string
	RootID    uuid.UUID
	Stage     string
	Due       time.Time
	Channel   string
	Role      string
	Recipient uuid.UUID
	Material  string
}

func queueRetentionNotice(ctx context.Context, tx pgx.Tx, root retentionRoot, stage, role string, recipient uuid.UUID, due time.Time, material string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO retention_notices (
  root_type, root_id, review_id, contract_id, consultation_id,
  stage, due_at, channel, recipient_role, recipient_id, material
)
SELECT $1, $2, CASE WHEN $1::text = 'review' THEN $2::uuid END, CASE WHEN $1::text = 'contract' THEN $2::uuid END,
       CASE WHEN $1::text = 'consultation' THEN $2::uuid END, $3, $4, c, $5, $6, $7
FROM unnest(ARRAY['in_app','push','email']) c
ON CONFLICT (root_type, root_id, stage, due_at, channel, recipient_role) DO NOTHING`,
		root.Kind, root.ID, stage, due, role, recipient, material)
	return err
}

func queueRetentionEvent(ctx context.Context, tx pgx.Tx, root retentionRoot, stage, role string, recipient uuid.UUID, now time.Time) error {
	return queueRetentionNotice(ctx, tx, root, stage, role, recipient, now, "both")
}

func retentionCalendarDay(t time.Time) time.Time {
	local := t.In(jst.Zone)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, jst.Zone)
}

func retentionNoticeStage(now, due time.Time) string {
	if !now.Before(due) {
		return ""
	}
	today, date := retentionCalendarDay(now), retentionCalendarDay(due)
	switch {
	case date.AddDate(0, 0, -7).Equal(today):
		return "seven_days"
	case date.AddDate(0, 0, -1).Equal(today):
		return "one_day"
	default:
		return ""
	}
}

func queueRetentionDeadlines(ctx context.Context, tx pgx.Tx, root retentionRoot, now time.Time) error {
	if root.Purged || root.Hidden {
		return nil
	}
	player := root.Requester
	if root.Buyer != nil {
		player = root.Buyer
	}
	if root.ClarificationDue != nil && !now.Before(*root.ClarificationDue) {
		if player != nil {
			if err := queueRetentionNotice(ctx, tx, root, "clarification_expired", "player", *player, *root.ClarificationDue, "both"); err != nil {
				return err
			}
		}
		if root.Coach != nil {
			if err := queueRetentionNotice(ctx, tx, root, "clarification_expired", "coach", *root.Coach, *root.ClarificationDue, "both"); err != nil {
				return err
			}
		}
	}
	if root.AccessClosed || root.Anchor == nil || player == nil || root.ConsultationOpen {
		return nil
	}
	assets, err := getRetentionAssets(ctx, tx, root.Kind, root.ID)
	if err != nil {
		return err
	}
	var playerDue, coachDue *time.Time
	for _, a := range assets {
		if a.State == "active" && a.Owner == "player" {
			playerDue = root.effectiveUntil("player")
		}
		if a.State == "active" && a.Owner == "coach" {
			coachDue = root.effectiveUntil("coach")
		}
	}
	if playerDue == nil && coachDue == nil {
		return nil
	}

	var monthCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM (
SELECT DISTINCT stage, (due_at AT TIME ZONE 'Asia/Tokyo')::date FROM retention_notices
WHERE root_type = $1 AND root_id = $2 AND stage IN ('seven_days','one_day')
 AND queued_at >= date_trunc('month', $3::timestamptz, 'Asia/Tokyo')
) m`, root.Kind, root.ID, now).Scan(&monthCount); err != nil {
		return err
	}
	material := "player"
	if playerDue != nil && coachDue != nil && retentionCalendarDay(*playerDue).Equal(retentionCalendarDay(*coachDue)) {
		playerDue = firstRetentionDate(playerDue, coachDue)
		material = "both"
	}
	queue := func(due *time.Time, recipient uuid.UUID, role, material string) error {
		if due == nil {
			return nil
		}
		stage := retentionNoticeStage(now, *due)
		if stage == "" {
			return nil
		}
		var existingDay bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
SELECT 1 FROM retention_notices WHERE root_type = $1 AND root_id = $2 AND stage = $3
  AND (due_at AT TIME ZONE 'Asia/Tokyo')::date = ($4::timestamptz AT TIME ZONE 'Asia/Tokyo')::date
  AND queued_at >= date_trunc('month', $5::timestamptz, 'Asia/Tokyo'))`,
			root.Kind, root.ID, stage, *due, now).Scan(&existingDay); err != nil {
			return err
		}
		if !existingDay {
			if monthCount >= 4 {
				return nil
			}
			monthCount++
		}
		return queueRetentionNotice(ctx, tx, root, stage, role, recipient, *due, material)
	}
	if err := queue(playerDue, *player, "player", material); err != nil {
		return err
	}
	if material != "both" {
		if err := queue(coachDue, *player, "player", "coach"); err != nil {
			return err
		}
	}
	if root.Coach != nil {
		return queue(coachDue, *root.Coach, "coach", "coach")
	}
	return nil
}

func (s *Server) retentionNoticeJob(w http.ResponseWriter, r *http.Request) {
	if !s.storageJobAuthorized(r) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if err := s.runRetentionNotices(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runRetentionNotices(ctx context.Context) error {
	if err := s.reconcileRetentionRoots(ctx); err != nil {
		return err
	}
	now := s.retentionNow()
	keys, err := retentionRootKeys(ctx, s.pool, `
WHERE NOT purged AND (
    clarification_due <= $1 AND NOT EXISTS (
        SELECT 1 FROM retention_notices n WHERE n.root_type = video_retention_roots.root_type
          AND n.root_id = video_retention_roots.id AND n.stage = 'clarification_expired' AND n.due_at = clarification_due)
    OR NOT retention_access_closed AND retention_anchor_at IS NOT NULL AND (
        player_due > $1 AND player_due <= $1::timestamptz + interval '8 days'
        OR coach_due > $1 AND coach_due <= $1::timestamptz + interval '8 days'))
ORDER BY COALESCE(player_due, coach_due, clarification_due), id`, now)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := s.withRetentionRoot(ctx, key.Kind, key.ID, func(tx pgx.Tx, root retentionRoot) error {
			return queueRetentionDeadlines(ctx, tx, root, now)
		}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return s.deliverRetentionNotices(ctx)
}

func (s *Server) deliverRetentionNotices(ctx context.Context) error {
	for range 250 {
		var n retentionNotice
		err := s.pool.QueryRow(ctx, `
WITH next_notice AS (
  SELECT id FROM retention_notices
  WHERE (state IN ('pending','failed') AND next_attempt_at <= now()
      OR state = 'sending' AND claimed_at < now() - interval '15 minutes')
  ORDER BY next_attempt_at, id LIMIT 1 FOR UPDATE SKIP LOCKED
)
UPDATE retention_notices n
SET state = 'sending', claimed_at = statement_timestamp(), attempts = attempts + 1
FROM next_notice WHERE n.id = next_notice.id
RETURNING n.id, root_type, root_id, stage, due_at, channel, recipient_role, recipient_id, material`).
			Scan(&n.ID, &n.RootType, &n.RootID, &n.Stage, &n.Due, &n.Channel, &n.Role, &n.Recipient, &n.Material)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.sendRetentionNotice(ctx, n); err != nil {
			// Avoid logging recipient addresses or raw provider responses.
			slog.Warn("retention notice delivery failed", "notice", n.ID, "channel", n.Channel)
			if _, updateErr := s.pool.Exec(ctx, `UPDATE retention_notices SET state = 'failed',
next_attempt_at = date_trunc('day', now(), 'Asia/Tokyo') + interval '24 hours'
WHERE id = $1 AND state = 'sending'`, n.ID); updateErr != nil {
				return updateErr
			}
		}
	}
	return nil
}

func (s *Server) sendRetentionNotice(ctx context.Context, n retentionNotice) error {
	return s.withRetentionRoot(ctx, n.RootType, n.RootID, func(tx pgx.Tx, root retentionRoot) error {
		valid := noticeStillApplies(root, n, s.retentionNow())
		if valid && (n.Stage == "seven_days" || n.Stage == "one_day") {
			assets, err := getRetentionAssets(ctx, tx, root.Kind, root.ID)
			if err != nil {
				return err
			}
			valid = false
			for _, a := range assets {
				if a.State == "active" && (n.Material == "both" || n.Material == a.Owner) {
					valid = true
					break
				}
			}
		}
		if !valid {
			_, err := tx.Exec(ctx, `UPDATE retention_notices SET state = 'cancelled' WHERE id = $1`, n.ID)
			return err
		}

		var locale string
		// コーチ宛ては登録国判定の言語（本体 #2097）。選手宛てはブラウザ言語のまま。
		localeQuery := `SELECT locale FROM profiles WHERE id = $1`
		if n.Role == "coach" {
			localeQuery = `SELECT CASE WHEN cp.country_code IS NULL THEN p.locale WHEN cp.country_code = 'JP' THEN 'ja' ELSE 'en' END
FROM profiles p LEFT JOIN coach_profiles cp ON cp.profile_id = p.id WHERE p.id = $1`
		}
		if err := tx.QueryRow(ctx, localeQuery, n.Recipient).Scan(&locale); errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, `UPDATE retention_notices SET state = 'cancelled' WHERE id = $1`, n.ID)
			return err
		} else if err != nil {
			return err
		}
		msg := retentionNoticeMessage(n, locale)
		switch n.Channel {
		case "in_app":
			_, err := tx.Exec(ctx, `INSERT INTO notifications (id, recipient_id, kind, title, body, url, coaching_role)
VALUES ($1, $2, 'message', $3, $4, $5, $6) ON CONFLICT (id) DO NOTHING`, n.ID, n.Recipient, msg.Title, msg.Body, msg.URL, n.Role)
			if err != nil {
				return err
			}
		case "push":
			sent, subs, gone, err := s.sendToSubscriptionsWithQueries(ctx, db.New(tx), n.Recipient, msg, 12*time.Hour)
			if err != nil {
				return err
			}
			if sent == 0 && gone < subs {
				return errors.New("push subscription delivery failed")
			}
		case "email":
			var address *string
			if err := tx.QueryRow(ctx, `SELECT retention_notice_email($1)`, n.ID).Scan(&address); err != nil {
				return err
			}
			if address != nil {
				text := msg.Body + "\n\n" + s.cfg.WebBaseURL + msg.URL
				if err := s.sendMailOnce(ctx, mail.Message{To: *address, Subject: msg.Title, Text: text}, "retention-"+n.ID.String()); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, `UPDATE retention_notices SET state = 'sent', sent_at = statement_timestamp() WHERE id = $1`, n.ID)
		return err
	})
}

func noticeStillApplies(root retentionRoot, n retentionNotice, now time.Time) bool {
	switch n.Stage {
	case "legacy":
		// 保持期間の選択は #1883 で廃止。送信待ちの選択案内は送らない。
		return false
	case "seven_days", "one_day":
		if root.Purged || root.Hidden || root.AccessClosed || !now.Before(n.Due) {
			return false
		}
		due := root.effectiveUntil(n.Material)
		if n.Material == "both" {
			due = firstRetentionDate(root.effectiveUntil("player"), root.effectiveUntil("coach"))
		}
		return due != nil && due.Equal(n.Due)
	default:
		return true
	}
}

func retentionNoticeMessage(n retentionNotice, locale string) push.Message {
	path := "/coaching"
	switch n.RootType {
	case "review":
		path = "/coaching/requests/" + n.RootID.String()
	case "contract":
		path = "/coaching/personal/" + n.RootID.String()
	}
	if n.Role == "coach" {
		path = "/coach"
		if n.RootType == "review" {
			path = "/coach/requests/" + n.RootID.String()
		}
	}
	msg := push.Message{URL: path, Tag: "retention-" + n.ID.String()}
	if locale == "en" {
		msg.Title, msg.Body = "Your video retention deadline", retentionDueBodyEN(retentionMaterialEN[n.Material], n.Due)
		switch n.Stage {
		case "clarification_expired":
			msg.Title, msg.Body = "The follow-up period ended", "The seven-day deadline to add a clarification has passed."
		case "player_deleted":
			msg.Title, msg.Body = "The athlete requested video deletion", "The order is still active. Its videos are no longer available in TrackTalk."
		case "coach_deleted":
			msg.Title, msg.Body = "The coach removed their videos", "You can still view the written response."
		}
		return msg
	}
	msg.Title, msg.Body = "動画を見返せる期限のお知らせ", retentionDueBodyJA(retentionMaterialJA[n.Material], n.Due)
	switch n.Stage {
	case "clarification_expired":
		msg.Title, msg.Body = "確認質問のやりとりが終了しました", "確認質問への補足期限（7日）が過ぎました。"
	case "player_deleted":
		msg.Title, msg.Body = "選手が動画の削除を依頼しました", "注文は継続します。TrackTalkでは依頼の動画を再生できません。"
	case "coach_deleted":
		msg.Title, msg.Body = "コーチが投稿動画を削除しました", "回答の文章は引き続き見られます。"
	}
	return msg
}

// 期限のお知らせの本文。日本語は JST、英語は UTC で日時を書く。ベルの読み直し（relocalizeNotificationText）でも
// 同じ組み立てを使い、日英を相互に言い直す（本体 #2171）。
var (
	retentionMaterialJA = map[string]string{"player": "選手が投稿した動画", "coach": "コーチの動画", "both": "動画"}
	retentionMaterialEN = map[string]string{"player": "Your uploaded videos", "coach": "The coach’s videos", "both": "The videos"}
)

const (
	retentionDueLayoutJA = "2006年1月2日 15:04"
	retentionDueLayoutEN = "02 Jan 2006 at 15:04"
)

var (
	retentionDueBodyPatternJA = regexp.MustCompile(`^(選手が投稿した動画|コーチの動画|動画)は(\d{4}年\d{1,2}月\d{1,2}日 \d{2}:\d{2}) JSTまで見返せます。その後、順次削除されます。$`)
	retentionDueBodyPatternEN = regexp.MustCompile(`^(Your uploaded videos|The coach’s videos|The videos) can be watched until (\d{2} [A-Z][a-z]{2} \d{4} at \d{2}:\d{2}) UTC\. They’ll be deleted after that\. Open TrackTalk for the deadline in your local time\.$`)
)

func retentionDueBodyJA(material string, due time.Time) string {
	return material + "は" + due.In(jst.Zone).Format(retentionDueLayoutJA) + " JSTまで見返せます。その後、順次削除されます。"
}

func retentionDueBodyEN(material string, due time.Time) string {
	return fmt.Sprintf("%s can be watched until %s UTC. They’ll be deleted after that. Open TrackTalk for the deadline in your local time.", material, due.UTC().Format(retentionDueLayoutEN))
}

// retentionDueBodyToEN は、日本語の期限のお知らせ本文を英語に言い直す（JST の日時を UTC に直す）。当てはまらなければ ok=false。
func retentionDueBodyToEN(body string) (string, bool) {
	m := retentionDueBodyPatternJA.FindStringSubmatch(body)
	if m == nil {
		return "", false
	}
	due, err := time.ParseInLocation(retentionDueLayoutJA, m[2], jst.Zone)
	if err != nil {
		return "", false
	}
	return retentionDueBodyEN(retentionMaterialSwap(m[1], retentionMaterialJA, retentionMaterialEN), due), true
}

// retentionDueBodyToJA は、英語の期限のお知らせ本文を日本語に言い直す（UTC の日時を JST に直す）。当てはまらなければ ok=false。
func retentionDueBodyToJA(body string) (string, bool) {
	m := retentionDueBodyPatternEN.FindStringSubmatch(body)
	if m == nil {
		return "", false
	}
	due, err := time.ParseInLocation(retentionDueLayoutEN, m[2], time.UTC)
	if err != nil {
		return "", false
	}
	return retentionDueBodyJA(retentionMaterialSwap(m[1], retentionMaterialEN, retentionMaterialJA), due), true
}

func retentionMaterialSwap(label string, from, to map[string]string) string {
	for k, v := range from {
		if v == label {
			return to[k]
		}
	}
	return label
}

func firstRetentionDate(a, b *time.Time) *time.Time {
	if a == nil || b != nil && b.Before(*a) {
		return b
	}
	return a
}
