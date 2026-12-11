package identityvault

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// T16（本体 #1557）：未期限切れの海外提供記録（29条記録）があるコーチの身元は、
// 現行5年保持を過ぎても消えない。記録が期限切れになれば5年ルールどおり消える。
// 主DBが読めないときは消さない（fail closed）。
func TestCleanupKeepsIdentityWhileForeignProvisionActive(t *testing.T) {
	ctx := context.Background()
	main, vault := testDatabases(t)
	coach := uuid.New()
	execTest(t, main, "INSERT INTO profiles(id) VALUES ($1)", coach)
	execTest(t, vault, `INSERT INTO identity_vault.identities
		(coach_id,key_id,legal_name_enc,address_enc,ended_at,last_transaction_at)
		VALUES ($1,'test','\\x01','\\x02',now()-interval '6 years',now()-interval '6 years')`, coach)
	execTest(t, main, "SELECT identity_boundary.mark_retired($1)", coach)
	execTest(t, main, `UPDATE identity_boundary.retirement
		SET ended_at=now()-interval '6 years',last_transaction_at=now()-interval '6 years' WHERE coach_id=$1`, coach)
	// 未期限切れの提供記録（最後の提供が1年前）。
	execTest(t, main, `INSERT INTO foreign_provision_records
		(id,user_id,coach_id,coach_display_name,coach_country_code,ref_type,ref_id,
		 consent_version,consent_label,data_items,consented_by,consented_at,provided_at,last_provided_at)
		VALUES ($1,$2,$3,'Coach','US','review',$4,'foreign-coach-2026-12b','label',ARRAY['video'],$2,
			now()-interval '1 year',now()-interval '1 year',now()-interval '1 year')`,
		uuid.New(), uuid.New(), coach, uuid.New())

	svc := &Service{main: main, vault: vault}
	cutoff := time.Now().In(jst).AddDate(-5, 0, 0)
	identityExists := func() bool {
		var exists bool
		if err := vault.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM identity_vault.identities WHERE coach_id=$1)", coach).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		return exists
	}

	if err := svc.cleanupCoach(ctx, coach, cutoff); err != nil {
		t.Fatal(err)
	}
	if !identityExists() {
		t.Fatal("identity deleted while foreign provision record is active")
	}

	// 主DBが読めないときはエラーになり、消えない。
	broken, err := pgxpool.New(ctx, main.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	if err := (&Service{main: broken, vault: vault}).cleanupCoach(ctx, coach, cutoff); err == nil {
		t.Fatal("cleanup must fail when the main database is unreadable")
	}
	if !identityExists() {
		t.Fatal("identity deleted despite main database failure")
	}

	// 提供記録が3年を過ぎれば、5年ルールどおり消える。
	execTest(t, main, `UPDATE foreign_provision_records
		SET provided_at=now()-interval '4 years',last_provided_at=now()-interval '4 years' WHERE coach_id=$1`, coach)
	if err := svc.cleanupCoach(ctx, coach, cutoff); err != nil {
		t.Fatal(err)
	}
	if identityExists() {
		t.Fatal("identity kept after both retentions expired")
	}
}
