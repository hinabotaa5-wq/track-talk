"""Verify a trusted TrackTalk archive in a disposable local PostgreSQL database."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from urllib.parse import unquote, urlsplit

from backup import Snapshot


class VerificationError(Exception):
    pass


def local_env(url):
    parsed = urlsplit(url)
    database = unquote(parsed.path[1:])
    if (parsed.scheme not in ("postgres", "postgresql")
            or parsed.hostname not in ("localhost", "127.0.0.1", "::1")
            or parsed.query not in ("", "sslmode=disable") or parsed.fragment
            or not re.fullmatch(r"[A-Za-z0-9_-]+", database)
            or database in ("postgres", "template0", "template1")):
        raise VerificationError("local_database_required")
    return dict(PATH=os.environ["PATH"], PGHOST=parsed.hostname,
                PGHOSTADDR="::1" if parsed.hostname == "::1" else "127.0.0.1",
                PGPORT=str(parsed.port or 5432), PGDATABASE=database,
                PGUSER=unquote(parsed.username or ""), PGPASSWORD=unquote(parsed.password or ""),
                PGCONNECT_TIMEOUT="5", PGSSLMODE="disable", PGPASSFILE=os.devnull)


def verify(directory, url):
    env = local_env(url)
    root = Path(directory)
    manifest = json.loads((root / "manifest.json").read_bytes())
    dump = root / "database.dump"
    if hashlib.sha256(dump.read_bytes()).hexdigest() != manifest["database_sha256"]:
        raise VerificationError("database_checksum_mismatch")
    if hashlib.sha256((root / "roles.sql").read_bytes()).hexdigest() != manifest["roles_sha256"]:
        raise VerificationError("roles_checksum_mismatch")
    expected = manifest["tables"]
    if manifest["format_version"] != 1 or not isinstance(expected, list):
        raise VerificationError("invalid_manifest")
    sql = """SELECT NOT EXISTS (
        SELECT 1 FROM pg_namespace WHERE nspname !~ '^pg_' AND nspname NOT IN ('information_schema','public')
        UNION ALL SELECT 1 FROM pg_class WHERE relnamespace='public'::regnamespace
        UNION ALL SELECT 1 FROM pg_proc WHERE pronamespace='public'::regnamespace
        UNION ALL SELECT 1 FROM pg_type WHERE typnamespace='public'::regnamespace
        UNION ALL SELECT 1 FROM pg_largeobject_metadata);"""
    check = subprocess.run(["psql", "-XAtqw", "-c", sql], env=env, stdout=subprocess.PIPE,
                           stderr=subprocess.DEVNULL, timeout=15)
    if check.returncode or check.stdout.strip() != b"t":
        raise VerificationError("empty_database_required")
    result = subprocess.run(["pg_restore", "--no-owner", "--no-acl", "--exit-on-error",
                             "--single-transaction", "--no-password", "--dbname", env["PGDATABASE"],
                             str(dump.resolve())], env=env, stdout=subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL, timeout=1800)
    if result.returncode:
        raise VerificationError("restore_failed")
    snapshot = Snapshot(env, subprocess.DEVNULL)
    try:
        if "migration" in manifest and snapshot.migration() != manifest["migration"]:
            raise VerificationError("migration_mismatch")
        actual = snapshot.audit()["tables"]
    finally:
        snapshot.close()

    def key(row):
        return row["schema"], row["table"]

    if sorted(map(key, actual)) != sorted(map(key, expected)):
        raise VerificationError("manifest_table_set_mismatch")
    if sorted(actual, key=key) != sorted(expected, key=key):
        raise VerificationError("manifest_mismatch")
    return {"tables": len(actual), "rows": sum(row["rows"] for row in actual),
            "migration_check": "matched" if "migration" in manifest else "skipped_legacy"}


def main():
    try:
        print(json.dumps(verify(sys.argv[1], os.environ["VERIFY_DATABASE_URL"])))
        return 0
    except VerificationError as exc:
        print(str(exc), file=sys.stderr)
    except Exception:
        print("verification_failed", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
