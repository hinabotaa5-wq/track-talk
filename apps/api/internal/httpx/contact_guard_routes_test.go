package httpx_test

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"net/http"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// 連絡先ガード（looksLikeContact）をかける書き込みルートと、かけない書き込みルート（本体 #1468 D-3・監査 T-05）。
// 運営（/admin/）以外の書き込みルート（GET・HEAD・OPTIONS 以外）を chi.Walk で全部数え、どちらかの表に必ず載せる。
// ルートを足したら、本文を受け取るならガードをかけて contactGuardedRoutes に、受け取らないなら理由を書いて
// contactUnguardedWriteRoutes に足す（どちらにもないとこのテストが落ちる）。
var contactGuardedRoutes = map[string]string{
	"POST /v1/coach/applications":                                      "コーチ応募の公開欄（自己紹介・実績など）",
	"PUT /v1/coach/me/availability":                                    "受付日のメモ",
	"PUT /v1/coach/me/offers":                                          "添削項目・見本動画の見どころ（変更申請）",
	"POST /v1/coach/me/plans":                                          "継続プランの公開欄",
	"PATCH /v1/coach/me/plans/{id}":                                    "継続プランの公開欄",
	"POST /v1/coaching/contracts/{id}/in-person":                       "対面サポートの会場名・地域・集合方法（本体 #1483）",
	"POST /v1/coaching/requests/{id}/feedback":                         "返却後の匿名の感想（本体 #911・#1483）",
	"PUT /v1/coach/me/profile":                                         "コーチの公開プロフィール（ひとことなど）",
	"PUT /v1/coach/me/support-consult":                                 "追加相談の受付設定の説明文",
	"POST /v1/coach/requests/{id}/info-request":                        "コーチからの内容確認（差し戻し）の本文",
	"POST /v1/coach/requests/{id}/withdraw":                            "コーチが依頼を辞退する理由",
	"POST /v1/coaching/consultations/{id}/{action}":                    "追加相談の本文",
	"POST /v1/coaching/contracts":                                      "継続プラン申込の目標・現在の記録・相談したいこと",
	"POST /v1/coaching/contracts/{id}/absences":                        "コーチの休止の理由",
	"POST /v1/coaching/contracts/{id}/consultations":                   "追加相談の下書き本文",
	"POST /v1/coaching/contracts/{id}/messages":                        "継続プランのメッセージ",
	"POST /v1/coaching/requests":                                       "添削申込の相談内容・選手の説明・意識していることなど（スタンダード・プレミアム）",
	"POST /v1/coaching/requests/{id}/clarification":                    "選手からの補足",
	"POST /v1/coaching/requests/{id}/consultations":                    "追加相談の下書き本文",
	"POST /v1/coaching/requests/{id}/response":                         "コーチの回答本文（スタンダード・プレミアム）",
	"POST /v1/coaching/requests/{id}/resubmit":                         "差し戻し後に直した相談内容",
	"POST /v1/guardian/{token}/contracts/{id}/messages":                "保護者からのメッセージ",
	"POST /v1/posts/{id}/practice/applications/{applicationID}/rating": "合同練習の評価コメント",
	"POST /v1/posts/{id}/comments":                                     "大会実況スレッド（kind=meet）へのコメント（本体 #2193）",
	"PATCH /v1/comments/{id}":                                          "大会実況スレッド（kind=meet）へのコメントの編集（本体 #2193）",
	"POST /v1/support-consults":                                        "サポート相談の自由記述（大会名・けが・悩み・コーチへの質問）",
	"POST /v1/support-consults/{id}/answer":                            "サポート相談への回答",
	"POST /v1/support-consults/{id}/ask":                               "サポート相談のコーチからの質問",
	"POST /v1/support-consults/{id}/propose":                           "サポート相談の提案内容",
}

const (
	noGuardInternal          = "内部ジョブ・外部サービスからの呼び出しで、利用者の本文を受け取らない"
	noGuardAccount           = "自分のアカウント設定で、コーチと利用者の間に届く本文がない"
	noGuardOperation         = "操作（承諾・取消・決済・評価の数値・コードや写真の指定など）だけで、自由記述の本文を受け取らない"
	noGuardGuardianOperation = "保護者の同意・取消・決済の操作で、自由記述の本文を受け取らない"
	noGuardToOperator        = "運営者あての通報・問い合わせ・要望で、コーチや利用者には届かない"
	noGuardOutsideCoaching   = "コーチングの外（投稿・コメント・記録・けがのグループ・商品レビュー）で、添削のやりとりの連絡先ガードの対象外"
	noGuardUpload            = "アップロードの署名・状態確認で、本文を受け取らない"
)

var contactUnguardedWriteRoutes = map[string]string{
	"POST /internal/auth/before-user-created":  noGuardInternal,
	"POST /internal/coaching/tick":             noGuardInternal,
	"POST /internal/daily-usage-summary":       noGuardInternal,
	"POST /internal/identity-view-notice":      noGuardInternal,
	"POST /internal/monthly-reminder":          noGuardInternal,
	"POST /internal/security/check":            noGuardInternal,
	"POST /internal/storage/retention-notices": noGuardInternal,
	"POST /internal/storage/cleanup":           noGuardInternal,
	"POST /webhooks/stripe":                    noGuardInternal,
	"POST /webhooks/stripe/connect":            noGuardInternal,
	"POST /v1/auth/signup":                     noGuardAccount,
	"POST /v1/age-assessments":                 noGuardAccount,
	"PATCH /v1/me":                             noGuardAccount,
	"DELETE /v1/me":                            noGuardAccount,
	"PUT /v1/me/birth-month":                   noGuardAccount,
	"POST /v1/me/coach-email-code":             noGuardAccount,
	"POST /v1/me/coach-email-code/verify":      noGuardAccount,
	// 動画保持の操作は文面版・日数・同意の真偽と対象 ID のみを受け付ける。
	"POST /v1/me/consents/documents/refuse":                             noGuardAccount,
	"POST /v1/me/consents/documents":                                    noGuardAccount,
	"POST /v1/me/consents/residence":                                    noGuardAccount,
	"POST /v1/me/consents/residence/start":                              noGuardAccount,
	"POST /v1/me/consents/overseas":                                     noGuardAccount,
	"POST /v1/me/health-consent":                                        noGuardAccount,
	"POST /v1/me/residence/google-registration":                         noGuardAccount,
	"PATCH /v1/me/locale":                                               noGuardAccount,
	"PUT /v1/me/notification-settings/{category}":                       noGuardAccount,
	"POST /v1/me/notifications/read":                                    noGuardAccount,
	"POST /v1/me/notifications/{id}/read":                               noGuardAccount,
	"POST /v1/me/password":                                              noGuardAccount,
	"POST /v1/me/push-subscriptions":                                    noGuardAccount,
	"DELETE /v1/me/push-subscriptions":                                  noGuardAccount,
	"POST /v1/me/push-subscriptions/test":                               noGuardAccount,
	"POST /v1/me/guardian-link":                                         noGuardAccount,
	"POST /v1/coach/contracts/{id}/accept":                              noGuardOperation,
	"POST /v1/coach/contracts/{id}/decline":                             noGuardOperation,
	"POST /v1/coach/invite":                                             noGuardOperation,
	"PATCH /v1/coach/me":                                                noGuardOperation,
	"POST /v1/coach/me/offers/withdraw":                                 noGuardOperation,
	"PUT /v1/coach/me/photo":                                            noGuardOperation,
	"PUT /v1/coach/me/photos":                                           noGuardOperation,
	"POST /v1/coach/me/pledge":                                          noGuardOperation,
	"PUT /v1/coach/me/prices/{plan}":                                    noGuardOperation,
	"POST /v1/coach/me/prices/{plan}/withdraw":                          noGuardOperation,
	"POST /v1/coach/me/prices/preview":                                  noGuardOperation,
	"PATCH /v1/coach/me/services":                                       noGuardOperation,
	"POST /v1/coach/me/withdraw":                                        noGuardOperation,
	"POST /v1/coach/requests/{id}/start":                                noGuardOperation,
	"POST /v1/coach/stripe/onboarding":                                  noGuardOperation,
	"POST /v1/coaching/consultations/{id}/checkout":                     noGuardOperation,
	"POST /v1/coaching/consultations/{id}/submit":                       noGuardOperation,
	"POST /v1/coaching/contracts/{id}/absences/{aid}/coach-consent":     noGuardOperation,
	"POST /v1/coaching/contracts/{id}/absences/{aid}/consent":           noGuardOperation,
	"POST /v1/coaching/contracts/{id}/calls/{cid}/{action}":             noGuardOperation,
	"POST /v1/coaching/contracts/{id}/cancel":                           noGuardOperation,
	"POST /v1/coaching/contracts/{id}/checkout":                         noGuardOperation,
	"POST /v1/coaching/contracts/{id}/in-person/{cid}/{action}":         noGuardOperation,
	"POST /v1/coaching/contracts/{id}/rating":                           noGuardOperation,
	"POST /v1/coaching/contracts/{id}/sense-notes/{note_id}/share":      noGuardOperation,
	"POST /v1/coaching/referrals/check":                                 noGuardOperation,
	"POST /v1/coaching/requests/{id}/cancel":                            noGuardOperation,
	"POST /v1/coaching/requests/{id}/checkout":                          noGuardOperation,
	"POST /v1/coaching/requests/{id}/helpful":                           noGuardOperation,
	"POST /v1/coaching/requests/{id}/payment/sync":                      noGuardOperation,
	"POST /v1/coaching/requests/{id}/rating":                            noGuardOperation,
	"POST /v1/support-consults/{id}/accept":                             noGuardOperation,
	"POST /v1/support-consults/{id}/decline":                            noGuardOperation,
	"POST /v1/support-consults/{id}/send-to-guardian":                   noGuardOperation,
	"POST /v1/support-consults/{id}/withdraw":                           noGuardOperation,
	"PATCH /v1/guardian/{token}":                                        noGuardGuardianOperation,
	"POST /v1/guardian/{token}/consent":                                 noGuardGuardianOperation,
	"POST /v1/guardian/{token}/consultations/{id}/checkout":             noGuardGuardianOperation,
	"POST /v1/guardian/{token}/contracts/{id}/absences/{aid}/consent":   noGuardGuardianOperation,
	"POST /v1/guardian/{token}/contracts/{id}/calls/{cid}/{action}":     noGuardGuardianOperation,
	"POST /v1/guardian/{token}/contracts/{id}/checkout":                 noGuardGuardianOperation,
	"POST /v1/guardian/{token}/contracts/{id}/consent":                  noGuardGuardianOperation,
	"POST /v1/guardian/{token}/contracts/{id}/decline":                  noGuardGuardianOperation,
	"POST /v1/guardian/{token}/contracts/{id}/in-person/{cid}/{action}": noGuardGuardianOperation,
	"POST /v1/guardian/{token}/decline":                                 noGuardGuardianOperation,
	"POST /v1/guardian/{token}/revoke":                                  noGuardGuardianOperation,
	"POST /v1/guardian/{token}/support-consults/{id}/consent":           noGuardGuardianOperation,
	"POST /v1/guardian/{token}/support-consults/{id}/decline":           noGuardGuardianOperation,
	"POST /v1/guardian/{token}/consultations/{id}/report":               noGuardToOperator,
	"POST /v1/guardian/{token}/messages/{mid}/report":                   noGuardToOperator,
	"POST /v1/me/inquiries":                                             noGuardToOperator,
	"POST /v1/coach/chargeback-determinations/{id}/objection":           noGuardToOperator,
	"POST /v1/reports":                                                  noGuardToOperator,
	"POST /v1/product-requests":                                         noGuardToOperator,
	// 過失判定への異議で、運営者あて（相手には届かない）
	"POST /v1/coach/support-contracts/{id}/objection": "過失判定への異議で、運営者あて（相手には届かない）",
	// オンライン通話の参加 URL を渡す欄で、URL を書くこと自体が目的
	"POST /v1/coaching/contracts/{id}/calls": "オンライン通話の参加 URL を渡す欄で、URL を書くこと自体が目的",
	// 対面サポートの会場名・地域・集合方法。継続プランは提供終了（#1321）で新規の利用がなく、本 Issue ではガードの挙動を変えない
	// 返却後の匿名の感想（本体 #911）。本 Issue ではガードの挙動を変えない
	"DELETE /v1/comments/{id}":                                          noGuardOutsideCoaching,
	"POST /v1/injury/groups/{part}/join":                                noGuardOutsideCoaching,
	"PATCH /v1/injury/groups/{part}/me":                                 noGuardOutsideCoaching,
	"DELETE /v1/injury/groups/{part}/me":                                noGuardOutsideCoaching,
	"POST /v1/injury/groups/{part}/posts":                               noGuardOutsideCoaching,
	"POST /v1/me/race-records":                                          noGuardOutsideCoaching,
	"PATCH /v1/me/race-records/{id}":                                    noGuardOutsideCoaching,
	"DELETE /v1/me/race-records/{id}":                                   noGuardOutsideCoaching,
	"POST /v1/me/sense-notes":                                           noGuardOutsideCoaching,
	"POST /v1/me/sense-notes/summaries/{id}/regenerate":                 noGuardOutsideCoaching,
	"POST /v1/me/sense-notes/summary":                                   noGuardOutsideCoaching,
	"DELETE /v1/me/sense-notes/{id}":                                    noGuardOutsideCoaching,
	"POST /v1/posts":                                                    noGuardOutsideCoaching,
	"POST /v1/posts/instagram":                                          noGuardOutsideCoaching,
	"POST /v1/posts/x":                                                  noGuardOutsideCoaching,
	"POST /v1/posts/youtube":                                            noGuardOutsideCoaching,
	"DELETE /v1/posts/{id}":                                             noGuardOutsideCoaching,
	"PATCH /v1/posts/{id}":                                              noGuardOutsideCoaching,
	"POST /v1/posts/{id}/injury/updates":                                noGuardOutsideCoaching,
	"PATCH /v1/posts/{id}/injury/updates/{updateID}":                    noGuardOutsideCoaching,
	"DELETE /v1/posts/{id}/injury/updates/{updateID}":                   noGuardOutsideCoaching,
	"DELETE /v1/posts/{id}/likes":                                       noGuardOutsideCoaching,
	"POST /v1/posts/{id}/likes":                                         noGuardOutsideCoaching,
	"POST /v1/posts/{id}/practice/applications":                         noGuardOutsideCoaching,
	"POST /v1/posts/{id}/practice/applications/{applicationID}/accept":  noGuardOutsideCoaching,
	"POST /v1/posts/{id}/practice/applications/{applicationID}/decline": noGuardOutsideCoaching,
	"POST /v1/posts/{id}/practice/dissolve":                             noGuardOutsideCoaching,
	"POST /v1/posts/{id}/saves":                                         noGuardOutsideCoaching,
	"DELETE /v1/posts/{id}/saves":                                       noGuardOutsideCoaching,
	"DELETE /v1/product-reviews/{id}":                                   noGuardOutsideCoaching,
	"POST /v1/products/{id}/reviews":                                    noGuardOutsideCoaching,
	"POST /v1/coach/requests/{id}/annotation-photos":                    "注釈写真の画像だけを受け取る（本文なし。書き込みは画像として焼き込まれ、機械確認の対象外と規約第6条第5項に明記）",
	"POST /v1/uploads/coaching-video":                                   noGuardUpload,
	"POST /v1/uploads/image":                                            noGuardUpload,
	"POST /v1/uploads/video":                                            noGuardUpload,
	"POST /v1/uploads/video/status":                                     noGuardUpload,
	// 米国 sales tax の見積りで、請求先住所は保存せずコーチにも届かない（A07）
	"POST /v1/coaching/health-check":        "健康情報の事前確認で、本文は保存せずコーチにも届かない（#1891）",
	"POST /v1/coaching/translation-consent": "進行中の申込み1件への翻訳同意の記録で、コーチに届く本文がない（#2023）",
	"POST /v1/coaching/us-tax-quote":        "米国 sales tax 見積りの請求先住所で、保存せずコーチにも届く本文がない",
	// 権利行使請求は運営者あてで、コーチや利用者には届かない（A21）
	"POST /v1/me/privacy-requests":             noGuardToOperator,
	"POST /v1/me/privacy-requests/{id}/appeal": noGuardToOperator,
	"POST /v1/me/promotional-email/opt-out":    noGuardAccount,
}

// TestContactGuardCoversWriteRoutes は、運営以外の書き込みルートがすべて上の2つの表のどちらかにあり、
// contactGuardedRoutes のハンドラからは looksLikeContact に（パッケージ内の呼び出しをたどって）届き、
// contactUnguardedWriteRoutes のハンドラからは届かないことを確かめる。
// 呼び出しのたどり方は名前だけで見る（同名のメソッドは区別しない）ので、届く側に寄せた判定になる。
// 訳文を空にする dropContactLike・dropContactLikeTranslation は受け取った本文のガードではないので、たどらない。
func TestContactGuardCoversWriteRoutes(t *testing.T) {
	reaches := contactGuardReachability(t)

	h := httpx.New(config.Config{}, nil, nil)
	routes, ok := h.(chi.Routes)
	if !ok {
		t.Fatalf("handler is %T, not chi.Routes", h)
	}
	var got []string
	err := chi.Walk(routes, func(method, route string, handler http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions || strings.Contains(route, "/admin/") {
			return nil
		}
		key := method + " " + route
		got = append(got, key)
		name := contactGuardHandlerName(t, key, handler)
		_, guarded := contactGuardedRoutes[key]
		_, unguarded := contactUnguardedWriteRoutes[key]
		switch {
		case guarded && unguarded:
			t.Errorf("%s（%s）が両方の表にある", key, name)
		case !guarded && !unguarded:
			t.Errorf("%s（%s）がどちらの表にもない。本文を受け取るなら looksLikeContact をかけて contactGuardedRoutes に、受け取らないなら理由を書いて contactUnguardedWriteRoutes に足す", key, name)
		case guarded && !reaches(name):
			t.Errorf("%s（%s）から looksLikeContact に届かない（連絡先ガードの付け忘れ）", key, name)
		case unguarded && reaches(name):
			t.Errorf("%s（%s）は looksLikeContact に届くのに contactUnguardedWriteRoutes にある。contactGuardedRoutes へ移す", key, name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []map[string]string{contactGuardedRoutes, contactUnguardedWriteRoutes} {
		for key := range table {
			if !slices.Contains(got, key) {
				t.Errorf("表の %s がルートにない（ルートを消したら表からも消す）", key)
			}
		}
	}
	// 件数は手で固定しない（本体 #1977）。上の照合で「全書き込みルートがどちらか一方の表にある」ことは保証済みなので、
	// ここでは重複登録などで両者の数がずれていないかだけを見る。
	if len(got) != len(contactGuardedRoutes)+len(contactUnguardedWriteRoutes) {
		t.Fatalf("書き込みルート %d 件に対し、表は contactGuardedRoutes %d 件＋contactUnguardedWriteRoutes %d 件。同じルートの重複登録がないか確かめる",
			len(got), len(contactGuardedRoutes), len(contactUnguardedWriteRoutes))
	}
}

// contactGuardHandlerName は、ルートのハンドラ（s.xxx のメソッド値）のメソッド名を返す。
func contactGuardHandlerName(t *testing.T, key string, handler http.Handler) string {
	t.Helper()
	f, ok := handler.(http.HandlerFunc)
	if !ok {
		t.Fatalf("%s: handler is %T, not http.HandlerFunc", key, handler)
	}
	name := runtime.FuncForPC(reflect.ValueOf(f).Pointer()).Name()
	if !strings.HasSuffix(name, "-fm") {
		t.Fatalf("%s: handler %s is not a method value", key, name)
	}
	name = strings.TrimSuffix(name, "-fm")
	return name[strings.LastIndex(name, ".")+1:]
}

// contactGuardReachability は、このパッケージ（テスト以外）のソースから関数・メソッドの呼び出しの表を作り、
// メソッド名を受け取って looksLikeContact に届くかを返す関数を返す。
func contactGuardReachability(t *testing.T) func(method string) bool {
	t.Helper()
	const target = "F:looksLikeContact"
	skip := map[string]bool{"F:dropContactLike": true, "F:dropContactLikeTranslation": true}
	key := func(fd *ast.FuncDecl) string {
		if fd.Recv != nil {
			return "M:" + fd.Name.Name
		}
		return "F:" + fd.Name.Name
	}
	type decl struct {
		fd      *ast.FuncDecl
		imports map[string]bool
	}
	decls := map[string][]decl{}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, n, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		imports := map[string]bool{}
		for _, im := range file.Imports {
			path := strings.Trim(im.Path.Value, `"`)
			name := path[strings.LastIndex(path, "/")+1:]
			if im.Name != nil {
				name = im.Name.Name
			}
			imports[name] = true
		}
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				decls[key(fd)] = append(decls[key(fd)], decl{fd, imports})
			}
		}
	}
	if _, ok := decls[target]; !ok {
		t.Fatal("looksLikeContact が見つからない")
	}
	calls := map[string]map[string]bool{}
	for name, ds := range decls {
		calls[name] = map[string]bool{}
		for _, d := range ds {
			var visit func(ast.Node) bool
			visit = func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					// 他パッケージの関数（db.New など）はたどらない。
					if id, ok := x.X.(*ast.Ident); ok && d.imports[id.Name] {
						return false
					}
					if _, ok := decls["M:"+x.Sel.Name]; ok {
						calls[name]["M:"+x.Sel.Name] = true
					}
					ast.Inspect(x.X, visit)
					return false
				case *ast.Ident:
					// 呼び出しだけでなく、関数値として渡す場合も含める。
					if _, ok := decls["F:"+x.Name]; ok {
						calls[name]["F:"+x.Name] = true
					}
				}
				return true
			}
			ast.Inspect(d.fd.Body, visit)
		}
	}
	memo := map[string]bool{}
	return func(method string) bool {
		if v, ok := memo[method]; ok {
			return v
		}
		seen := map[string]bool{}
		var walk func(string) bool
		walk = func(n string) bool {
			if n == target {
				return true
			}
			if seen[n] || skip[n] {
				return false
			}
			seen[n] = true
			for m := range calls[n] {
				if walk(m) {
					return true
				}
			}
			return false
		}
		memo[method] = walk("M:" + method)
		return memo[method]
	}
}
