"""ops #147: 用途別ロールの権限をローカル Postgres で固定するテスト（T1/T2/T4/T5/T7/T8）。

実行例:
  TEST_ADMIN_DATABASE_URL=postgres://postgres@127.0.0.1:55432/postgres \
    python3 -m unittest deploy/cloud-run/db-roles/test_roles.py
接続先は使い捨てのローカル DB であること（ロールと表を作る）。
値は扱わない。SET ROLE で各用途ロールの権限だけを検証する。
"""
import os
import subprocess
import unittest

ADMIN_URL = os.environ.get("TEST_ADMIN_DATABASE_URL")
PSQL = os.environ.get("PSQL", "psql")
ROLES_SQL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "roles.sql")

COUNTS_TABLES = [
    "review_payments", "coaching_payments", "coaching_consultations",
    "coaching_contracts", "captured_payment_refunds", "captured_refund_earnings",
    "coaching_consultation_refunds", "coach_payouts", "coaching_coupons",
    "review_requests", "coach_earnings", "review_payment_earning_links",
    "coach_refund_adjustments", "coach_refund_applications",
    "coach_refund_cancellations", "coach_refund_compensations",
    "coach_refund_application_reversals", "schema_migrations",
]
STUB_TABLES = COUNTS_TABLES + [
    "monthly_price_rate_records", "monthly_price_rate_state",
    "competitions", "domestic_majors", "major_hosts", "profiles",
]


def psql(sql, expect_ok=True):
    result = subprocess.run(
        [PSQL, "-XAtq", "--no-password", "-v", "ON_ERROR_STOP=1",
         "-v", "migrate_role=postgres", ADMIN_URL],
        input=sql, capture_output=True, text=True, timeout=60)
    if expect_ok and result.returncode != 0:
        raise AssertionError(f"psql failed: {result.stderr.strip()}")
    return result


def as_role(role, sql):
    return psql(f"SET ROLE {role};\n{sql}", expect_ok=False)


@unittest.skipUnless(ADMIN_URL, "TEST_ADMIN_DATABASE_URL is not set")
class RoleSplitTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        stubs = "\n".join(
            f"CREATE TABLE IF NOT EXISTS public.{t} (id int PRIMARY KEY);"
            for t in STUB_TABLES)
        psql(stubs)
        # API ロールへの既存テーブル付与は migration 管理。代表表でそれを再現する。
        with open(ROLES_SQL) as f:
            psql(f.read())
        psql("GRANT SELECT, INSERT, UPDATE, DELETE ON public.profiles TO track_talk_api;")

    def test_t1_api_crud(self):
        r = as_role("track_talk_api",
                    "INSERT INTO public.profiles VALUES (1);"
                    "SELECT count(*) FROM public.profiles;"
                    "UPDATE public.profiles SET id = 2 WHERE id = 1;"
                    "DELETE FROM public.profiles WHERE id = 2;")
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_t2_api_ddl_denied(self):
        for sql in ("CREATE TABLE public.t2_probe (id int);",
                    "ALTER TABLE public.profiles ADD COLUMN t2 int;",
                    "DROP TABLE public.profiles;",
                    "TRUNCATE public.profiles;"):
            r = as_role("track_talk_api", sql)
            self.assertNotEqual(r.returncode, 0, sql)
            self.assertTrue(
                "permission denied" in r.stderr.lower()
                or "must be owner" in r.stderr.lower(), sql)

    def test_t4_counts_read_only(self):
        r = as_role("track_talk_counts_ro",
                    "SELECT count(*) FROM public.review_payments;")
        self.assertEqual(r.returncode, 0, r.stderr)
        for sql in ("INSERT INTO public.review_payments VALUES (1);",
                    "UPDATE public.review_payments SET id = 1;",
                    "DELETE FROM public.review_payments;",
                    "CREATE TABLE public.t4_probe (id int);",
                    "SELECT count(*) FROM public.profiles;"):
            r = as_role("track_talk_counts_ro", sql)
            self.assertNotEqual(r.returncode, 0, sql)

    def test_t5_idempotent(self):
        def snapshot():
            return psql(
                "SELECT grantee, table_name, privilege_type "
                "FROM information_schema.role_table_grants "
                "WHERE grantee LIKE 'track_talk_%' ORDER BY 1, 2, 3;").stdout
        before = snapshot()
        with open(ROLES_SQL) as f:
            psql(f.read())
        self.assertEqual(before, snapshot())

    def test_t7_grants_match_design(self):
        rows = psql(
            "SELECT grantee || '|' || table_name || '|' || privilege_type "
            "FROM information_schema.role_table_grants "
            "WHERE grantee IN ('track_talk_counts_ro', 'track_talk_monthly_rates',"
            " 'track_talk_imports') ORDER BY 1;").stdout.splitlines()
        expected = {f"track_talk_counts_ro|{t}|SELECT" for t in COUNTS_TABLES}
        expected |= {
            "track_talk_monthly_rates|monthly_price_rate_records|SELECT",
            "track_talk_monthly_rates|monthly_price_rate_records|INSERT",
            "track_talk_monthly_rates|monthly_price_rate_state|SELECT",
            "track_talk_monthly_rates|monthly_price_rate_state|UPDATE",
        }
        for t in ("competitions", "domestic_majors", "major_hosts"):
            for p in ("SELECT", "INSERT", "UPDATE", "DELETE"):
                expected.add(f"track_talk_imports|{t}|{p}")
        # T8 で作る表へのデフォルト権限分は対象外にする。
        actual = {r for r in rows if "|t8_probe|" not in r}
        self.assertEqual(expected, actual)

    def test_t8_default_privileges(self):
        psql("DROP TABLE IF EXISTS public.t8_probe;"
             "CREATE TABLE public.t8_probe (id int PRIMARY KEY);")
        r = as_role("track_talk_api",
                    "INSERT INTO public.t8_probe VALUES (1);"
                    "SELECT count(*) FROM public.t8_probe;"
                    "UPDATE public.t8_probe SET id = 2;"
                    "DELETE FROM public.t8_probe;")
        self.assertEqual(r.returncode, 0, r.stderr)
        r = as_role("track_talk_counts_ro",
                    "SELECT count(*) FROM public.t8_probe;")
        self.assertEqual(r.returncode, 0, r.stderr)
        r = as_role("track_talk_counts_ro",
                    "INSERT INTO public.t8_probe VALUES (1);")
        self.assertNotEqual(r.returncode, 0)


if __name__ == "__main__":
    unittest.main()
