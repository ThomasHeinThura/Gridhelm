"""Recompute the fixed CPU LoRA evaluation and check the promotion threshold."""

import argparse
import hashlib
import json
from pathlib import Path

SCORER = "exact-match-strip-v1"
POLICY = {"samples": 2, "minimum_candidate_matches": 2, "minimum_improvement": 1}
GENERATION = {"max_new_tokens": 12, "do_sample": False}
MAX_TEST_BYTES = 16 << 10
MAX_REPORT_BYTES = 64 << 10


def bounded_read(path, maximum):
    with path.open("rb") as file:
        data = file.read(maximum + 1)
    if not data or len(data) > maximum:
        raise ValueError("evaluation input exceeds its size bounds")
    return data


def test_records(path, expected_sha):
    data = bounded_read(path, MAX_TEST_BYTES)
    if hashlib.sha256(data).hexdigest() != expected_sha:
        raise ValueError("held-out split digest mismatch")
    records = []
    for index, line in enumerate(data.splitlines(), 1):
        record = json.loads(line.decode("utf-8"))
        if (
            not isinstance(record, dict)
            or set(record) != {"prompt", "response"}
            or not all(isinstance(text, str) and text.strip() for text in record.values())
        ):
            raise ValueError(f"held-out row {index} requires a prompt and response")
        records.append(record)
    if len(records) != POLICY["samples"]:
        raise ValueError(f"expected {POLICY['samples']} held-out rows")
    return records


def summarize(rows, records):
    if not isinstance(rows, list) or len(rows) != len(records):
        raise ValueError("evaluation output row count differs from held-out split")
    matches = {"base": 0, "candidate": 0}
    timings = {"base": 0, "candidate": 0}
    for index, (row, record) in enumerate(zip(rows, records, strict=True), 1):
        expected = record["response"].strip()
        if not isinstance(row, dict) or row.get("row") != index or row.get("expected") != expected:
            raise ValueError(f"evaluation output does not match held-out row {index}")
        for role in matches:
            response, duration = row.get(role), row.get(role + "_latency_ns")
            if not isinstance(response, str) or type(duration) is not int or duration < 1:
                raise ValueError(f"invalid {role} result for row {index}")
            matches[role] += response.strip() == expected
            timings[role] += duration
    return {
        "samples": len(records),
        "base_exact_matches": matches["base"],
        "candidate_exact_matches": matches["candidate"],
        "base_mean_latency_ns": timings["base"] // len(records),
        "candidate_mean_latency_ns": timings["candidate"] // len(records),
        "promotable": (
            matches["candidate"] >= POLICY["minimum_candidate_matches"]
            and matches["candidate"] - matches["base"] >= POLICY["minimum_improvement"]
        ),
    }


def verify(report, records, expected_sha):
    if (
        not isinstance(report, dict)
        or report.get("version") != 1
        or report.get("scorer") != SCORER
        or report.get("policy") != POLICY
        or report.get("generation") != GENERATION
        or report.get("test_sha256") != expected_sha
    ):
        raise ValueError("evaluation report policy or held-out digest mismatch")
    actual = summarize(report.get("rows"), records)
    if actual != report.get("summary"):
        raise ValueError("evaluation summary does not match saved outputs")
    return actual


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--test", type=Path, required=True)
    parser.add_argument("--test-sha256", required=True)
    parser.add_argument("--report", type=Path, required=True)
    parser.add_argument("--require-pass", action="store_true")
    args = parser.parse_args()
    try:
        records = test_records(args.test, args.test_sha256)
        report = json.loads(bounded_read(args.report, MAX_REPORT_BYTES))
        result = verify(report, records, args.test_sha256)
    except (OSError, ValueError) as error:
        parser.exit(1, f"{error}\n")
    print(json.dumps(result))
    if args.require_pass and not result["promotable"]:
        parser.exit(1, "candidate is below the frozen promotion threshold\n")


if __name__ == "__main__":
    main()
