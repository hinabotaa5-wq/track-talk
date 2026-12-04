package httpx_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestDeleteAccountReleasesCommentReplyTargets(t *testing.T) {
	t.Run("other user's post", func(t *testing.T) {
		h := setup(t)
		pool := openPool(t)
		ctx := context.Background()
		withdrawID := uuid.New()
		withdrawer, replier, postOwner := token(t, withdrawID), token(t, uuid.New()), token(t, uuid.New())
		postID := createTextPost(t, h, postOwner, "残る投稿")
		root := postComment(t, h, postOwner, postID, "残る親コメント", nil)
		target := postComment(t, h, withdrawer, postID, "退会者のコメント", &root.ID)
		reply := postComment(t, h, replier, postID, "残る返信", &target.ID)

		unrelatedPostID := createTextPost(t, h, postOwner, "無関係な投稿")
		unrelatedTarget := postComment(t, h, postOwner, unrelatedPostID, "無関係なコメント", nil)
		unrelatedReply := postComment(t, h, replier, unrelatedPostID, "無関係な返信", &unrelatedTarget.ID)

		withdrawForCommentReplyTest(t, h, withdrawer)

		var profileExists, targetExists bool
		err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM profiles WHERE id = $1),
			EXISTS(SELECT 1 FROM comments WHERE id = $2)`, withdrawID, target.ID).Scan(&profileExists, &targetExists)
		if err != nil || profileExists || targetExists {
			t.Fatalf("withdrawn profile exists=%v, comment exists=%v, err=%v", profileExists, targetExists, err)
		}
		comments := listReplyComments(t, h, replier, postID)
		if got := comments[reply.Body]; got.ID != reply.ID || got.ReplyToID != nil || got.ParentID == nil || *got.ParentID != root.ID {
			t.Fatalf("surviving reply lost its body or thread, or kept its reply target: %+v", got)
		}
		if total := commentTotal(t, h, postID); total != 2 {
			t.Fatalf("surviving comment count = %d, want 2", total)
		}
		unrelated := listReplyComments(t, h, replier, unrelatedPostID)[unrelatedReply.Body]
		if unrelated.ID != unrelatedReply.ID || unrelated.ReplyToID == nil || *unrelated.ReplyToID != unrelatedTarget.ID {
			t.Fatalf("unrelated reply changed: %+v", unrelated)
		}
	})

	t.Run("withdrawer's post", func(t *testing.T) {
		h := setup(t)
		pool := openPool(t)
		withdrawer, replier := token(t, uuid.New()), token(t, uuid.New())
		postID := createTextPost(t, h, withdrawer, "退会者の投稿")
		target := postComment(t, h, withdrawer, postID, "退会者のコメント", nil)
		reply := postComment(t, h, replier, postID, "投稿ごと消える返信", &target.ID)

		withdrawForCommentReplyTest(t, h, withdrawer)

		var postExists, commentsExist bool
		err := pool.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM posts WHERE id = $1),
			EXISTS(SELECT 1 FROM comments WHERE id IN ($2, $3))`, postID, target.ID, reply.ID).Scan(&postExists, &commentsExist)
		if err != nil || postExists || commentsExist {
			t.Fatalf("withdrawn post exists=%v, comments exist=%v, err=%v", postExists, commentsExist, err)
		}
	})

	t.Run("soft-deleted reply", func(t *testing.T) {
		h := setup(t)
		pool := openPool(t)
		withdrawer, replier := token(t, uuid.New()), token(t, uuid.New())
		postID := createTextPost(t, h, replier, "残る投稿")
		target := postComment(t, h, withdrawer, postID, "退会者のコメント", nil)
		reply := postComment(t, h, replier, postID, "削除済みの返信", &target.ID)
		if rec := doJSON(t, h, http.MethodDelete, "/v1/comments/"+reply.ID, replier, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("delete reply %d %s", rec.Code, rec.Body.String())
		}

		withdrawForCommentReplyTest(t, h, withdrawer)

		var deleted, targetReleased bool
		err := pool.QueryRow(context.Background(), `SELECT deleted_at IS NOT NULL, reply_to_id IS NULL
			FROM comments WHERE id = $1`, reply.ID).Scan(&deleted, &targetReleased)
		if err != nil || !deleted || !targetReleased {
			t.Fatalf("reply soft-deleted=%v, reply target released=%v, err=%v", deleted, targetReleased, err)
		}
	})
}

func withdrawForCommentReplyTest(t *testing.T, h http.Handler, tok string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"})
	if rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
}
