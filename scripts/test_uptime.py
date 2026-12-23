import subprocess
import unittest
from unittest.mock import patch

import uptime


class MonitorTest(unittest.TestCase):
    @patch("uptime.subprocess.run")
    def test_read_only(self, run):
        for target, url in uptime.TARGETS.items():
            for code, output, expected in [(0, "200", "HTTP 200"), (0, "503", "HTTP 503"),
                                            (28, "000", "タイムアウト"), (7, "000", "接続失敗")]:
                run.return_value = subprocess.CompletedProcess([], code, output, "private")
                self.assertEqual(uptime.probe(url), expected)
                args = run.call_args.args[0]
                self.assertEqual(args[-1], url)
                self.assertIn("/dev/null", args)
                self.assertFalse(set(args) & {"--data", "-d", "-X", "--request", "--header"})
            self.assertTrue(url.endswith("/health" if target == "API" else ".app/"))

    @patch("uptime.github")
    @patch("uptime.time.sleep")
    @patch("uptime.probe")
    def test_transitions(self, probe, sleep, api):
        ok = "HTTP 200"
        for error in ["接続失敗", "タイムアウト", "HTTP 503"]:
            api.reset_mock()
            probe.side_effect = [ok, error, ok] + [error] * 6 + [ok, ok]
            for _ in range(2):
                uptime.report("issues", {}, "Web", uptime.check("url"))
            api.assert_not_called()
            uptime.report("issues", {}, "Web", uptime.check("url"))
            api.assert_called_once()
            message = api.call_args.args[-1]
            self.assertIn(error, message)
            self.assertRegex(message, r"Web / \d{4}-\d\d-\d\dT")
            self.assertNotIn("private", message)
            active = {"[死活監視] Web 異常": 12}
            uptime.report("issues", active, "Web", uptime.check("url"))
            self.assertEqual(api.call_count, 1)
            uptime.report("issues", active, "Web", uptime.check("url"))
            self.assertIn("state=closed", api.call_args.args)
            self.assertIn("復旧", api.call_args.args[-1])
            uptime.report("issues", {}, "Web", uptime.check("url"))
            self.assertEqual(api.call_count, 2)

    @patch("uptime.github")
    def test_only_bot_issues(self, api):
        item = {"user": {"login": "github-actions[bot]"}, "title": "API", "number": 1}
        api.side_effect = [[dict(item, number=2, pull_request={})] * 100,
                           [item, dict(item, number=3, user={"login": "other"})]]
        self.assertEqual(uptime.incidents("issues"), {"API": 1})
