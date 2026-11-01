#!/usr/bin/env python3
"""Validate every saved processor/v1 envelope against the repository schema."""
import argparse
import json
import pathlib
import sys

from jsonschema import Draft202012Validator

here = pathlib.Path(__file__).resolve()
repo = here.parents[3]
schema = json.loads((repo / "docs/contracts/processor-v1.schema.json").read_text(encoding="utf-8"))
defs = schema["$defs"]


def make_validator(kind: str) -> Draft202012Validator:
    wrapper = {
        "$schema": "https://json-schema.org/draft/2020-12/schema",
        "$ref": "#/$defs/" + kind,
        "$defs": defs,
    }
    Draft202012Validator.check_schema(wrapper)
    return Draft202012Validator(wrapper)


request_validator = make_validator("request")
response_validator = make_validator("response")

parser = argparse.ArgumentParser()
parser.add_argument("--dir", default="evidence/p2-envelopes")
args = parser.parse_args()
envelope_dir = pathlib.Path(args.dir)
envelopes = sorted(envelope_dir.glob("*.json"))
results = []
for path in envelopes:
    kind = "request" if path.name.endswith("-request.json") else "response"
    try:
        document = json.loads(path.read_text(encoding="utf-8"))
    except Exception as error:  # noqa: BLE001
        results.append({"file": path.name, "kind": kind, "ok": False, "errors": ["unparsable: " + str(error)]})
        continue
    validator = request_validator if kind == "request" else response_validator
    errors = sorted(validator.iter_errors(document), key=lambda e: list(e.path))
    results.append({
        "file": path.name,
        "kind": kind,
        "ok": not errors,
        "errors": ["/".join(str(p) for p in error.path) + ": " + error.message for error in errors][:5],
    })

expected_pass = {
    "round-trip-request.json", "round-trip-response.json",
    "big-integer-request.json", "big-integer-response.json",
    "query-small-buffer-request.json", "query-small-buffer-response.json",
    "query-budget-request.json", "query-budget-response.json",
    "query-after-close-request.json", "query-after-close-response.json",
    "duplicate-key-request.json", "duplicate-key-response.json",
    "cross-instance-leak-request.json", "cross-instance-leak-response.json",
    "cross-instance-reuse-request.json", "cross-instance-reuse-response.json",
    "bad-pointer-request.json", "bad-pointer-response.json",
    "dependencies-request.json", "dependencies-response.json",
    "pipeline-1-request.json", "pipeline-1-response.json",
    "pipeline-2-request.json", "pipeline-2-response.json",
}
present = {r["file"] for r in results}
missing = sorted(expected_pass - present)
failures = [r for r in results if r["file"] in expected_pass and not r["ok"]]
unexpected_passes = [r for r in results if r["file"] not in expected_pass and r["ok"] and r["kind"] == "response"]

big_integer_request = envelope_dir / "big-integer-request.json"
big_integer_transport = "missing"
if big_integer_request.exists():
    document = json.loads(big_integer_request.read_text(encoding="utf-8"))
    value = document.get("input", {}).get("value_text")
    big_integer_transport = "decimal string" if isinstance(value, str) else "numeric (precision loss)"

report = {
    "experiment": "P2 envelope conformance against docs/contracts/processor-v1.schema.json",
    "schema": "docs/contracts/processor-v1.schema.json",
    "validator": "jsonschema " + getattr(__import__("importlib.metadata", fromlist=["version"]), "version")("jsonschema"),
    "checked": len(results),
    "results": results,
    "expected_pass_checked": sorted(expected_pass),
    "missing_expected": missing,
    "expected_pass_failures": failures,
    "big_integer_transport": big_integer_transport,
    "note": "Responses for malformed, double-document, wrong-invocation and trap cases are expected to fail validation or parsing; they are rejected on purpose.",
    "unexpectedly_valid_responses": [r["file"] for r in unexpected_passes],
    "verdict": "passed" if not failures and not missing and results and big_integer_transport == "decimal string" else "failed",
}

pathlib.Path("evidence/p2-schema.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
print("checked", len(results), "envelopes; verdict", report["verdict"])
for result in results:
    mark = "PASS" if result["ok"] else "FAIL"
    print("[" + mark + "]", result["file"], ("; ".join(result["errors"]) if result["errors"] else ""))
if missing:
    print("missing expected envelopes:", ", ".join(missing))
if big_integer_transport != "decimal string":
    print("big-integer transport:", big_integer_transport)
if not results:
    print("no envelopes found in", envelope_dir)
if failures or missing or not results or big_integer_transport != "decimal string":
    sys.exit(1)
