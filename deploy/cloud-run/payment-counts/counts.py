"""Read-only payment state counts. Prints one JSON line of counts; never prints rows, ids, amounts or credentials."""
import datetime as dt
import json
import os
import re
import subprocess
import sys
import urllib.parse

# Status enumerations as the code and migrations define them (checked through 000309).
# test_counts.py が migrations の最新の CHECK 制約と全列の一致を確かめる（本体 #2348）。
STATUS_COLUMNS = {
    ("review_payments", "status"): ("pending", "authorized", "captured", "canceled", "refund_pending", "partially_refunded", "refunded"),
    ("coaching_payments", "status"): ("pending", "paid", "refunded", "partially_refunded"),
    # partially_refunded（000201、本体 #1097）は Stripe ダッシュボードの部分返金を同期した正規の状態。FLAGGED_STATES には入れない。
    ("coaching_consultations", "payment_state"): ("unpaid", "paid", "refund_pending", "partially_refunded", "refunded"),
    ("coaching_contracts", "fulfillment_state"): ("open", "refund_pending", "refund_failed", "settled"),
    ("captured_payment_refunds", "status"): ("pending", "succeeded", "failed"),
    ("coaching_consultation_refunds", "status"): ("pending", "succeeded", "failed"),
    ("coach_payouts", "status"): ("pending", "paid", "failed"),
    # 国内の紹介クーポン（000192 で作成）。pending は返却で発行され、有効化を待つ正規の状態（000295 以降）。
    ("coaching_coupons", "status"): ("pending", "unused", "reserved", "used", "expired", "canceled"),
}

# 返金は正規の機能として動いている（本体 #2348）。返金の失敗は即時に異常とする。
FLAGGED_STATES = {
    ("coaching_contracts", "fulfillment_state"): ("refund_failed",),
    ("captured_payment_refunds", "status"): ("failed",),
    ("coaching_consultation_refunds", "status"): ("failed",),
}

# 返金処理中の一時状態は、滞留した場合だけ異常とする（本体 #2348）。
# 返金記録は pending で作られ（INSERT は status を指定しない）、pending に戻る遷移はないので created_at が pending に入った時刻。
# tick は毎分（coaching-tick.sh）で、pending の返金は上限なく毎回 Stripe に照会し直す。カード返金は通常すぐ確定し
# （PayPay は即時）、pending が続くのは Stripe の残高不足など運営者の対応が要る場合だけなので、24時間を閾値にする。
# 出力キーは "<表>.<列>=<状態>_over_24h"。
STALE_STATES = {
    ("captured_payment_refunds", "status", "pending"):
        "SELECT count(*) FROM captured_payment_refunds f WHERE f.status = 'pending' AND f.created_at < now() - interval '24 hours'",
    ("coaching_consultation_refunds", "status", "pending"):
        "SELECT count(*) FROM coaching_consultation_refunds f WHERE f.status = 'pending' AND f.created_at < now() - interval '24 hours'",
}
# 支払い・相談・契約側の refund_pending は、updated_at が状態以外の更新（Touch など）でも動き、
# 状態に入った時刻を表さないため滞留判定に使えない。異常には数えず、件数は status_counts と INFO に出す。
# 添削・相談の refund_pending は pending の返金記録がある間だけの状態なので、その滞留は上の返金記録側で検知される。

LINKED = "EXISTS (SELECT 1 FROM review_payment_earning_links l WHERE l.payment_id = p.id)"

# Orphan definitions; each is a single count(*). Sources are named in the ops report.
ORPHANS = {
    # captured_refund.go missingReviewRefundLink: the refund API refuses these.
    # 全額返金済み（refunded）は終端状態なので除く（本体 #2348）。件数は INFO の review_payment_refunded_unlinked_without_request。
    "review_payment_settled_unlinked":
        f"SELECT count(*) FROM review_payments p WHERE p.status IN ('captured','refund_pending','partially_refunded') AND p.request_id IS NULL AND NOT {LINKED}",
    # A card hold whose request no longer exists.
    "review_payment_authorized_without_request":
        "SELECT count(*) FROM review_payments p WHERE p.status = 'authorized' AND p.request_id IS NULL",
    # queries/coach_payout.sql InsertReviewEarnings conditions, but no earning yet.
    "review_captured_returned_without_earning":
        "SELECT count(*) FROM review_payments p JOIN review_requests r ON r.id = p.request_id WHERE p.status IN ('captured','partially_refunded') AND r.returned_at IS NOT NULL AND r.coach_id IS NOT NULL AND NOT r.use_tickets AND NOT EXISTS (SELECT 1 FROM coach_earnings e WHERE e.review_request_id = r.id)",
    # Review earnings without a payment link (candidates only). Past ticket-paid reviews
    # (use_tickets) have no payment by design and are excluded as a history guard.
    # A review whose whole price was covered by a coupon has no payment by design (platform_subsidy_yen >= gross_yen, #1031).
    # Coupon reviews with a card payment keep the payment link; their payment amount is price - coupon and is never compared to the price here.
    # 依頼行が退会（requester_id の CASCADE）で消えたものは、チケット払いの保持記録とリンク付けに失敗したカード払いを
    # 区別できないので除く（本体 #2348）。coach_earnings に予約への列はなく、予約の request_id も SET NULL で辿れない。
    # 件数は INFO の review_earning_unlinked_request_withdrawn。review_request_id が NULL のものは従来どおり数える。
    "review_earning_without_payment_link":
        "SELECT count(*) FROM coach_earnings e WHERE e.source = 'review' AND NOT EXISTS (SELECT 1 FROM review_payment_earning_links l WHERE l.earning_id = e.id) AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = e.review_request_id AND r.use_tickets) AND NOT (e.platform_subsidy_yen > 0 AND e.platform_subsidy_yen >= e.gross_yen) AND NOT (e.review_request_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = e.review_request_id))",
    # coaching_consultations has no foreign key to its parent request or contract.
    # 退会起因は除外する（本体 #2341）。選手の退会（purgeAccount の DeleteProfile）で親の review_requests は
    # requester_id の ON DELETE CASCADE で消え、相談は会計証憑として requester_id だけ SET NULL で残る。
    # requester_id が NULL になるのは profiles の削除だけ（作成時は必ずログイン中の本人）で、profiles を消すのは退会だけ。
    # 退会は対応中・返金中の相談があると 409 で止まるので、回答済み（answered）で残ったものは正規の終了状態。
    # 回答前に閉じた支払済みの相談（declined／expired／cancelled）は返金の要否が残るため、親なしなら引き続き数える。
    # ただし全額返金まで済んだもの（payment_state = 'refunded'）は未処理が残らないので除く（本体 #2348）。
    # paid・partially_refunded のもの、requester_id が残るものは数える。
    "consultation_paid_without_parent":
        "SELECT count(*) FROM coaching_consultations c WHERE c.funding = 'cash' AND c.payment_state <> 'unpaid' AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = c.review_request_id) AND NOT EXISTS (SELECT 1 FROM coaching_contracts k WHERE k.id = c.contract_id) AND NOT (c.requester_id IS NULL AND c.status = 'answered') AND NOT (c.requester_id IS NULL AND c.status IN ('declined','expired','cancelled') AND c.payment_state = 'refunded')",
    # queries/coaching_consultation.sql RecordConsultationEarnings conditions, but no earning.
    "consultation_answered_paid_without_earning":
        "SELECT count(*) FROM coaching_consultations c WHERE c.status = 'answered' AND c.funding = 'cash' AND c.payment_state IN ('paid','partially_refunded') AND c.coach_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM coach_earnings e WHERE e.consultation_id = c.id)",
    "captured_refund_without_payment":
        "SELECT count(*) FROM captured_payment_refunds f WHERE NOT EXISTS (SELECT 1 FROM review_payments p WHERE f.source = 'review' AND p.id = f.payment_id) AND NOT EXISTS (SELECT 1 FROM coaching_consultations c WHERE f.source = 'consultation' AND c.id = f.payment_id)",
}

# Informational only; not part of the gate.
INFO = {
    "review_payment_pending_session_open": "SELECT count(*) FROM review_payments p WHERE p.status = 'pending' AND p.session_expires_at > now()",
    "review_payment_unsettled_without_request": "SELECT count(*) FROM review_payments p WHERE p.status IN ('pending','canceled') AND p.request_id IS NULL",
    "coaching_payment_pending_session_open": "SELECT count(*) FROM coaching_payments p WHERE p.status = 'pending' AND p.session_expires_at > now()",
    # Card payments for reviews that used a coupon (the charged amount is price - coupon, #1031).
    "review_payment_with_coupon": "SELECT count(*) FROM review_payments p JOIN review_requests r ON r.id = p.request_id WHERE r.coupon_discount_yen > 0",
    # CHECK/FK constraints still NOT VALID in the public schema (#2044: 000273 was validated by 000290; #2052: 000292 by 000293).
    "constraints_not_validated": "SELECT count(*) FROM pg_constraint c WHERE c.connamespace = 'public'::regnamespace AND NOT c.convalidated",
    # The four coupon checks that 000290 validates (hole audit 12-10). 0 means validated.
    "coupon_constraints_not_validated": "SELECT count(*) FROM pg_constraint c WHERE c.connamespace = 'public'::regnamespace AND NOT c.convalidated AND c.conname IN ('coaching_coupons_amount_yen_check','coaching_coupons_terms_check','commerce_coupon_pairs_terms_check','commerce_coupons_terms_check')",
    # 本体 #2348 で孤児・異常から外した保持記録・一時状態の件数。
    # coaching_payments.contract_id is ON DELETE SET NULL. 支払い行は CreateCoachingPayment だけで作られ常に contract_id を持ち、
    # contract_id を書き換える UPDATE もない。契約行が消えるのは退会（DeleteCoachingContractsForCoach と、profiles 削除による
    # requester_id・coach_id の CASCADE）だけなので、contract_id が NULL の精算済み支払いは退会で親が消えた保持記録（本体 #2348）。
    # 旧孤児 coaching_payment_settled_without_contract を INFO に移したもの。
    "coaching_payment_settled_contract_withdrawn": "SELECT count(*) FROM coaching_payments p WHERE p.status <> 'pending' AND p.contract_id IS NULL",
    "review_payment_refunded_unlinked_without_request": f"SELECT count(*) FROM review_payments p WHERE p.status = 'refunded' AND p.request_id IS NULL AND NOT {LINKED}",
    "review_earning_unlinked_request_withdrawn": "SELECT count(*) FROM coach_earnings e WHERE e.source = 'review' AND NOT EXISTS (SELECT 1 FROM review_payment_earning_links l WHERE l.earning_id = e.id) AND NOT (e.platform_subsidy_yen > 0 AND e.platform_subsidy_yen >= e.gross_yen) AND e.review_request_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = e.review_request_id)",
    "review_payment_refund_pending": "SELECT count(*) FROM review_payments p WHERE p.status = 'refund_pending'",
    "consultation_refund_pending": "SELECT count(*) FROM coaching_consultations c WHERE c.payment_state = 'refund_pending'",
    "contract_refund_pending": "SELECT count(*) FROM coaching_contracts k WHERE k.fulfillment_state = 'refund_pending'",
    "captured_refund_pending_within_24h": "SELECT count(*) FROM captured_payment_refunds f WHERE f.status = 'pending' AND f.created_at >= now() - interval '24 hours'",
    "consultation_refund_record_pending_within_24h": "SELECT count(*) FROM coaching_consultation_refunds f WHERE f.status = 'pending' AND f.created_at >= now() - interval '24 hours'",
    # Reviews answered with a demo video before #2052 retired it; their display is kept.
    "review_response_with_demo_video": "SELECT count(*) FROM review_responses rs WHERE rs.demo_video_public_id IS NOT NULL",
}

ROW_COUNT_TABLES = ("review_payment_earning_links", "captured_refund_earnings", "coach_refund_adjustments",
                    "coach_refund_applications", "coach_refund_cancellations", "coach_refund_compensations",
                    "coach_refund_application_reversals")

REQUIRED_COLUMNS = sorted({*STATUS_COLUMNS, ("review_payments", "request_id"), ("review_payments", "session_expires_at"),
                           ("review_requests", "returned_at"), ("review_responses", "demo_video_public_id"), ("review_requests", "use_tickets"), ("review_requests", "coach_id"),
                           ("coach_earnings", "source"), ("coach_earnings", "review_request_id"), ("coach_earnings", "consultation_id"),
                           ("coach_earnings", "gross_yen"), ("coach_earnings", "platform_subsidy_yen"), ("review_requests", "coupon_discount_yen"),
                           ("review_payment_earning_links", "payment_id"), ("review_payment_earning_links", "earning_id"),
                           ("coaching_payments", "contract_id"), ("coaching_payments", "session_expires_at"),
                           ("coaching_consultations", "funding"), ("coaching_consultations", "status"), ("coaching_consultations", "coach_id"),
                           ("coaching_consultations", "review_request_id"), ("coaching_consultations", "contract_id"), ("coaching_consultations", "requester_id"),
                           ("captured_payment_refunds", "source"), ("captured_payment_refunds", "created_at"), ("coaching_consultation_refunds", "created_at"),
                           ("review_requests", "id"),
                           ("captured_payment_refunds", "payment_id")} | {(t, "earning_id" if t in ("review_payment_earning_links", "captured_refund_earnings") else "id") for t in ROW_COUNT_TABLES})
# The schema version this image was built for. It is not written here by hand: the Dockerfile bakes the
# largest migration number (scripts/latest-migration.sh) into expected_migration beside this file (#1977).
EXPECTED_MIGRATION_FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "expected_migration")

# row_security=off makes RLS raise an error instead of silently hiding rows from the count.
BEGIN = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\nSET LOCAL row_security = off;\n"
NAME = re.compile(r"[a-z][a-z0-9_]{0,62}")
COUNT_SQL = re.compile(r"SELECT count\(\*\) FROM [^;]+")


def checked(sql):
    """Every count statement is a single SELECT count(*); anything else is a programming error."""
    if not COUNT_SQL.fullmatch(sql) or re.search(r"\b(insert|update|delete|alter|drop|create|grant|truncate|copy)\b", sql, re.I):
        raise RuntimeError("non_aggregate_statement")
    return sql


def pg_env(url):
    parsed = urllib.parse.urlsplit(url)
    if parsed.scheme not in ("postgres", "postgresql") or not parsed.hostname:
        raise RuntimeError("invalid_database_configuration")
    query = urllib.parse.parse_qs(parsed.query)
    sslmode = query.get("sslmode", ["require"])[0]
    local = parsed.hostname in ("127.0.0.1", "localhost", "host.docker.internal")
    if sslmode not in ("require", "verify-ca", "verify-full") and not local:
        raise RuntimeError("encrypted_database_connection_required")
    result = os.environ.copy()
    result.pop("DATABASE_URL", None)
    result.update(PGHOST=parsed.hostname, PGPORT=str(parsed.port or 5432),
                  PGUSER=urllib.parse.unquote(parsed.username or ""),
                  PGPASSWORD=urllib.parse.unquote(parsed.password or ""),
                  PGDATABASE=urllib.parse.unquote(parsed.path.lstrip("/")),
                  PGSSLMODE=sslmode, PGCONNECT_TIMEOUT="15", PGAPPNAME="track-talk-payment-counts",
                  PGOPTIONS="-c default_transaction_read_only=on -c statement_timeout=60000 -c lock_timeout=5000")
    if query.get("sslrootcert"):
        result["PGSSLROOTCERT"] = query["sslrootcert"][0]
    return result


def literal(value):
    if not re.fullmatch(r"[a-z][a-z0-9_.]{0,126}", value):
        raise RuntimeError("invalid_identifier")
    return "'" + value + "'"


def ident(value):
    if not NAME.fullmatch(value):
        raise RuntimeError("invalid_identifier")
    return value


def build_sql():
    pairs = ",".join(f"({literal(t)},{literal(c)})" for t, c in REQUIRED_COLUMNS)
    missing = ("SELECT coalesce(json_agg(r.t || '.' || r.c ORDER BY r.t, r.c), '[]') FROM (VALUES " + pairs + ") r(t,c) "
               "WHERE NOT EXISTS (SELECT 1 FROM information_schema.columns i WHERE i.table_schema = 'public' AND i.table_name = r.t AND i.column_name = r.c)")
    migration = "SELECT json_build_object('version', max(version), 'dirty', bool_or(dirty)) FROM schema_migrations"
    return (BEGIN + "SELECT json_build_object('read_only', current_setting('transaction_read_only'), 'migration', ("
            + migration + "), 'missing', (" + missing + "));\nROLLBACK;\n")


def counts_sql():
    parts = []
    for (table, column) in STATUS_COLUMNS:
        parts.append(f"{literal(table + '.' + column)}, (SELECT coalesce(json_object_agg(s, n), '{{}}') FROM "
                     f"(SELECT coalesce({ident(column)}::text, 'null') s, count(*) n FROM {ident(table)} GROUP BY 1) x)")
    for name, sql in {**ORPHANS, **INFO}.items():
        parts.append(f"{literal(name)}, ({checked(sql)})")
    for (table, column, value), sql in STALE_STATES.items():
        parts.append(f"{literal('stale.' + table + '.' + column + '.' + value)}, ({checked(sql)})")
    for table in ROW_COUNT_TABLES:
        parts.append(f"{literal('rows.' + table)}, ({checked('SELECT count(*) FROM ' + table)})")
    return (BEGIN + "SELECT to_json(current_setting('transaction_read_only'));\n"
            "SELECT json_build_object(" + ", ".join(parts) + ");\nROLLBACK;\n")


def run_psql(env, sql):
    result = subprocess.run(["psql", "-XAtq", "--no-password", "-v", "ON_ERROR_STOP=1"], input=sql, env=env,
                            capture_output=True, text=True, timeout=120)
    if result.returncode != 0:
        # stderr can echo statement fragments or connection details; it is never logged.
        raise RuntimeError("database_query_failed")
    return [json.loads(line) for line in result.stdout.splitlines() if line.strip()]


def summarize(raw):
    """Turns raw query output into the report; only fixed names, enum names and integers survive."""
    status, unexpected, flagged = {}, {}, {}
    for (table, column), allowed in STATUS_COLUMNS.items():
        values = raw[table + "." + column]
        known = {v: int(values.get(v, 0)) for v in allowed}
        status.setdefault(table, {})[column] = known
        extra = {}
        for index, (value, n) in enumerate(sorted(values.items())):
            if value not in allowed:
                extra[value if NAME.fullmatch(value) else f"unprintable_value_{index}"] = int(n)
        if extra:
            unexpected[table + "." + column] = extra
        for value in FLAGGED_STATES.get((table, column), ()):
            if known[value]:
                flagged[table + "." + column + "=" + value] = known[value]
    for (table, column, value) in STALE_STATES:
        stale = int(raw["stale." + table + "." + column + "." + value])
        if stale:
            flagged[table + "." + column + "=" + value + "_over_24h"] = stale
    orphans = {name: int(raw[name]) for name in ORPHANS}
    return {
        "status_counts": status,
        "unexpected_values": unexpected,
        "flagged_states": flagged,
        "orphans": orphans,
        "info": {name: int(raw[name]) for name in INFO},
        "row_counts": {t: int(raw["rows." + t]) for t in ROW_COUNT_TABLES},
        "result": "attention" if unexpected or flagged or any(orphans.values()) else "clear",
    }


def expected_migration(path=None):
    """Reads the baked schema version. A missing or malformed file is an error, never a guess."""
    try:
        with open(path or EXPECTED_MIGRATION_FILE, encoding="ascii") as f:
            raw = f.read().strip()
    except (OSError, UnicodeDecodeError):
        raise RuntimeError("expected_migration_missing") from None
    if not re.fullmatch(r"[1-9][0-9]{0,5}", raw):
        raise RuntimeError("expected_migration_invalid")
    return int(raw)


def main():
    started = dt.datetime.now(dt.timezone.utc).isoformat()
    try:
        expected = expected_migration()
    except RuntimeError as e:
        # Same safe side as a schema mismatch: no counts, exit code 2.
        print(json.dumps({"severity": "WARNING", "event": "payment_counts_schema_mismatch", "generated_at": started,
                          "reason": str(e)}), flush=True)
        sys.exit(2)
    env = pg_env(os.environ["DATABASE_URL"])
    # The schema check runs first, so a mismatch is reported instead of failing inside the counts.
    rows = run_psql(env, build_sql())
    if len(rows) != 1 or rows[0]["read_only"] != "on":
        raise RuntimeError("read_only_transaction_required")
    head = rows[0]
    migration = {"version": head["migration"]["version"], "dirty": bool(head["migration"]["dirty"])}
    if head["missing"] or migration["dirty"] or migration["version"] != expected:
        print(json.dumps({"severity": "WARNING", "event": "payment_counts_schema_mismatch", "generated_at": started,
                          "migration": migration, "expected_migration": expected, "missing_columns": [m for m in head["missing"] if re.fullmatch(r"[a-z0-9_.]+", m)]}), flush=True)
        sys.exit(2)
    rows = run_psql(env, counts_sql())
    if len(rows) != 2 or rows[0] != "on":
        raise RuntimeError("read_only_transaction_required")
    raw = rows[1]
    report = {"severity": "INFO", "event": "payment_counts", "generated_at": started, "read_only": True, "migration": migration, **summarize(raw)}
    if report["result"] != "clear":
        report["severity"] = "WARNING"
    print(json.dumps(report, ensure_ascii=False, sort_keys=True), flush=True)
    # 孤児・想定外の状態（attention）は終了コード3で知らせる（穴調査 12-7。週次の定期実行で run を失敗させて検知する）。
    if report["result"] != "clear":
        sys.exit(3)


if __name__ == "__main__":
    try:
        main()
    except SystemExit:
        raise
    except Exception as error:
        reason = str(error) if isinstance(error, RuntimeError) and re.fullmatch(r"[a-z0-9_]{1,64}", str(error)) else None
        print(json.dumps({"severity": "ERROR", "event": "payment_counts_failed", "error_type": type(error).__name__, "reason": reason}), flush=True)
        sys.exit(1)
