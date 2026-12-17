package httpx

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// 各応答が毎回同じ配信ヘルパーを通り、以前のURLを使い回さないことを確認する。
func TestCoachingVideoReissueAcrossViews(t *testing.T) {
	now := time.Unix(1800000000, 0)
	s := &Server{cloud: cloudinary.Client{Cloud: "demo", Secret: "test", AuthTokenKey: "00112233445566778899aabbccddeeff", Now: func() time.Time { return now }}}
	id, answer := cloudinary.NewCoachingPublicID(), cloudinary.NewCoachingPublicID()
	review := db.ReviewRequest{VideoPublicID: &id}
	if s.coachRequestJSON(review, false)["video_url"] != nil {
		t.Fatal("video before acceptance")
	}
	var groups []db.ReviewRequestVideoGroup
	var videos []db.ReviewRequestVideo
	for i := int16(1); i <= 5; i++ {
		groups = append(groups, db.ReviewRequestVideoGroup{Position: i, Kind: "race"})
		videos = append(videos, db.ReviewRequestVideo{GroupPosition: i, Position: i, VideoPublicID: cloudinary.NewCoachingPublicID()})
	}
	for visit := range 2 {
		if visit == 1 {
			now = now.Add(cloudinary.AuthTokenTTL + time.Second)
		}
		check := func(view string, raw any, asset, ext string) {
			t.Helper()
			link, ok := raw.(string)
			u, err := url.Parse(link)
			if !ok || err != nil || !strings.HasSuffix(u.Path, "/"+asset+ext) {
				t.Fatalf("%s: wrong rendition", view)
			}
			token := u.Query().Get("__cld_token__")
			expected := fmt.Sprintf("exp=%d~acl=%s~hmac=", now.Add(3*time.Hour).Unix(), u.Path)
			if !strings.HasPrefix(token, expected) {
				t.Fatalf("%s: missing or stale token on visit %d", view, visit)
			}
		}
		pair := func(name string, item map[string]any, asset string) {
			check(name, item["video_url"], asset, ".mp4")
			check(name, item["thumbnail_url"], asset, ".jpg")
		}
		pair("athlete", s.reviewRequestJSON(review), id)
		pair("coach", s.coachRequestJSON(review, true), id)
		pair("message", s.coachingMessageJSON(db.CoachingMessage{VideoPublicID: &id}, uuid.Nil, "coach"), id)
		rendered := s.premiumGroupsJSON(groups, videos, true, false)
		if len(rendered) != 5 {
			t.Fatal("premium group count")
		}
		for i, g := range rendered {
			pair("premium", g["videos"].([]map[string]any)[0], videos[i].VideoPublicID)
		}
		c := s.consultationJSON(db.CoachingConsultation{VideoPublicID: &id, AnswerVideoPublicID: &answer})
		check("question", c["video_url"], id, ".mp4")
		check("answer", c["answer_video_url"], answer, ".mp4")
		check("response", s.reviewResponseJSON(db.ReviewResponse{DemoVideoPublicID: &id})["demo_video_url"], id, ".mp4")
		demo := s.demoVideosJSON([]string{id}, false)[0]
		check("offer", demo["url"], id, ".mp4")
		check("offer", demo["thumbnail_url"], id, ".jpg")
	}
}
