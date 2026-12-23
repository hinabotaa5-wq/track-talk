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


def raw_counts(**overrides):
    raw = {t + "." + c: {} for t, c in counts.STATUS_COLUMNS}
    raw.update({name: 0 for name in {**counts.ORPHANS, **counts.INFO}})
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
        report = counts.summarize(raw_counts(**{"review_payments.status": {"captured": 2, "refund_pending": 1, "disputed": 3, "Bad Value!": 1}}))
        self.assertEqual(report["status_counts"]["review_payments"]["status"]["captured"], 2)
        self.assertEqual(report["flagged_states"], {"review_payments.status=refund_pending": 1})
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
        self.assertTrue(sql.endswith("AND NOT (c.requester_id IS NULL AND c.status = 'answered')"))
        self.assertIn(("coaching_consultations", "requester_id"), counts.REQUIRED_COLUMNS)

    def test_coupon_status(self):
        self.assertEqual(counts.STATUS_COLUMNS[("coaching_coupons", "status")], ("unused", "reserved", "used", "expired", "canceled"))

    def test_partially_refunded_is_a_regular_state(self):
        # 本体 #1097：部分返金は正規の状態。状態の列挙には入れ、異常（FLAGGED_STATES）には入れない。
        for key in (("review_payments", "status"), ("coaching_consultations", "payment_state")):
            self.assertIn("partially_refunded", counts.STATUS_COLUMNS[key])
            self.assertNotIn("partially_refunded", counts.FLAGGED_STATES.get(key, ()))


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
