package httpx_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// 退会の未送金チェックが USD などの合意通貨の報酬・送金も見ること（本体 #2347）。
// 円の未送金と同じ 409 coach_earnings_unpaid・同じ文言で止め、止めたときは何も消さない。
// 送金が済めば退会でき、報酬・送金の記録（coach_id に FK なし）は退会後も残る。

const usdUnpaidOverseasMessage = "まだ送金していないコーチの報酬があります。残りの報酬は運営が Wise で送金します。送金が済んでから退会してください。期限を過ぎても届かない場合はお問い合わせください"

func usdRemittance(t *testing.T, coachID uuid.UUID, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	sentAt := "NULL"
	if status == "sent" {
		sentAt = "now()"
	}
	execSQLArgs(t, `INSERT INTO coach_remittances (id,coach_id,currency,amount_minor,route,status,idempotency_key,sent_at)
		VALUES ($1,$2,'USD',1000,'wise',$3,$4,`+sentAt+`)`, id, coachID, status, "rem:"+id.String())
	return id
}

// usdReward は USD 報酬を1行積む。cancel は取消額（cancelled は全額、partially_cancelled は一部）。
func usdReward(t *testing.T, coachID uuid.UUID, currency, status string, reward, cancel int64, remittance *uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_reward_records (id,coach_id,order_id,unit_id,unit_kind,base_currency,base_amount_minor,
		rate_bps,reward_amount_minor,cancellation_minor,status,route,closing_date,pay_earliest,pay_latest,completed_at,
		remittance_id,idempotency_key)
		VALUES ($1,$2,$3,'u1','single',$4,2000,5000,$5,$6,$7,'wise',CURRENT_DATE,CURRENT_DATE,CURRENT_DATE+30,now(),$8,$9)`,
		id, coachID, "ord_"+id.String(), currency, reward, cancel, status, remittance, "reward:"+id.String())
	return id
}

func assertWithdrawBlocked(t *testing.T, h http.Handler, coachID uuid.UUID, tok, message string) {
	t.Helper()
	rec := deleteSettlementAccount(t, h, tok)
	var got struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusConflict || err != nil ||
		got.Error.Code != "coach_earnings_unpaid" || got.Error.Message != message {
		t.Fatalf("delete %d %s (%v)", rec.Code, rec.Body, err)
	}
	// 応答は1件だけ（円と USD の両方が未送金でもエラーを重ねない）。
	if strings.Count(rec.Body.String(), "coach_earnings_unpaid") != 1 {
		t.Fatalf("error repeated: %s", rec.Body)
	}
	var profiles, coaches int
	queryRowArgs(t, `SELECT count(*) FROM profiles WHERE id=$1`, []any{coachID}, &profiles)
	queryRowArgs(t, `SELECT count(*) FROM coach_profiles WHERE profile_id=$1`, []any{coachID}, &coaches)
	if profiles != 1 || coaches != 1 {
		t.Fatalf("blocked withdraw removed rows: profiles=%d coach_profiles=%d", profiles, coaches)
	}
}

func TestWithdrawBlockedByUnpaidUSDReward(t *testing.T) {
	h, _ := setupStripe(t)
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, coach uuid.UUID)
	}{
		// 1. 未送金の USD 報酬（accrued・送金未紐づけ）
		{"accrued", func(t *testing.T, c uuid.UUID) { usdReward(t, c, "USD", "accrued", 1000, 0, nil) }},
		// 2. 一部取消しで残額がある USD 報酬
		{"partially cancelled", func(t *testing.T, c uuid.UUID) { usdReward(t, c, "USD", "partially_cancelled", 1000, 400, nil) }},
		// 3. 未完了の送金（pending。紐づいた報酬は accrued のまま）
		{"remittance pending", func(t *testing.T, c uuid.UUID) {
			rem := usdRemittance(t, c, "pending")
			usdReward(t, c, "USD", "accrued", 1000, 0, &rem)
		}},
		// 4. 失敗した送金（failed は同じ金額で再送する状態）
		{"remittance failed", func(t *testing.T, c uuid.UUID) {
			rem := usdRemittance(t, c, "failed")
			usdReward(t, c, "USD", "accrued", 1000, 0, &rem)
		}},
		// 8. 円と USD の両方が未送金
		{"yen and usd", func(t *testing.T, c uuid.UUID) {
			settlementEarning(t, c, 500)
			usdReward(t, c, "USD", "accrued", 1000, 0, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coach, tok := settlementCoach(t, h, "withdrawn", "US")
			tc.setup(t, coach)
			assertWithdrawBlocked(t, h, coach, tok, usdUnpaidOverseasMessage)
		})
	}
}

// コーチとして活動中の海外コーチは、円と同じ既定の文言（先に「コーチをやめる」）で止める。
func TestWithdrawBlockedByUnpaidUSDRewardActiveCoach(t *testing.T) {
	h, _ := setupStripe(t)
	coach, tok := settlementCoach(t, h, "approved", "US")
	usdReward(t, coach, "USD", "accrued", 1000, 0, nil)
	assertWithdrawBlocked(t, h, coach, tok, "まだ送金していないコーチの報酬があります。コーチとして活動中なら先に「コーチをやめる」を手続きしてください。残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください")
}

func TestWithdrawAllowedWithoutUnpaidUSDReward(t *testing.T) {
	h, _ := setupStripe(t)
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, coach uuid.UUID) (rewards, remittances int)
	}{
		// 5. 送金済み（sent）で報酬も paid。退会でき、記録は残る。
		{"paid", func(t *testing.T, c uuid.UUID) (int, int) {
			rem := usdRemittance(t, c, "sent")
			usdReward(t, c, "USD", "paid", 1000, 0, &rem)
			usdReward(t, c, "USD", "paid", 500, 0, &rem)
			return 2, 1
		}},
		// 6. 取消し済みだけ
		{"cancelled only", func(t *testing.T, c uuid.UUID) (int, int) {
			usdReward(t, c, "USD", "cancelled", 1000, 1000, nil)
			return 1, 0
		}},
		// 純額0の行は送金候補にならない（adminCreateCoachRemittance が飛ばす）ので止めない。
		{"zero net", func(t *testing.T, c uuid.UUID) (int, int) {
			usdReward(t, c, "USD", "accrued", 0, 0, nil)
			return 1, 0
		}},
		// 円の報酬は coach_earnings / coach_payouts で見る。合意通貨表の JPY 行では止めない。
		{"jpy record", func(t *testing.T, c uuid.UUID) (int, int) {
			usdReward(t, c, "JPY", "accrued", 1000, 0, nil)
			return 1, 0
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coach, tok := settlementCoach(t, h, "withdrawn", "US")
			wantRewards, wantRemittances := tc.setup(t, coach)
			if rec := deleteSettlementAccount(t, h, tok); rec.Code != http.StatusOK {
				t.Fatalf("delete %d %s", rec.Code, rec.Body)
			}
			var profiles, rewards, remittances int
			queryRowArgs(t, `SELECT count(*) FROM profiles WHERE id=$1`, []any{coach}, &profiles)
			if profiles != 0 {
				t.Fatal("profile remains after withdraw")
			}
			// 税務・会計の記録として退会後も残す（000248、coach_id に FK なし）。
			queryRowArgs(t, `SELECT count(*) FROM coach_reward_records WHERE coach_id=$1`, []any{coach}, &rewards)
			queryRowArgs(t, `SELECT count(*) FROM coach_remittances WHERE coach_id=$1`, []any{coach}, &remittances)
			if rewards != wantRewards || remittances != wantRemittances {
				t.Fatalf("records after withdraw: rewards=%d want %d, remittances=%d want %d", rewards, wantRewards, remittances, wantRemittances)
			}
		})
	}
}

// 7. 円の未送金だけでも従来どおり止まる。 9. 報酬のない選手は従来どおり退会できる。
func TestWithdrawUnpaidCheckRegression(t *testing.T) {
	h, _ := setupStripe(t)
	coach, tok := settlementCoach(t, h, "withdrawn", "US")
	settlementEarning(t, coach, 500)
	assertWithdrawBlocked(t, h, coach, tok, usdUnpaidOverseasMessage)

	player, playerTok := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	if rec := deleteSettlementAccount(t, h, playerTok); rec.Code != http.StatusOK {
		t.Fatalf("player delete %d %s", rec.Code, rec.Body)
	}
	var profiles int
	queryRowArgs(t, `SELECT count(*) FROM profiles WHERE id=$1`, []any{player}, &profiles)
	if profiles != 0 {
		t.Fatal("player profile remains")
	}
}

// 10. 止めたときの文言は英語の辞書（Web の lib/i18n-en.ts）にあり、英語表示では英語で出る。
// 表示言語は既存どおり Web が API の日本語文を辞書で引いて決める（lib/api.ts localizedApiMessage）。
func TestWithdrawUnpaidMessagesHaveEnglish(t *testing.T) {
	dict, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "lib", "i18n-en.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ja := range []string{
		usdUnpaidOverseasMessage,
		"まだ送金していないコーチの報酬があります。コーチとして活動中なら先に「コーチをやめる」を手続きしてください。残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください",
	} {
		if !strings.Contains(string(dict), `"`+ja+`":`) {
			t.Fatalf("English missing for %q", ja)
		}
	}
}
