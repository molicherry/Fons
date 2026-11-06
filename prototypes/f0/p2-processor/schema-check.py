#!/usr/bin/env python3
"""Independently check saved processor envelopes, including expected negatives."""
import argparse
import datetime
import hashlib
import importlib.metadata
import json
from pathlib import Path

from jsonschema import Draft202012Validator

REPO = Path(__file__).resolve().parents[3]
SCHEMA_PATH = REPO / "docs/contracts/processor-v1.schema.json"
SCHEMA = json.loads(SCHEMA_PATH.read_text(encoding="utf-8"))


def strict_json(raw):
    def pairs(items):
        result = {}
        for key, value in items:
            if key in result:
                raise ValueError("duplicate key " + repr(key))
            result[key] = value
        return result

    def invalid_constant(value):
        raise ValueError("non-finite number " + value)

    return json.loads(raw, object_pairs_hook=pairs, parse_constant=invalid_constant)


def validator(kind):
    wrapper = {"$schema": SCHEMA["$schema"], "$defs": SCHEMA["$defs"], "$ref": "#/$defs/" + kind}
    Draft202012Validator.check_schema(wrapper)
    return Draft202012Validator(wrapper)


VALIDATORS = {kind: validator(kind) for kind in ("request", "response")}


def expectations():
    result = {}
    positive = (
        "round-trip", "big-integer", "query-small-buffer", "query-budget", "query-after-close",
        "cross-instance-leak", "cross-instance-reuse", "bad-pointer", "dependencies",
        "pipeline-1", "pipeline-2", "data-empty", "data-utf8", "data-binary",
        "authorization-denied", "malformed-query-budget",
    )
    for name in positive:
        for kind in ("request", "response"):
            result[f"{name}-{kind}.json"] = "valid"
    for name in ("malformed", "double", "duplicate-response-key", "failure-with-plan"):
        result[name + "-request.json"] = "valid"
        result[name + "-response.json"] = "invalid"
    result["duplicate-key-request.json"] = "invalid"
    result["duplicate-key-response.json"] = "valid"
    result["wrong-invocation-request.json"] = "valid"
    result["wrong-invocation-response.json"] = "wrong-invocation"
    # A trap can follow structurally valid output. Only the Host experiment
    # can establish execution acceptance; JSON validity never implies that.
    result["trap-after-write-request.json"] = "valid"
    result["trap-after-write-response.json"] = "valid"
    for name in ("oversize", "deadline", "blocking-import", "stderr-flood"):
        result[name + "-request.json"] = "valid"
    return result


def check(directory):
    directory = Path(directory)
    expected = expectations()
    paths = sorted(directory.glob("*.json"))
    present = {path.name for path in paths}
    missing = sorted(set(expected) - present)
    results = []
    documents = {}
    for path in paths:
        kind = "request" if path.name.endswith("-request.json") else "response"
        errors = []
        try:
            document = strict_json(path.read_text(encoding="utf-8"))
            documents[path.name] = document
            errors = [error.message for error in VALIDATORS[kind].iter_errors(document)]
        except (ValueError, UnicodeError, OSError, RecursionError) as error:
            errors = [str(error)]
        expectation = expected.get(path.name, "valid")
        if expectation == "wrong-invocation" and not errors:
            request_name = path.name.replace("-response.json", "-request.json")
            request = documents.get(request_name)
            if request is None:
                errors = ["matching request is missing or invalid"]
            elif documents[path.name].get("invocation_id") != request.get("invocation_id"):
                errors = ["invocation_id mismatch"]
        should_reject = expectation in ("invalid", "wrong-invocation")
        results.append({
            "file": path.name, "kind": kind, "expected": expectation,
            "valid": not errors, "ok": bool(errors) if should_reject else not errors,
            "errors": errors[:8],
        })
    big = documents.get("big-integer-request.json", {}).get("input", {}).get("value_text")
    response = documents.get("big-integer-response.json", {}).get("result", {}).get("value_text")
    integer_ok = big == "9007199254740993" and response == "18014398509481986"
    failures = [result for result in results if not result["ok"]]
    return {
        "experiment": "F0-E02 independent strict-JSON, Schema and invocation checks",
        "finished_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "schema": "docs/contracts/processor-v1.schema.json",
        "schema_sha256": hashlib.sha256(SCHEMA_PATH.read_bytes()).hexdigest(),
        "validator": "jsonschema " + importlib.metadata.version("jsonschema"),
        "checked": len(results), "results": results, "missing_expected": missing,
        "expected_failures": failures,
        "big_integer_transport": "decimal string" if integer_ok else "missing or incorrect",
        "execution_scope": "JSON/Schema checks do not establish normal guest exit, cancellation, or resource reclamation; Host cases verify those separately.",
        "verdict": "passed" if results and not missing and not failures and integer_ok else "failed",
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dir", default="evidence/p2-envelopes")
    parser.add_argument("--out", default="evidence/p2-schema.json")
    args = parser.parse_args()
    report = check(args.dir)
    output = Path(args.out)
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(f"checked {report['checked']} envelopes; verdict {report['verdict']}")
    for result in report["results"]:
        print("[" + ("PASS" if result["ok"] else "FAIL") + "]", result["file"], "expected=" + result["expected"], "; ".join(result["errors"]))
    if report["missing_expected"]:
        print("missing required envelopes:", ", ".join(report["missing_expected"]))
    return 0 if report["verdict"] == "passed" else 1


if __name__ == "__main__":
    raise SystemExit(main())
