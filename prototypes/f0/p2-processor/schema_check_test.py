"""Regression tests for evidence omission and deliberately invalid envelopes."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("schema_check", Path(__file__).with_name("schema-check.py"))
checker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(checker)


class SchemaEvidenceTests(unittest.TestCase):
    def test_strict_json_rejects_nested_duplicates_and_nonfinite_values(self):
        for text in ('{"input":{"a":1,"a":2}}', '{"n":NaN}', '{"n":Infinity}', '{} {}'):
            with self.subTest(text=text), self.assertRaises(ValueError):
                checker.strict_json(text)

    def test_empty_directory_cannot_pass(self):
        with tempfile.TemporaryDirectory() as directory:
            report = checker.check(directory)
            self.assertEqual(report["verdict"], "failed")
            self.assertTrue(report["missing_expected"])

    def test_negative_fixtures_are_required_too(self):
        required = checker.expectations()
        self.assertEqual(required["duplicate-key-request.json"], "invalid")
        self.assertEqual(required["duplicate-response-key-response.json"], "invalid")
        self.assertEqual(required["failure-with-plan-response.json"], "invalid")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "round-trip-response.json"
            path.write_text(json.dumps({"abi": "processor/v1", "invocation_id": "x", "ok": True, "result": {}}))
            report = checker.check(directory)
            self.assertIn("duplicate-response-key-response.json", report["missing_expected"])
            self.assertEqual(report["verdict"], "failed")

    def test_valid_output_cannot_satisfy_expected_malformed_case(self):
        with tempfile.TemporaryDirectory() as directory:
            (Path(directory) / "malformed-response.json").write_text(json.dumps({
                "abi": "processor/v1", "invocation_id": "x", "ok": True, "result": {},
            }))
            report = checker.check(directory)
            fixture = next(row for row in report["results"] if row["file"] == "malformed-response.json")
            self.assertFalse(fixture["ok"])
            self.assertTrue(fixture["valid"])


if __name__ == "__main__":
    unittest.main()
