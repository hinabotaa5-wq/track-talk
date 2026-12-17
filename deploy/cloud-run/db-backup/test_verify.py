import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import verify


class VerifyTest(unittest.TestCase):
    def test_only_local_empty_targets(self):
        for address in ("example.org/test", "localhost/test?host=example.org", "localhost/postgres",
                        "localhost/host%3Dexample.org", "localhost/template1"):
            with self.assertRaisesRegex(verify.VerificationError, "local_database_required"):
                verify.local_env("postgres://" + address)

    def test_bad_checksum_before_restore(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "manifest.json").write_text(json.dumps({"database_sha256": "bad"}))
            (root / "database.dump").write_bytes(b"changed")
            with patch("verify.subprocess.run") as run:
                with self.assertRaisesRegex(verify.VerificationError, "database_checksum_mismatch"):
                    verify.verify(directory, "postgres://localhost/test")
                run.assert_not_called()

    def test_redaction(self):
        with patch("verify.verify", side_effect=ValueError("private row")), \
             patch("verify.sys.argv", ["verify.py", "."]), \
             patch.dict("verify.os.environ", {"VERIFY_DATABASE_URL": "invalid"}), \
             patch("builtins.print") as emit:
            self.assertEqual(verify.main(), 1)
            emit.assert_called_once_with("verification_failed", file=verify.sys.stderr)
