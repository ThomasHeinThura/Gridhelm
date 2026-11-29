import copy
import hashlib
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from evaluation_report import GENERATION, POLICY, SCORER, summarize, test_records, verify


class EvaluationReportTest(unittest.TestCase):
    def test_scores_and_requires_improvement(self):
        records = [
            {"prompt": "one", "response": "A"},
            {"prompt": "two", "response": "B"},
        ]
        rows = [
            {"row": 1, "expected": "A", "base": "X", "candidate": "A", "base_latency_ns": 20, "candidate_latency_ns": 10},
            {"row": 2, "expected": "B", "base": "B", "candidate": " B ", "base_latency_ns": 22, "candidate_latency_ns": 16},
        ]
        self.assertEqual(summarize(rows, records), {
            "samples": 2, "base_exact_matches": 1, "candidate_exact_matches": 2,
            "base_mean_latency_ns": 21, "candidate_mean_latency_ns": 13, "promotable": True,
        })
        rows[0]["candidate"] = "X"
        below = summarize(rows, records)
        self.assertFalse(below["promotable"])
        rows[0]["base"] = rows[0]["candidate"] = "A"
        self.assertFalse(summarize(rows, records)["promotable"])
        rows[0]["expected"] = "X"
        with self.assertRaisesRegex(ValueError, "does not match held-out row"):
            summarize(rows, records)

    def test_rejects_stale_summary_policy_and_digest(self):
        records = [{"prompt": "one", "response": "A"}, {"prompt": "two", "response": "B"}]
        with tempfile.TemporaryDirectory() as root:
            path = Path(root) / "test.jsonl"
            data = "".join(json.dumps(row) + "\n" for row in records).encode()
            path.write_bytes(data)
            digest = hashlib.sha256(data).hexdigest()
            self.assertEqual(test_records(path, digest), records)
            with self.assertRaisesRegex(ValueError, "digest mismatch"):
                test_records(path, "0" * 64)
        rows = [
            {"row": i, "expected": row["response"], "base": "", "candidate": row["response"],
             "base_latency_ns": 5, "candidate_latency_ns": 6}
            for i, row in enumerate(records, 1)
        ]
        report = {
            "version": 1, "scorer": SCORER, "policy": POLICY, "generation": GENERATION, "test_sha256": digest,
            "rows": rows, "summary": summarize(rows, records),
        }
        self.assertTrue(verify(report, records, digest)["promotable"])
        tampered = copy.deepcopy(report)
        tampered["summary"]["candidate_exact_matches"] = 1
        with self.assertRaisesRegex(ValueError, "summary does not match"):
            verify(tampered, records, digest)
        tampered = copy.deepcopy(report)
        tampered["policy"]["minimum_candidate_matches"] = 1
        with self.assertRaisesRegex(ValueError, "policy or held-out digest mismatch"):
            verify(tampered, records, digest)

    def test_cli_blocks_a_truthfully_below_threshold_candidate(self):
        records = [{"prompt": "one", "response": "A"}, {"prompt": "two", "response": "B"}]
        rows = [
            {"row": i, "expected": row["response"], "base": "", "candidate": "",
             "base_latency_ns": 5, "candidate_latency_ns": 6}
            for i, row in enumerate(records, 1)
        ]
        with tempfile.TemporaryDirectory() as root:
            test = Path(root) / "test.jsonl"
            report = Path(root) / "report.json"
            data = "".join(json.dumps(row) + "\n" for row in records).encode()
            digest = hashlib.sha256(data).hexdigest()
            test.write_bytes(data)
            report.write_text(json.dumps({
                "version": 1, "scorer": SCORER, "policy": POLICY, "generation": GENERATION,
                "test_sha256": digest, "rows": rows, "summary": summarize(rows, records),
            }))
            result = subprocess.run([
                sys.executable, "-B", str(Path(__file__).with_name("evaluation_report.py")),
                "--test", str(test), "--test-sha256", digest, "--report", str(report),
                "--require-pass",
            ], capture_output=True, text=True, check=False)
            self.assertEqual(result.returncode, 1)
            self.assertIn("below the frozen promotion threshold", result.stderr)
