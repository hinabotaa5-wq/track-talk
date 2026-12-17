// Command dbmigrate は、本番 DB に未適用の migration を当てる Cloud Run Job の本体（ops #63）。
//
// 公開 API は DATABASE_MIGRATIONS_EXTERNAL=true で起動時に migration を流さないため、
// migration はこのジョブだけが当てる。接続文字列は Job の秘密参照（環境変数 DATABASE_URL）からだけ受け取り、
// 起動する人（エージェント）の手元・引数・ログには渡らない。出力は1行の JSON で、版数・dirty・件数・真偽だけ。
// 接続先・SQL・エラーの原文は出さない（原文は接続情報や文の断片を含みうるため）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/hinata/track-talk/apps/api/migrations"
)

type output struct {
	Event  string `json:"event"`
	Result string `json:"result"`
	Error  string `json:"error,omitempty"`
	// Postgres のエラー分類だけ（SQLSTATE・制約名・表名等）。原文・detail・hint は
	// 行の値を含みうるため出さない。
	ErrorCode       string `json:"error_code,omitempty"`
	ErrorConstraint string `json:"error_constraint,omitempty"`
	ErrorTable      string `json:"error_table,omitempty"`
	ErrorColumn     string `json:"error_column,omitempty"`
	ErrorSchema     string `json:"error_schema,omitempty"`
	ErrorRoutine    string `json:"error_routine,omitempty"`
	migrate.Report
	Mode    string         `json:"mode"`
	Pending *int           `json:"pending,omitempty"`
	Checks  map[string]any `json:"checks,omitempty"`
}

// 引数なし（または apply）で適用、check で読み取りだけ（版・dirty・未適用の件数）。
// diagnose は 000273 の本番失敗調査用：対象スキーマの状態を読み、000273 の up を
// トランザクション内で試して必ずロールバックする。force <版> は dirty の版を
// 直前の版へ戻す（部分適用が無いことを diagnose で確認した人の判断でのみ使う）。
func main() {
	mode := "apply"
	var rest []string
	if len(os.Args) > 1 {
		mode = os.Args[1]
		rest = os.Args[2:]
	}
	os.Exit(run(mode, os.Getenv("DATABASE_URL"), os.Stdout, rest...))
}

func run(mode, databaseURL string, w io.Writer, rest ...string) int {
	out := output{Event: "db_migrate", Result: "failed", Mode: mode}
	defer func() { _ = json.NewEncoder(w).Encode(out) }()
	if mode != "apply" && mode != "check" && mode != "diagnose" && mode != "force" {
		out.Error = "unknown_mode"
		return 2
	}
	databaseURL, err := checkURL(databaseURL)
	if err != nil {
		out.Error = err.Error()
		return 2
	}
	if mode == "check" {
		report, pending, err := migrate.Status(databaseURL)
		out.Report, out.Pending = report, &pending
		if err != nil {
			out.Error = "status_failed"
			return 1
		}
		out.Result = "ok"
		return 0
	}
	if mode == "diagnose" {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		checks, err := diagnose273(ctx, databaseURL)
		out.Checks = checks
		if err != nil {
			out.Error = "diagnose_failed"
			setPgError(&out, err)
			return 1
		}
		out.Result = "ok"
		return 0
	}
	if mode == "force" {
		if len(rest) != 1 {
			out.Error = "force_version_missing"
			return 2
		}
		v, err := strconv.ParseUint(rest[0], 10, 32)
		if err != nil {
			out.Error = "force_version_invalid"
			return 2
		}
		report, err := migrate.Force(databaseURL, uint(v))
		out.Report = report
		if err != nil {
			out.Error = "force_failed"
			setPgError(&out, err)
			return 1
		}
		out.Result = "ok"
		return 0
	}
	report, err := migrate.Apply(databaseURL)
	out.Report = report
	switch {
	case errors.Is(err, migrate.ErrDirty):
		out.Error = "dirty_before_apply"
		return 3
	case errors.Is(err, migrate.ErrAhead):
		out.Error = "database_ahead_of_image"
		return 3
	case err != nil:
		out.Error = "migration_failed"
		setPgError(&out, err)
		return 1
	}
	if report.AfterDirty || report.AfterVersion != report.Expected {
		out.Error = "unexpected_version_after_apply"
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	checks, ok, err := postChecks(ctx, databaseURL, report.AfterVersion)
	out.Checks = checks
	if err != nil {
		out.Error = "post_check_failed"
		return 1
	}
	if !ok {
		out.Error = "post_check_mismatch"
		return 1
	}
	out.Result = "ok"
	return 0
}

// setPgError は Postgres エラーの分類項目だけを出力へ写す。原文は出さない。
func setPgError(out *output, err error) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		out.ErrorCode = pgErr.Code
		out.ErrorConstraint = pgErr.ConstraintName
		out.ErrorTable = pgErr.TableName
		out.ErrorColumn = pgErr.ColumnName
		out.ErrorSchema = pgErr.SchemaName
		out.ErrorRoutine = pgErr.Routine
	}
}

// diagnose273 は 000273 失敗の原因特定用。対象3表の所有者・列・制約、関係関数の
// 所有者・設定、実行ロールの timeout 設定を読み、最後に 000273 の up 全文を
// トランザクション内で試して必ずロールバックする。行の中身は読まない・出さない。
func diagnose273(ctx context.Context, databaseURL string) (map[string]any, error) {
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	checks := map[string]any{}
	var version int
	var dirty bool
	if err := conn.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil {
		return checks, err
	}
	checks["schema_version"] = version
	checks["schema_dirty"] = dirty
	var currentUser, serverVersion, statementTimeout, lockTimeout string
	if err := conn.QueryRow(ctx, `SELECT current_user, current_setting('server_version'),
		current_setting('statement_timeout'), current_setting('lock_timeout')`).
		Scan(&currentUser, &serverVersion, &statementTimeout, &lockTimeout); err != nil {
		return checks, err
	}
	checks["current_user"] = currentUser
	checks["server_version"] = serverVersion
	checks["statement_timeout"] = statementTimeout
	checks["lock_timeout"] = lockTimeout
	for _, table := range []string{"coaching_coupons", "commerce_coupon_pairs", "commerce_coupons"} {
		var owner string
		var hasPercent bool
		var rows int64
		if err := conn.QueryRow(ctx, `
			SELECT pg_get_userbyid(c.relowner),
			       EXISTS (SELECT FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'discount_percent' AND NOT a.attisdropped),
			       c.reltuples::bigint
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = 'public' AND c.relname = $1`, table).Scan(&owner, &hasPercent, &rows); err != nil {
			return checks, err
		}
		checks[table+"_owner"] = owner
		checks[table+"_has_discount_percent"] = hasPercent
		checks[table+"_reltuples"] = rows
		crows, err := conn.Query(ctx, `
			SELECT conname, pg_get_constraintdef(oid), convalidated
			FROM pg_constraint
			WHERE conrelid = ('public.' || $1)::regclass AND contype = 'c'
			ORDER BY conname`, table)
		if err != nil {
			return checks, err
		}
		constraints, err := pgx.CollectRows(crows, func(row pgx.CollectableRow) (map[string]any, error) {
			var name, def string
			var validated bool
			if err := row.Scan(&name, &def, &validated); err != nil {
				return nil, err
			}
			return map[string]any{"name": name, "def": def, "validated": validated}, nil
		})
		if err != nil {
			return checks, err
		}
		checks[table+"_check_constraints"] = constraints
	}
	for key, fn := range map[string]string{
		"grant_referral":            "public.coaching_grant_referral(text)",
		"record_referral":           "public.coaching_record_referral(uuid, text, uuid, uuid)",
		"record_percentage":         "public.coaching_record_percentage_referral(uuid, text, uuid)",
		"grant_referral_searchpath": "public.coaching_grant_referral(text)",
	} {
		var owner string
		var config []string
		err := conn.QueryRow(ctx, `
			SELECT pg_get_userbyid(proowner), COALESCE(proconfig, '{}')
			FROM pg_proc WHERE oid = to_regprocedure($1)`, fn).Scan(&owner, &config)
		if errors.Is(err, pgx.ErrNoRows) {
			checks[key+"_exists"] = false
			continue
		}
		if err != nil {
			return checks, err
		}
		checks[key+"_exists"] = true
		checks[key+"_owner"] = owner
		checks[key+"_config"] = config
	}
	var apiRole bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api')`).Scan(&apiRole); err != nil {
		return checks, err
	}
	checks["track_talk_api_exists"] = apiRole
	// 000273 の up を試す。必ずロールバックし、本番へは何も残さない。
	sqlBytes, err := migrations.FS.ReadFile("000273_referral_percentage_coupon.up.sql")
	if err != nil {
		return checks, err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return checks, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return checks, err
	}
	if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
		checks["trial_273_ok"] = false
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			checks["trial_273_error_code"] = pgErr.Code
			checks["trial_273_error_constraint"] = pgErr.ConstraintName
			checks["trial_273_error_table"] = pgErr.TableName
			checks["trial_273_error_column"] = pgErr.ColumnName
			checks["trial_273_error_schema"] = pgErr.SchemaName
			checks["trial_273_error_routine"] = pgErr.Routine
			// Message はスキーマ名・制約名等の分類情報で、行の値は含まない
			// （detail/hint は含みうるため出さない）。
			checks["trial_273_error_message"] = pgErr.Message
		} else {
			checks["trial_273_error_kind"] = fmt.Sprintf("%T", err)
		}
		return checks, nil
	}
	checks["trial_273_ok"] = true
	return checks, nil
}

// checkURL は、接続文字列の形と暗号化の有無だけを確かめ、使う接続文字列を返す。値は出力しない。
// ローカル以外で sslmode の指定が無いときは require を付ける（決済件数・バックアップのジョブと同じ扱い）。
// 暗号化しない指定（disable・allow・prefer）は拒否する。
func checkURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("database_url_missing")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" {
		return "", errors.New("invalid_database_configuration")
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1", "host.docker.internal":
		return raw, nil
	}
	q := u.Query()
	switch q.Get("sslmode") {
	case "require", "verify-ca", "verify-full":
		return raw, nil
	case "":
		q.Set("sslmode", "require")
		u.RawQuery = q.Encode()
		return u.String(), nil
	}
	return "", errors.New("encrypted_database_connection_required")
}

// postChecks は、適用後の状態を読み取り専用のトランザクションで確かめる。版ごとの確認を足すときはここに足す。
func postChecks(ctx context.Context, databaseURL string, version uint) (map[string]any, bool, error) {
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return nil, false, err
	}
	defer conn.Close(ctx)
	checks := map[string]any{}
	ok := true
	if version < 154 {
		return checks, ok, nil
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// 000154 の2つの関数：SECURITY DEFINER・search_path 固定・所有者が境界と同じ。
	definerAll := true
	for key, fn := range map[string]string{"coach_matches_email": "identity_boundary.coach_matches_email(uuid, text)",
		"synthetic_coach_id": "identity_boundary.synthetic_coach_id(text)"} {
		var definer, ownerMatches bool
		var config []string
		if err := tx.QueryRow(ctx, `
			SELECT f.prosecdef, COALESCE(f.proconfig, '{}'), f.proowner = r.proowner
			FROM pg_proc f, pg_proc r
			WHERE f.oid = $1::regprocedure
			  AND r.oid = 'identity_boundary.mark_retired(uuid)'::regprocedure`, fn).Scan(&definer, &config, &ownerMatches); err != nil {
			return checks, false, err
		}
		pinned := len(config) == 1 && config[0] == "search_path=pg_catalog"
		checks[key+"_definer"] = definer
		checks[key+"_search_path_fixed"] = pinned
		checks[key+"_owner_matches_boundary"] = ownerMatches
		definerAll = definerAll && definer && pinned && ownerMatches
	}
	var apiRoles int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM pg_roles
		WHERE rolname IN ('anon', 'authenticated', 'service_role', 'track_talk_api')
		  AND (has_function_privilege(oid, 'identity_boundary.coach_matches_email(uuid, text)', 'EXECUTE')
		    OR has_function_privilege(oid, 'identity_boundary.synthetic_coach_id(text)', 'EXECUTE'))`).Scan(&apiRoles); err != nil {
		return checks, false, err
	}
	checks["api_roles_can_execute"] = apiRoles
	var publicExec bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM pg_proc p CROSS JOIN LATERAL aclexplode(p.proacl) a
		               WHERE p.oid IN ('identity_boundary.coach_matches_email(uuid, text)'::regprocedure, 'identity_boundary.synthetic_coach_id(text)'::regprocedure)
		                 AND a.grantee = 0)`).Scan(&publicExec); err != nil {
		return checks, false, err
	}
	checks["public_can_execute"] = publicExec
	rows, err := tx.Query(ctx, `
		SELECT g.rolname
		FROM pg_proc p CROSS JOIN LATERAL aclexplode(p.proacl) a JOIN pg_roles g ON g.oid = a.grantee
		WHERE p.oid = 'identity_boundary.mark_retired(uuid)'::regprocedure
		  AND a.privilege_type = 'EXECUTE' AND a.grantee <> p.proowner AND g.rolcanlogin AND NOT g.rolsuper
		  AND g.rolname NOT IN ('anon', 'authenticated', 'service_role', 'track_talk_api')`)
	if err != nil {
		return checks, false, err
	}
	readers, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return checks, false, err
	}
	checks["boundary_reader_roles"] = len(readers)
	canExecute, callOK, setRoleDenied := 0, 0, 0
	for i, role := range readers {
		var can bool
		if err := tx.QueryRow(ctx, `SELECT has_function_privilege($1, 'identity_boundary.coach_matches_email(uuid, text)', 'EXECUTE')
			AND has_function_privilege($1, 'identity_boundary.synthetic_coach_id(text)', 'EXECUTE')`, role).Scan(&can); err != nil {
			return checks, false, err
		}
		if can {
			canExecute++
		}
		// 対象ロールとして実際に1回呼ぶ（存在しない ID なので結果は必ず false）。呼べたかどうかだけを数える。
		sp := fmt.Sprintf("reader_call_%d", i)
		if _, err := tx.Exec(ctx, "SAVEPOINT "+sp); err != nil {
			return checks, false, err
		}
		var matched bool
		_, setErr := tx.Exec(ctx, "SET LOCAL ROLE "+pgx.Identifier{role}.Sanitize())
		if setErr != nil {
			// 実行ロールがそのロールへ切り替えられない構成（PG16 以降の CREATEROLE の既定など）。
			// 実行権そのものは上の has_function_privilege で判定済みなので、ここは参考値として数えるだけ。
			setRoleDenied++
		} else if err := tx.QueryRow(ctx, `SELECT identity_boundary.coach_matches_email('00000000-0000-0000-0000-000000000000', 'nobody@invalid.example')`).Scan(&matched); err == nil && !matched {
			callOK++
		}
		if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+sp); err != nil {
			return checks, false, err
		}
		if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
			return checks, false, err
		}
	}
	checks["boundary_readers_can_execute"] = canExecute
	checks["boundary_readers_call_ok"] = callOK
	checks["boundary_readers_set_role_denied"] = setRoleDenied
	// 実際の呼び出しは、切り替えられたロールでは必ず成功していること（切り替えられないロールは参考値）。
	ok = definerAll && apiRoles == 0 && !publicExec &&
		len(readers) >= 1 && canExecute == len(readers) && callOK+setRoleDenied == len(readers)
	return checks, ok, nil
}
