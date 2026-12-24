package httpx_test

// プッシュのペイロードに、その通知を送る直前の受け手の未読総数が入る。
// 数え方はベルの未読に役割付きのコーチング通知の未読も含めた全未読（#1142、
// CountUnreadNotificationsForBadge）で、可視性の条件はベルと同一。ベルの一覧・未読数は
// 役割なし通知だけのまま（#955）。照合を通過した端末だけに届く。DB の変更は要らない。

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"golang.org/x/crypto/hkdf"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// capturePushes は、送られてきたプッシュの暗号文を宛先ごとに残すテスト用サーバー。
type capturePushes struct {
	mu     sync.Mutex
	bodies map[string][][]byte
	server *httptest.Server
}

func newCapturePushes(t *testing.T) *capturePushes {
	t.Helper()
	c := &capturePushes{bodies: map[string][][]byte{}}
	c.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		c.bodies[r.URL.Path] = append(c.bodies[r.URL.Path], body)
		c.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(c.server.Close)
	return c
}

func (c *capturePushes) get(path string) [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]byte{}, c.bodies[path]...)
}

// decryptPush は、Web Push（RFC 8291、aes128gcm）の暗号文を購読者の鍵で開く。
// webpush-go が送る単一レコードだけを扱う。
func decryptPush(t *testing.T, body []byte, subPriv *ecdh.PrivateKey, authSecret []byte) map[string]any {
	t.Helper()
	if len(body) < 21 {
		t.Fatalf("push body too short %d", len(body))
	}
	salt := body[:16]
	idLen := int(body[20])
	if idLen != 65 || len(body) < 21+idLen+16 {
		t.Fatalf("unexpected sender key length %d (body %d)", idLen, len(body))
	}
	senderRaw := body[21 : 21+idLen]
	ciphertext := body[21+idLen:]
	senderPub, err := ecdh.P256().NewPublicKey(senderRaw)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := subPriv.ECDH(senderPub)
	if err != nil {
		t.Fatal(err)
	}
	extract := func(secret, salt []byte) []byte {
		return hkdf.Extract(sha256.New, secret, salt)
	}
	expand := func(prk, info []byte, length int) []byte {
		out := make([]byte, length)
		if _, err := io.ReadFull(hkdf.Expand(sha256.New, prk, info), out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	subRaw := subPriv.PublicKey().Bytes()
	if len(subRaw) != 65 {
		t.Fatalf("unexpected subscriber key length %d", len(subRaw))
	}
	keyInfo := append(append([]byte("WebPush: info\x00"), subRaw...), senderRaw...)
	ikm := expand(extract(shared, authSecret), keyInfo, 32)
	prk := extract(ikm, salt)
	cek := expand(prk, []byte("Content-Encoding: aes128gcm\x00"), 16)
	nonce := expand(prk, []byte("Content-Encoding: nonce\x00"), 12)
	block, err := aes.NewCipher(cek)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatal(err)
	}
	// webpush-go はレコード長まで 0x00 で埋める。末尾は区切り 0x02。
	plain = bytes.TrimRight(plain, "\x00")
	if len(plain) == 0 || plain[len(plain)-1] != 0x02 {
		t.Fatalf("unexpected padding %x", plain)
	}
	plain = plain[:len(plain)-1]
	var msg map[string]any
	if err := json.Unmarshal(plain, &msg); err != nil {
		t.Fatalf("payload %q: %v", plain, err)
	}
	return msg
}

func TestAnnouncementPushCarriesUnreadCount(t *testing.T) {
	captures := newCapturePushes(t)
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.VAPIDPublicKey = pub
		cfg.VAPIDPrivateKey = priv
		cfg.VAPIDSubject = "mailto:test@example.com"
		cfg.PushHTTP = captures.server.Client()
	})

	// 購読の鍵は自分で作り、秘密鍵を残して復号に使う。
	subPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authSecret := make([]byte, 16)
	if _, err := rand.Read(authSecret); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{
		"p256dh": base64.RawURLEncoding.EncodeToString(subPriv.PublicKey().Bytes()),
		"auth":   base64.RawURLEncoding.EncodeToString(authSecret),
	}

	admin := adminToken(t, h)
	a := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/push-subscriptions", a, map[string]any{
		"endpoint": captures.server.URL + "/a", "keys": keys,
	}); rec.Code != http.StatusNoContent {
		t.Fatalf("subscribe %d %s", rec.Code, rec.Body.String())
	}

	send := func(title, body string) {
		t.Helper()
		msg := map[string]any{"push": true, "title": title, "body": body, "url": "/coaches"}
		testAnnouncementFirst(t, h, admin, msg)
		if rec := doJSON(t, h, http.MethodPost, "/v1/admin/announcements", admin, withAnnouncement(msg, uuid.NewString(), "送信")); rec.Code != http.StatusOK {
			t.Fatalf("send %d %s", rec.Code, rec.Body.String())
		}
	}

	send("お知らせ1", "本文1")
	got := captures.get("/a")
	if len(got) != 1 {
		t.Fatalf("pushes %d", len(got))
	}
	first := decryptPush(t, got[0], subPriv, authSecret)
	if first["unread_count"] != float64(1) {
		t.Fatalf("unread_count %+v", first)
	}
	if first["subscription_id"] == nil || first["title"] != "お知らせ1" {
		t.Fatalf("payload %+v", first)
	}
	if items, unread := listNotifications(t, h, a); unread != 1 || len(items) != 1 {
		t.Fatalf("bell unread=%d items=%d", unread, len(items))
	}

	// 2通目の時点では未読が2件になり、送る直前の総数が入る（増分の推測ではない）。
	send("お知らせ2", "本文2")
	got = captures.get("/a")
	if len(got) != 2 {
		t.Fatalf("pushes %d", len(got))
	}
	second := decryptPush(t, got[1], subPriv, authSecret)
	if second["unread_count"] != float64(2) {
		t.Fatalf("unread_count %+v", second)
	}
	if _, unread := listNotifications(t, h, a); unread != 2 {
		t.Fatalf("bell unread=%d", unread)
	}
}

// badgeHarness は、復号できる購読を1つ持つ受け手と、お知らせを送る管理者をまとめたもの。
type badgeHarness struct {
	h          http.Handler
	captures   *capturePushes
	subPriv    *ecdh.PrivateKey
	authSecret []byte
	admin      string
	userID     uuid.UUID
	tok        string
	path       string
}

func newBadgeHarness(t *testing.T) *badgeHarness {
	t.Helper()
	captures := newCapturePushes(t)
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.VAPIDPublicKey = pub
		cfg.VAPIDPrivateKey = priv
		cfg.VAPIDSubject = "mailto:test@example.com"
		cfg.PushHTTP = captures.server.Client()
	})
	subPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authSecret := make([]byte, 16)
	if _, err := rand.Read(authSecret); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{
		"p256dh": base64.RawURLEncoding.EncodeToString(subPriv.PublicKey().Bytes()),
		"auth":   base64.RawURLEncoding.EncodeToString(authSecret),
	}
	b := &badgeHarness{
		h: h, captures: captures, subPriv: subPriv, authSecret: authSecret,
		admin: adminToken(t, h), userID: uuid.New(), path: "/" + uuid.NewString(),
	}
	b.tok = token(t, b.userID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/push-subscriptions", b.tok, map[string]any{
		"endpoint": captures.server.URL + b.path, "keys": keys,
	}); rec.Code != http.StatusNoContent {
		t.Fatalf("subscribe %d %s", rec.Code, rec.Body.String())
	}
	return b
}

// announce はお知らせを1件送り、受け手に届いた最新のプッシュの unread_count を返す。
func (b *badgeHarness) announce(t *testing.T, title string) float64 {
	t.Helper()
	before := len(b.captures.get(b.path))
	msg := map[string]any{"push": true, "title": title, "body": "本文", "url": "/coaches"}
	testAnnouncementFirst(t, b.h, b.admin, msg)
	if rec := doJSON(t, b.h, http.MethodPost, "/v1/admin/announcements", b.admin, withAnnouncement(msg, uuid.NewString(), "送信")); rec.Code != http.StatusOK {
		t.Fatalf("send %d %s", rec.Code, rec.Body.String())
	}
	got := b.captures.get(b.path)
	if len(got) != before+1 {
		t.Fatalf("pushes %d, want %d", len(got), before+1)
	}
	payload := decryptPush(t, got[len(got)-1], b.subPriv, b.authSecret)
	n, ok := payload["unread_count"].(float64)
	if !ok {
		t.Fatalf("unread_count missing %+v", payload)
	}
	return n
}

// notificationCounts は GET /v1/me/notifications の件数・ベル未読数・バッジ数を返す。
// badge_count が応答に無ければ失敗にする。
func notificationCounts(t *testing.T, h http.Handler, tok string) (items int, unread, badge int64) {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me/notifications", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("notifications %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Notifications []json.RawMessage `json:"notifications"`
		UnreadCount   *int64            `json:"unread_count"`
		BadgeCount    *int64            `json:"badge_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.UnreadCount == nil || body.BadgeCount == nil {
		t.Fatalf("counts missing %s", rec.Body.String())
	}
	return len(body.Notifications), *body.UnreadCount, *body.BadgeCount
}

func expectCounts(t *testing.T, h http.Handler, tok string, items int, unread, badge int64) {
	t.Helper()
	gotItems, gotUnread, gotBadge := notificationCounts(t, h, tok)
	if gotItems != items || gotUnread != unread || gotBadge != badge {
		t.Fatalf("items=%d unread=%d badge=%d, want %d/%d/%d", gotItems, gotUnread, gotBadge, items, unread, badge)
	}
}

// T-A1〜T-A3: コーチング通知の未読もプッシュのバッジ数と badge_count に入り、ベルには入らない。
// 対象画面で読むと次の送信から減る。
func TestPushBadgeIncludesCoachingUnread(t *testing.T) {
	b := newBadgeHarness(t)
	c1 := circleNotice(t, b.userID, "message", "player", "/me/coaching", nil)
	c2 := circleNotice(t, b.userID, "message", "player", "/me/coaching", nil)
	expectCounts(t, b.h, b.tok, 0, 0, 2)

	// T-A1: ベル未読0・コーチング未読2の人にお知らせ → 送る直前の総数 3。
	if n := b.announce(t, "お知らせ1"); n != 3 {
		t.Fatalf("T-A1 payload unread_count %v, want 3", n)
	}
	expectCounts(t, b.h, b.tok, 1, 1, 3)

	// T-A2: もう1件 → 4（増分の推測ではなく数え直し）。
	if n := b.announce(t, "お知らせ2"); n != 4 {
		t.Fatalf("T-A2 payload unread_count %v, want 4", n)
	}
	expectCounts(t, b.h, b.tok, 2, 2, 4)

	// T-A3: 対象画面の取得でコーチング通知を既読にすると、その分だけ減る。
	circleGet(t, b.h, b.tok, "/v1/me/coaching")
	circleUnread(t, c1, false)
	circleUnread(t, c2, false)
	expectCounts(t, b.h, b.tok, 2, 2, 2)
	if n := b.announce(t, "お知らせ3"); n != 3 {
		t.Fatalf("T-A3 payload unread_count %v, want 3", n)
	}
	expectCounts(t, b.h, b.tok, 3, 3, 3)
}

// T-A4: 削除・非表示の投稿や削除済みコメントに紐づく未読は、ベルと同じくバッジにも入らない。
func TestPushBadgeSkipsHiddenContent(t *testing.T) {
	b := newBadgeHarness(t)
	author := uuid.New()
	deletedPost, hiddenPost, livePost := uuid.New(), uuid.New(), uuid.New()
	deletedComment := uuid.New()
	actionSeed(t, `INSERT INTO posts(id,author_id,title,body,kind,deleted_at,hidden_at) VALUES
		($1,$4,'t','b','text',now(),NULL),
		($2,$4,'t','b','text',NULL,now()),
		($3,$4,'t','b','text',NULL,NULL)`, deletedPost, hiddenPost, livePost, author)
	actionSeed(t, `INSERT INTO comments(id,post_id,author_id,body,deleted_at) VALUES($1,$2,$3,'c',now())`, deletedComment, livePost, author)
	seed := func(role string, post uuid.UUID, comment *uuid.UUID) {
		t.Helper()
		// 役割付きは既読化できる行き先（/me/coaching）にする。行き先の無い役割付き未読は可視性に関係なく数えない（本体 #2408）。
		actionSeed(t, `INSERT INTO notifications(id,recipient_id,kind,coaching_role,title,body,url,post_id,comment_id)
			VALUES(gen_random_uuid(),$1,'comment',NULLIF($2,''),'notice','',CASE WHEN $2='' THEN NULL ELSE '/me/coaching' END,$3,$4)`, b.userID, role, post, comment)
	}
	// 見えない投稿・コメントに紐づくもの（役割なし・役割付きの両方）は数えない。
	for _, role := range []string{"", "player"} {
		seed(role, deletedPost, nil)
		seed(role, hiddenPost, nil)
		seed(role, livePost, &deletedComment)
	}
	// 見える投稿に紐づくものは数える（役割なし1・役割付き1）。
	seed("", livePost, nil)
	seed("player", livePost, nil)
	expectCounts(t, b.h, b.tok, 1, 1, 2)
	if n := b.announce(t, "お知らせ"); n != 3 {
		t.Fatalf("T-A4 payload unread_count %v, want 3", n)
	}
	expectCounts(t, b.h, b.tok, 2, 2, 3)
}

// T-A5: 通知が0件の人でも badge_count は 0 で返り、unread_count と一致する。
func TestBadgeCountZeroWithoutNotifications(t *testing.T) {
	h := setup(t)
	tok := token(t, uuid.New())
	items, unread, badge := notificationCounts(t, h, tok)
	if items != 0 || unread != 0 || badge != 0 {
		t.Fatalf("items=%d unread=%d badge=%d", items, unread, badge)
	}
}

func TestPushBadgeT11WithdrawnCoachUnread(t *testing.T) {
	b := newBadgeHarness(t)
	seedCoachStatus(t, b.userID, "withdrawn")
	ordinary := circleNotice(t, b.userID, "message", "", "/admin", nil)
	player := circleNotice(t, b.userID, "message", "player", "/me/coaching", nil)
	coach := circleNotice(t, b.userID, "message", "coach", "/coach/price", nil)

	expectCounts(t, b.h, b.tok, 1, 1, 2)
	circleUnread(t, coach, true)
	if n := b.announce(t, "お知らせ"); n != 3 {
		t.Fatalf("T11 payload unread_count %v, want 3", n)
	}
	expectCounts(t, b.h, b.tok, 2, 2, 3)
	circleUnread(t, ordinary, true)
	circleUnread(t, player, true)
	circleUnread(t, coach, true)
}

func TestPushBadgeT12ExcludesOtherNonApprovedCoachUnread(t *testing.T) {
	for _, status := range []string{"pending", "rejected", "suspended", "ended", "no-coach-row"} {
		t.Run(status, func(t *testing.T) {
			b := newBadgeHarness(t)
			if status != "no-coach-row" {
				seedCoachStatus(t, b.userID, status)
			}
			circleNotice(t, b.userID, "message", "coach", "/coach/price", nil)
			circleNotice(t, b.userID, "message", "player", "/me/coaching", nil)
			expectCounts(t, b.h, b.tok, 0, 0, 1)
		})
	}
}

func TestPushBadgeT13ApprovedCoachUnreadRemainsCounted(t *testing.T) {
	for _, onDuty := range []bool{true, false} {
		t.Run(map[bool]string{true: "on-duty", false: "off-duty"}[onDuty], func(t *testing.T) {
			b := newBadgeHarness(t)
			seedCoachStatus(t, b.userID, "approved")
			if !onDuty {
				actionSeed(t, `UPDATE coach_profiles SET on_duty=false WHERE profile_id=$1`, b.userID)
			}
			circleNotice(t, b.userID, "message", "coach", "/coach/price", nil)
			circleNotice(t, b.userID, "message", "player", "/me/coaching", nil)
			expectCounts(t, b.h, b.tok, 0, 0, 2)
		})
	}
}

func TestPushBadgeT14UnreadCountReturnsWithApproval(t *testing.T) {
	b := newBadgeHarness(t)
	seedCoachStatus(t, b.userID, "withdrawn")
	notice := circleNotice(t, b.userID, "message", "coach", "/coach/price", nil)

	expectCounts(t, b.h, b.tok, 0, 0, 0)
	circleUnread(t, notice, true)
	actionSeed(t, `UPDATE coach_profiles SET status='approved' WHERE profile_id=$1`, b.userID)
	expectCounts(t, b.h, b.tok, 0, 0, 1)
	circleUnread(t, notice, true)
	actionSeed(t, `UPDATE coach_profiles SET status='withdrawn' WHERE profile_id=$1`, b.userID)
	expectCounts(t, b.h, b.tok, 0, 0, 0)
	circleUnread(t, notice, true)
}
