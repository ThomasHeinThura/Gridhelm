"""Fingerprint the three JSONL inputs to a local training run."""

import argparse
import hashlib
import json
from pathlib import Path


def reject_constant(value):
    raise ValueError(f"invalid JSON number {value}")


def build_manifest(train, validation, test):
    splits = {}
    previous_files = set()
    for name, path in (("train", train), ("validation", validation), ("test", test)):
        digest = hashlib.sha256()
        rows = 0
        with path.open("rb") as source:
            for rows, line in enumerate(source, start=1):
                try:
                    record = json.loads(line.decode("utf-8"), parse_constant=reject_constant)
                except (ValueError, UnicodeError) as exc:
                    raise ValueError(f"{name} line {rows} is invalid UTF-8 JSON") from exc
                if not isinstance(record, dict) or not record:
                    raise ValueError(f"{name} line {rows} must be a nonempty JSON object")
                digest.update(line)
        if not rows:
            raise ValueError(f"{name} split is empty")
        checksum = digest.hexdigest()
        if checksum in previous_files:
            raise ValueError(f"{name} duplicates an entire split")
        previous_files.add(checksum)
        splits[name] = {"rows": rows, "sha256": checksum}
    return {"version": 1, "format": "jsonl", "splits": splits}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for split in ("train", "validation", "test"):
        parser.add_argument("--" + split, required=True, type=Path)
    args = parser.parse_args()
    try:
        manifest = build_manifest(args.train, args.validation, args.test)
    except (OSError, ValueError) as error:
        parser.exit(1, f"{error}\n")
    print(json.dumps(manifest, indent=2))
