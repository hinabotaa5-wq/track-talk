package httpx

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 退会で使われなくなったファイルは、回収テーブル（cloudinary_retirements）に「削除待ち」として積み、
// そこから消す（本体 #1422）。応答後のすぐの削除と、日次 storage cleanup の再試行が同じ表から読むので、
// 応答後の処理が失敗・打ち切りになっても、削除待ちが残って翌日に消える。

const (
	// 日次 storage cleanup で一度に消す削除待ちの数。残りは次の日に続ける。
	queuedMediaPurgeLimit = 100
	// Cloudinary の削除 API に一度に渡す ID の数の上限。
	cloudinaryDeleteBatch = 100
)

type queuedMedia struct {
	resource string
	delivery string
}

// withdrawMediaKind は ListAccountMedia の resource を、Cloudinary の種類と配信形式に直す。
// 形式の合わない ID は消せないので積まない。
func withdrawMediaKind(row db.ListAccountMediaRow) (queuedMedia, bool) {
	switch row.Resource {
	case "image":
		return queuedMedia{"image", "upload"}, cloudinary.ValidPublicID(row.PublicID)
	case "video":
		return queuedMedia{"video", "upload"}, cloudinary.ValidPublicID(row.PublicID)
	case "coaching":
		return queuedMedia{"video", cloudinary.CoachingVideoType}, cloudinary.ValidCoachingPublicID(row.PublicID)
	case "annotation":
		// 注釈写真（本体 #2052）。非公開の image。
		return queuedMedia{"image", cloudinary.CoachingVideoType}, cloudinary.ValidAnnotationPublicID(row.PublicID)
	}
	return queuedMedia{}, false
}

// queueWithdrawnMedia は、退会のトランザクションの中（purgeAccount のあと）で、消えた行が使っていたファイルを
// 削除待ちとして積む。ほかの行がまだ使っているファイルは積まない（storage cleanup の回収と同じロックと使用確認）。
// 積んだファイルは回収済みになり、古い画面からも付け直せない。積んだ ID を返す。
func queueWithdrawnMedia(ctx context.Context, tx pgx.Tx, rows []db.ListAccountMediaRow) ([]string, error) {
	kinds := map[string]queuedMedia{}
	for _, row := range rows {
		kind, ok := withdrawMediaKind(row)
		if !ok {
			slog.Warn("withdraw media skipped: invalid public id", "resource", row.Resource, "public_id", row.PublicID)
			continue
		}
		kinds[row.PublicID] = kind
	}
	ids := make([]string, 0, len(kinds))
	for id := range kinds {
		ids = append(ids, id)
	}
	// ロックを取る順番をそろえる。
	slices.Sort(ids)
	var queued []string
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('media-retire:' || $1,0))`, id); err != nil {
			return nil, err
		}
		var used bool
		if err := tx.QueryRow(ctx, storedMediaInUse, id).Scan(&used); err != nil {
			return nil, err
		}
		if used {
			continue
		}
		kind := kinds[id]
		if _, err := tx.Exec(ctx, `INSERT INTO cloudinary_retirements(public_id, purge_resource, purge_delivery) VALUES($1,$2,$3)
ON CONFLICT (public_id) DO UPDATE SET purge_resource=EXCLUDED.purge_resource, purge_delivery=EXCLUDED.purge_delivery`, id, kind.resource, kind.delivery); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cloudinary_uploads WHERE public_id=$1`, id); err != nil {
			return nil, err
		}
		queued = append(queued, id)
	}
	return queued, nil
}

// purgeQueuedMediaSoon は、コミットしたあとで、積んだファイルをすぐ消しにいく。
// 失敗・打ち切りになっても削除待ちは残り、日次 storage cleanup が消す。退会の応答は待たせない。
func (s *Server) purgeQueuedMediaSoon(ids []string) {
	if len(ids) == 0 || !s.cloud.Configured() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), mediaCleanupTimeout)
		defer cancel()
		if err := retryMediaCleanup(ctx, mediaCleanupRetryDelay, func(ctx context.Context) error {
			_, err := s.drainMediaPurgeQueue(ctx, ids, len(ids))
			return err
		}); err != nil {
			slog.Warn("queued media purge left for storage cleanup", "public_ids", ids, "error", err)
		}
	}()
}

// drainMediaPurgeQueue は、削除待ちのファイルを古い順に limit 件まで Cloudinary から消し、消せたものの削除待ちを外す。
// only を渡すとその ID だけを対象にする。見つからないファイルは消えたものとして扱うので、何度呼んでもよい。
// 消せた数を返す。一部が失敗しても、ほかの種類は続けて消し、失敗をまとめて返す。
func (s *Server) drainMediaPurgeQueue(ctx context.Context, only []string, limit int) (int, error) {
	if !s.cloud.Configured() {
		return 0, cloudinary.ErrNotConfigured
	}
	rows, err := s.pool.Query(ctx, `SELECT public_id, purge_resource, purge_delivery FROM cloudinary_retirements queued
WHERE purge_resource IS NOT NULL AND NOT (`+strings.ReplaceAll(storedMediaInUse, "$1", "queued.public_id")+`) AND ($1::text[] IS NULL OR public_id = ANY($1::text[]))
ORDER BY retired_at, public_id LIMIT $2`, only, limit)
	if err != nil {
		return 0, err
	}
	groups := map[queuedMedia][]string{}
	var order []queuedMedia
	for rows.Next() {
		var id string
		var kind queuedMedia
		if err := rows.Scan(&id, &kind.resource, &kind.delivery); err != nil {
			rows.Close()
			return 0, err
		}
		if _, ok := groups[kind]; !ok {
			order = append(order, kind)
		}
		groups[kind] = append(groups[kind], id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	deleted := 0
	var failures []error
	for _, kind := range order {
		for batch := range slices.Chunk(groups[kind], cloudinaryDeleteBatch) {
			if err := s.deleteQueuedMedia(ctx, kind, batch); err != nil {
				failures = append(failures, err)
				continue
			}
			if _, err := s.pool.Exec(ctx, `UPDATE cloudinary_retirements SET purge_resource=NULL, purge_delivery=NULL
WHERE public_id = ANY($1::text[]) AND purge_resource IS NOT NULL`, batch); err != nil {
				failures = append(failures, err)
				continue
			}
			deleted += len(batch)
		}
	}
	return deleted, errors.Join(failures...)
}

func (s *Server) deleteQueuedMedia(ctx context.Context, kind queuedMedia, ids []string) error {
	if kind.delivery == cloudinary.CoachingVideoType && kind.resource == "image" {
		return s.cloud.DeleteAnnotations(ctx, ids)
	}
	if kind.delivery == cloudinary.CoachingVideoType {
		return s.cloud.DeleteCoachingVideos(ctx, ids)
	}
	return s.cloud.Delete(ctx, kind.resource, ids)
}
