#!/usr/bin/env python3
"""Validate every saved processor/v1 envelope against the repository schema."""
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

envelopes = sorted(pathlib.Path("evidence/p2-envelopes").glob("*.json"))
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
failures = [r for r in results if r["file"] in expected_pass and not r["ok"]]
unexpected_passes = [r for r in results if r["file"] not in expected_pass and r["ok"] and r["kind"] == "response"]

report = {
    "experiment": "P2 envelope conformance against docs/contracts/processor-v1.schema.json",
    "schema": "docs/contracts/processor-v1.schema.json",
    "validator": "jsonschema " + getattr(__import__("importlib.metadata", fromlist=["version"]), "version")("jsonschema"),
    "checked": len(results),
    "results": results,
    "expected_pass_checked": sorted(expected_pass),
    "expected_pass_failures": failures,
    "note": "Responses for malformed, double-document, wrong-invocation and trap cases are expected to fail validation or parsing; they are rejected on purpose.",
    "unexpectedly_valid_responses": [r["file"] for r in unexpected_passes],
    "verdict": "passed" if not failures else "failed",
}

pathlib.Path("evidence/p2-schema.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
print("checked", len(results), "envelopes; verdict", report["verdict"])
for result in results:
    mark = "PASS" if result["ok"] else "FAIL"
    print("[" + mark + "]", result["file"], ("; ".join(result["errors"]) if result["errors"] else ""))
if failures:
    sys.exit(1)
