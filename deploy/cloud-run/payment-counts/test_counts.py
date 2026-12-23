import contextlib
import io
import json
import os
import re
import tempfile
import unittest
from unittest import mock

import counts

HERE = os.path.dirname(os.path.abspath(__file__))
MIGRATIONS = os.path.join(HERE, "..", "..", "..", "apps", "api", "migrations")


def latest_migration():
    """scripts/latest-migration.sh と同じ規則（*.up.sql の最大番号）。"""
    return max(int(m.group(1)) for name in os.listdir(MIGRATIONS) if (m := re.fullmatch(r"([0-9]{6})_.+\.up\.sql", name)))


def latest_check_values(table, column):
    """migrations で (表, 列) に最後に付いた「CHECK (列 IN (...))」の値。ALTER TABLE の付け替えも含めて最後のものが現行。"""
    found = None
    for name in sorted(os.listdir(MIGRATIONS)):
        if not re.fullmatch(r"[0-9]{6}_.+\.up\.sql", name):
            continue
        with open(os.path.join(MIGRATIONS, name), encoding="utf-8") as f:
            sql = re.sub(r"--[^\n]*", "", f.read())
        for stmt in sql.split(";"):
            if not re.match(rf"\s*(CREATE TABLE(?: IF NOT EXISTS)?|ALTER TABLE(?: ONLY)?)\s+(public\.)?{table}\b", stmt, re.I):
                continue
            for m in re.finditer(rf"CHECK\s*\(\s*{column}\s+IN\s*\(([^)]*)\)\s*\)", stmt, re.I):
                found = (name, set(re.findall(r"'([^']*)'", m.group(1))))
    return found


def raw_counts(**overrides):
    raw = {t + "." + c: {} for t, c in counts.STATUS_COLUMNS}
    raw.update({name: 0 for name in {**counts.ORPHANS, **counts.INFO}})
    raw.update({"stale." + t + "." + c + "." + v: 0 for t, c, v in counts.STALE_STATES})
    raw.update({"rows." + t: 0 for t in counts.ROW_COUNT_TABLES})
    raw.update(overrides)
    return raw


def leaves(value):
    if isinstance(value, dict):
        for k, v in value.items():
            yield k
            yield from leaves(v)
    else:
        yield value


class StatementTest(unittest.TestCase):
    def test_every_statement_is_a_count(self):
        for sql in {**counts.ORPHANS, **counts.INFO}.values():
            self.assertEqual(counts.checked(sql), sql)

    def test_rejects_non_aggregate_statements(self):
        for sql in ("SELECT id FROM review_payments", "SELECT count(*) FROM t; DELETE FROM t",
                    "SELECT count(*) FROM t WHERE x IN (UPDATE t SET a=1)"):
            with self.assertRaises(RuntimeError):
                counts.checked(sql)

    def test_stale_statements_are_counts(self):
        for sql in counts.STALE_STATES.values():
            self.assertEqual(counts.checked(sql), sql)

    def test_json_build_object_stays_under_the_argument_limit(self):
        # PostgreSQL の関数引数は100個まで（json_build_object は名前と値で2個ずつ）。項目は PAIRS_PER_OBJECT 組ずつに分けて
        # jsonb の || でつなぐ（B-5）。分けた1つずつが上限を超えず、全項目が1つの JSON に入ることを確かめる。
        self.assertLessEqual(counts.PAIRS_PER_OBJECT * 2, 100)
        pairs = len(counts.STATUS_COLUMNS) + len(counts.ORPHANS) + len(counts.INFO) + len(counts.STALE_STATES) + len(counts.ROW_COUNT_TABLES)
        line = counts.counts_sql().splitlines()[3]
        self.assertEqual(line.count("json_build_object("), -(-pairs // counts.PAIRS_PER_OBJECT))
        self.assertTrue(line.startswith("SELECT (json_build_object(") and line.endswith(")::jsonb)::json;"), line)

    def test_counts_sql_is_read_only_and_rolled_back(self):
        sql = counts.counts_sql()
        self.assertTrue(sql.startswith("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;"))
        self.assertTrue(sql.endswith("ROLLBACK;\n"))
        self.assertIn("SET LOCAL row_security = off;", sql)


class SummarizeTest(unittest.TestCase):
    def test_clear_when_all_zero(self):
        self.assertEqual(counts.summarize(raw_counts())["result"], "clear")

    def test_unvalidated_constraints_are_informational(self):
        # #2044・#2052: NOT VALID のまま残った制約の数は info に出すだけで、判定（result）は変えない。
        report = counts.summarize(raw_counts(constraints_not_validated=2, coupon_constraints_not_validated=1, review_response_with_demo_video=3))
        self.assertEqual(report["info"]["constraints_not_validated"], 2)
        self.assertEqual(report["info"]["coupon_constraints_not_validated"], 1)
        self.assertEqual(report["info"]["review_response_with_demo_video"], 3)
        self.assertEqual(report["result"], "clear")

    def test_flagged_and_unexpected_states(self):
        report = counts.summarize(raw_counts(**{"review_payments.status": {"captured": 2, "disputed": 3, "Bad Value!": 1},
                                                "captured_payment_refunds.status": {"failed": 1}}))
        self.assertEqual(report["status_counts"]["review_payments"]["status"]["captured"], 2)
        self.assertEqual(report["flagged_states"], {"captured_payment_refunds.status=failed": 1})
        self.assertEqual(report["unexpected_values"], {"review_payments.status": {"disputed": 3, "unprintable_value_0": 1}})
        self.assertEqual(report["result"], "attention")

    def test_orphan_sets_attention(self):
        self.assertEqual(counts.summarize(raw_counts(review_payment_settled_unlinked=1))["result"], "attention")

    def test_output_holds_only_names_and_integers(self):
        report = counts.summarize(raw_counts(**{"coach_payouts.status": {"paid": 4}}))
        for leaf in leaves(report):
            self.assertTrue(isinstance(leaf, int) or (isinstance(leaf, str) and counts.re.fullmatch(r"[a-z0-9_.=]+", leaf)), leaf)
        json.dumps(report)


class CouponTest(unittest.TestCase):
    # 本体 #1031：クーポンを使った添削の決済（実額 = 価格 - クーポン）を価格不一致・孤児として数えない。
    def test_no_orphan_compares_payment_amount_to_price(self):
        for sql in counts.ORPHANS.values():
            self.assertNotIn("amount_yen =", sql)
            self.assertNotIn("base_price_yen", sql)

    def test_fully_subsidized_review_earning_is_not_an_orphan(self):
        sql = counts.ORPHANS["review_earning_without_payment_link"]
        self.assertIn("NOT (e.platform_subsidy_yen > 0 AND e.platform_subsidy_yen >= e.gross_yen)", sql)
        self.assertIn(("coach_earnings", "platform_subsidy_yen"), counts.REQUIRED_COLUMNS)

    def test_withdrawn_answered_consultation_is_not_an_orphan(self):
        # 本体 #2341：退会で親が消えた回答済みの相談は孤児に数えない。回答前に閉じたもの・requester が残るものは数える。
        sql = counts.ORPHANS["consultation_paid_without_parent"]
        self.assertIn("AND NOT (c.requester_id IS NULL AND c.status = 'answered')", sql)
        self.assertIn(("coaching_consultations", "requester_id"), counts.REQUIRED_COLUMNS)

    def test_coupon_status(self):
        # 本体 #2348：紹介クーポンの pending（000295 以降）は正規の状態。
        self.assertEqual(counts.STATUS_COLUMNS[("coaching_coupons", "status")], ("pending", "unused", "reserved", "used", "expired", "canceled"))

    def test_partially_refunded_is_a_regular_state(self):
        # 本体 #1097：部分返金は正規の状態。状態の列挙には入れ、異常（FLAGGED_STATES）には入れない。
        for key in (("review_payments", "status"), ("coaching_consultations", "payment_state")):
            self.assertIn("partially_refunded", counts.STATUS_COLUMNS[key])
            self.assertNotIn("partially_refunded", counts.FLAGGED_STATES.get(key, ()))


class FalsePositiveTest(unittest.TestCase):
    """本体 #2348：正規の状態・退会起因の保持記録・返金処理中の一時状態を異常に数えない。真の異常は数え続ける。"""

    def test_status_columns_match_latest_check_constraints(self):
        for (table, column), allowed in counts.STATUS_COLUMNS.items():
            with self.subTest(table=table, column=column):
                found = latest_check_values(table, column)
                self.assertIsNotNone(found, "CHECK 制約が migrations に見つかりません")
                self.assertEqual(set(allowed), found[1], found[0])

    def test_pending_coupon_is_clear_but_unknown_value_is_not(self):
        report = counts.summarize(raw_counts(**{"coaching_coupons.status": {"pending": 2, "unused": 1}}))
        self.assertEqual((report["unexpected_values"], report["result"]), ({}, "clear"))
        self.assertEqual(report["status_counts"]["coaching_coupons"]["status"]["pending"], 2)
        report = counts.summarize(raw_counts(**{"coaching_coupons.status": {"granted": 1}}))
        self.assertEqual(report["unexpected_values"], {"coaching_coupons.status": {"granted": 1}})
        self.assertEqual(report["result"], "attention")

    def test_withdrawn_contract_payment_is_info(self):
        self.assertNotIn("coaching_payment_settled_without_contract", counts.ORPHANS)
        self.assertEqual(counts.INFO["coaching_payment_settled_contract_withdrawn"],
                         "SELECT count(*) FROM coaching_payments p WHERE p.status <> 'pending' AND p.contract_id IS NULL")
        report = counts.summarize(raw_counts(coaching_payment_settled_contract_withdrawn=3))
        self.assertEqual((report["info"]["coaching_payment_settled_contract_withdrawn"], report["result"]), (3, "clear"))

    def test_refunded_unlinked_payment_is_info(self):
        sql = counts.ORPHANS["review_payment_settled_unlinked"]
        self.assertIn("p.status IN ('captured','refund_pending','partially_refunded')", sql)
        self.assertNotIn("'refunded'", sql)
        self.assertIn("p.status = 'refunded' AND p.request_id IS NULL", counts.INFO["review_payment_refunded_unlinked_without_request"])

    def test_refund_failures_flag_immediately(self):
        report = counts.summarize(raw_counts(**{"coaching_contracts.fulfillment_state": {"refund_failed": 1},
                                                "captured_payment_refunds.status": {"failed": 2},
                                                "coaching_consultation_refunds.status": {"failed": 3}}))
        self.assertEqual(report["flagged_states"], {"coaching_contracts.fulfillment_state=refund_failed": 1,
                                                    "captured_payment_refunds.status=failed": 2,
                                                    "coaching_consultation_refunds.status=failed": 3})
        self.assertEqual(report["result"], "attention")

    def test_recent_refund_pending_is_clear(self):
        report = counts.summarize(raw_counts(**{"review_payments.status": {"refund_pending": 1},
                                                "coaching_consultations.payment_state": {"refund_pending": 1},
                                                "coaching_contracts.fulfillment_state": {"refund_pending": 1},
                                                "captured_payment_refunds.status": {"pending": 2},
                                                "coaching_consultation_refunds.status": {"pending": 1}},
                                             review_payment_refund_pending=1, consultation_refund_pending=1, contract_refund_pending=1,
                                             captured_refund_pending_within_24h=2, consultation_refund_record_pending_within_24h=1))
        self.assertEqual((report["flagged_states"], report["result"]), ({}, "clear"))
        self.assertEqual(report["info"]["contract_refund_pending"], 1)
        self.assertEqual(report["status_counts"]["review_payments"]["status"]["refund_pending"], 1)

    def test_stale_refund_pending_flags(self):
        report = counts.summarize(raw_counts(**{"stale.captured_payment_refunds.status.pending": 1,
                                                "stale.coaching_consultation_refunds.status.pending": 2}))
        self.assertEqual(report["flagged_states"], {"captured_payment_refunds.status=pending_over_24h": 1,
                                                    "coaching_consultation_refunds.status=pending_over_24h": 2})
        self.assertEqual(report["result"], "attention")
        for sql in counts.STALE_STATES.values():
            self.assertIn("f.status = 'pending' AND f.created_at < now() - interval '24 hours'", sql)
        self.assertIn(("captured_payment_refunds", "created_at"), counts.REQUIRED_COLUMNS)
        self.assertIn(("coaching_consultation_refunds", "created_at"), counts.REQUIRED_COLUMNS)

    def test_review_earning_with_withdrawn_request_is_info(self):
        sql = counts.ORPHANS["review_earning_without_payment_link"]
        self.assertTrue(sql.endswith("AND NOT (e.review_request_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = e.review_request_id))"))
        self.assertIn("r.use_tickets", sql)
        self.assertIn("e.review_request_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = e.review_request_id)",
                      counts.INFO["review_earning_unlinked_request_withdrawn"])

    def test_withdrawn_refunded_closed_consultation_is_not_an_orphan(self):
        sql = counts.ORPHANS["consultation_paid_without_parent"]
        self.assertTrue(sql.endswith("AND NOT (c.requester_id IS NULL AND c.status IN ('declined','expired','cancelled') AND c.payment_state = 'refunded')"))


class USDCoverageTest(unittest.TestCase):
    """B-5：USD（commerce）系の注文・取引記録・報酬・送金・クーポンの不整合を数える。退会起因などの正規ケースは数えない。"""

    GATED = ("usd_reward_loss_outstanding", "usd_reward_tax_review", "usd_reward_manual_review",
             "usd_reward_sent_recovery", "usd_reward_untracked_dispute",
             "usd_order_paid_without_order_record", "order_record_without_paid_usd_order", "usd_order_fulfilled_without_request",
             "usd_premium_provided_unit_without_reward", "coach_reward_paid_without_remittance", "coach_remittance_sent_with_unpaid_reward",
             "coach_reward_duplicates_coach_earning", "commerce_coupon_used_without_order_record", "commerce_coupon_reserved_for_paid_order")
    INFORMATIONAL = ("usd_order_request_withdrawn", "usd_standard_provided_without_reward", "coach_reward_without_commerce_unit",
                     "order_record_events_missing_ttm")

    def test_each_usd_orphan_sets_attention(self):
        for name in self.GATED:
            with self.subTest(name=name):
                self.assertIn(name, counts.ORPHANS)
                report = counts.summarize(raw_counts(**{name: 1}))
                self.assertEqual((report["orphans"][name], report["result"]), (1, "attention"))

    def test_usd_info_does_not_set_attention(self):
        for name in self.INFORMATIONAL:
            with self.subTest(name=name):
                self.assertNotIn(name, counts.ORPHANS)
                report = counts.summarize(raw_counts(**{name: 2}))
                self.assertEqual((report["info"][name], report["result"]), (2, "clear"))

    def test_withdrawn_requester_is_info_not_orphan(self):
        orphan = counts.ORPHANS["usd_order_fulfilled_without_request"]
        info = counts.INFO["usd_order_request_withdrawn"]
        self.assertTrue(orphan.endswith("AND EXISTS (SELECT 1 FROM profiles pr WHERE pr.id = o.user_id)"))
        self.assertTrue(info.endswith("AND NOT EXISTS (SELECT 1 FROM profiles pr WHERE pr.id = o.user_id)"))
        self.assertEqual(orphan.rsplit(" AND EXISTS (SELECT 1 FROM profiles", 1)[0], info.rsplit(" AND NOT EXISTS (SELECT 1 FROM profiles", 1)[0])
        # 資格外で依頼を作らなかった注文（payment_completed の遷移なし）は数えない。
        self.assertIn("t.reason_code = 'payment_completed'", orphan)

    def test_premium_reward_gated_and_standard_info(self):
        premium = counts.ORPHANS["usd_premium_provided_unit_without_reward"]
        standard = counts.INFO["usd_standard_provided_without_reward"]
        self.assertEqual(premium.replace("'premium'", "'standard'"), standard)
        self.assertIn("u.refund_state = 'none'", premium)

    def test_status_columns_cover_usd_tables(self):
        for key in (("commerce_orders", "state"), ("commerce_coupons", "status"), ("coach_reward_records", "status"), ("coach_remittances", "status")):
            self.assertIn(key, counts.STATUS_COLUMNS)
            self.assertNotIn(key, counts.FLAGGED_STATES)
        report = counts.summarize(raw_counts(**{"commerce_orders.state": {"in_progress": 3, "canceled_refunded": 1},
                                                "commerce_coupons.status": {"used": 1, "available": 2}}))
        self.assertEqual(report["result"], "clear")

    def test_usd_columns_are_checked_before_counting(self):
        for column in (("commerce_orders", "paid_at"), ("order_records", "coupon_id"), ("coach_reward_records", "remittance_id"),
                       ("commerce_coupons", "reserved_order_id"), ("commerce_order_transitions", "reason_code"), ("profiles", "id")):
            self.assertIn(column, counts.REQUIRED_COLUMNS)


class ExpectedMigrationTest(unittest.TestCase):
    # 本体 #1977：想定版は migrations の最大番号からビルド時に焼き込む。counts.py に数字を直書きしない。
    def write(self, text):
        d = tempfile.mkdtemp()
        path = os.path.join(d, "expected_migration")
        with open(path, "w", encoding="ascii") as f:
            f.write(text)
        self.addCleanup(lambda: (os.remove(path), os.rmdir(d)))
        return path

    def test_reads_the_baked_latest_migration(self):
        latest = latest_migration()
        self.assertEqual(counts.expected_migration(self.write(f"{latest}\n")), latest)

    def test_missing_or_malformed_is_an_error(self):
        with self.assertRaisesRegex(RuntimeError, "expected_migration_missing"):
            counts.expected_migration(os.path.join(HERE, "no-such-expected_migration"))
        for bad in ("", "abc", "0286", "-1", "286 287", "1234567"):
            with self.subTest(bad=bad), self.assertRaisesRegex(RuntimeError, "expected_migration_invalid"):
                counts.expected_migration(self.write(bad))

    def test_main_stops_with_exit_2_without_a_baked_version(self):
        out = io.StringIO()
        with mock.patch.object(counts, "EXPECTED_MIGRATION_FILE", os.path.join(HERE, "no-such-expected_migration")), \
                mock.patch.object(counts, "run_psql") as psql, contextlib.redirect_stdout(out), self.assertRaises(SystemExit) as stop:
            counts.main()
        self.assertEqual(stop.exception.code, 2)
        psql.assert_not_called()
        self.assertEqual(json.loads(out.getvalue())["event"], "payment_counts_schema_mismatch")

    def test_mismatch_stops_with_exit_2_before_counting(self):
        latest = latest_migration()
        head = {"read_only": "on", "missing": [], "migration": {"version": latest - 1, "dirty": False}}
        out = io.StringIO()
        with mock.patch.object(counts, "EXPECTED_MIGRATION_FILE", self.write(str(latest))), \
                mock.patch.dict(os.environ, {"DATABASE_URL": "postgresql://u:p@127.0.0.1:5432/postgres"}), \
                mock.patch.object(counts, "run_psql", return_value=[head]) as psql, contextlib.redirect_stdout(out), \
                self.assertRaises(SystemExit) as stop:
            counts.main()
        self.assertEqual(stop.exception.code, 2)
        self.assertEqual(psql.call_count, 1)
        report = json.loads(out.getvalue())
        self.assertEqual((report["migration"]["version"], report["expected_migration"]), (latest - 1, latest))

    def run_main_with(self, raw):
        latest = latest_migration()
        head = {"read_only": "on", "missing": [], "migration": {"version": latest, "dirty": False}}
        out = io.StringIO()
        with mock.patch.object(counts, "EXPECTED_MIGRATION_FILE", self.write(str(latest))), \
                mock.patch.dict(os.environ, {"DATABASE_URL": "postgresql://u:p@127.0.0.1:5432/postgres"}), \
                mock.patch.object(counts, "run_psql", side_effect=[[head], ["on", raw]]), contextlib.redirect_stdout(out):
            try:
                counts.main()
                code = 0
            except SystemExit as stop:
                code = stop.code
        return code, json.loads(out.getvalue())

    def test_clear_exits_0_and_attention_exits_3(self):
        # 穴調査 12-7：週次の定期実行で孤児・想定外の状態を検知できるよう、attention は終了コード3にする。
        code, report = self.run_main_with(raw_counts())
        self.assertEqual((code, report["result"], report["severity"]), (0, "clear", "INFO"))
        code, report = self.run_main_with(raw_counts(review_payment_settled_unlinked=1))
        self.assertEqual((code, report["result"], report["severity"]), (3, "attention", "WARNING"))

    def test_no_hand_written_pin(self):
        with open(os.path.join(HERE, "counts.py"), encoding="utf-8") as f:
            self.assertIsNone(re.search(r"^EXPECTED_MIGRATION\s*=\s*[0-9]", f.read(), re.M),
                              "counts.py に版数を直書きしないでください（Dockerfile の --build-arg EXPECTED_MIGRATION で渡す）")
        with open(os.path.join(HERE, "Dockerfile"), encoding="utf-8") as f:
            self.assertIn("ARG EXPECTED_MIGRATION", f.read())


class ConnectionTest(unittest.TestCase):
    def test_requires_encryption_for_remote_hosts(self):
        with self.assertRaises(RuntimeError):
            counts.pg_env("postgresql://u:p@db.example.com:5432/postgres?sslmode=disable")

    def test_sets_read_only_session_and_drops_url(self):
        env = counts.pg_env("postgresql://u:p@db.example.com:5432/postgres")
        self.assertIn("default_transaction_read_only=on", env["PGOPTIONS"])
        self.assertNotIn("DATABASE_URL", env)


if __name__ == "__main__":
    unittest.main()
