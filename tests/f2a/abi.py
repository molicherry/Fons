"""Independently check the processor/v1 wire fixtures against their directional schemas."""
import hashlib
from importlib.metadata import version
import json
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[2]
PROFILE = 'docs/contracts/processor-v1.abi.json'
SCHEMA = 'docs/contracts/processor-v1.schema.json'
VECTORS = 'docs/contracts/examples/processor-v1.vectors.json'
REQUIREMENTS = 'prototypes/f0/requirements.txt'


def check(condition, message):
    if not condition:
        raise ValueError(message)


def digest(path):
    return hashlib.sha256((ROOT / path).read_bytes()).hexdigest()


def load(path):
    return json.loads((ROOT / path).read_bytes())


def validate_vectors():
    from jsonschema import Draft202012Validator
    validator_version = version('jsonschema')
    check('jsonschema==' + validator_version in (ROOT / REQUIREMENTS).read_text().splitlines(),
          'Install the pinned test dependency from ' + REQUIREMENTS)
    profile = load(PROFILE)
    for path, pin in profile['sha256'].items():
        check(digest(path) == pin, 'ABI input changed: ' + path)
    schema, examples = load(SCHEMA), load(VECTORS)
    Draft202012Validator.check_schema(schema)
    validators = {d: Draft202012Validator({'$defs': schema['$defs'], '$ref': '#/$defs/' + d})
                  for d in ('request', 'response', 'queryRequest', 'queryResponse')}
    positive = 0
    pins = set()
    for case in examples['cases']:
        directions = set(case) - {'name'}
        required = {'request', 'response'}
        if case['response']['ok']:
            required.update(('queryRequest', 'queryResponse'))
        check(directions == required, 'Incomplete vector ' + case['name'])
        for d in directions:
            validators[d].validate(case[d])
            positive += 1
        request = case['request']
        check(request['invocation_id'] == case['response']['invocation_id'], 'Unpaired response')
        pins.add(request['provider']['release'])
    check(len(pins) == 1, 'Expected one independent compatibility guest')
    negative = examples['invalid']
    check({v['direction'] for v in negative} == set(validators), 'Missing negative direction')
    for v in negative:
        check(not validators[v['direction']].is_valid(v['document']), 'Expected rejection of ' + v['direction'])
    return dict(abi=profile['abi'], profile_sha256=digest(PROFILE), schema_sha256=digest(SCHEMA),
                vectors_sha256=digest(VECTORS), jsonschema=validator_version,
                guest_sha256=pins.pop().removeprefix('sha256:'), cases=[c['name'] for c in examples['cases']],
                accepted_documents=positive, rejected_documents=len(negative))


def verify_runtime(report, events):
    outputs = ''.join(e.get('Output', '') for e in events
                      if e.get('Test') == 'TestProcessorV1IndependentGuest'
                      and e.get('Package', '').endswith('/plugin/wasm'))
    results = re.findall(r'F2A_ABI guest_sha256=([0-9a-f]{64}) compile_us=(\d+) instantiate_us=(\d+)', outputs)
    check(len(results) == 1 and results[0][0] == report['guest_sha256'], 'Missing or mismatched guest pin')
    check(int(results[0][1]) > 0 and int(results[0][2]) > 0, 'Unmeasurable compile or instantiation time')
    for case in report['cases']:
        check(any(e['Action'] == 'pass' and e.get('Test') == 'TestProcessorV1IndependentGuest/' + case
                  and e['Package'].endswith('/plugin/wasm') for e in events), 'Missing guest vector ' + case)
    memory = re.findall(r'F2A_MEMORY segments=(\d+) initial_bytes=(\d+) sha256=([0-9a-f]{64})', outputs)
    check(len(memory) == 1 and int(memory[0][0]) >= 1024, 'Missing original image comparison')
    report.update(compile_us=int(results[0][1]), instantiate_us=int(results[0][2]),
                  original_segments=int(memory[0][0]), initial_bytes=int(memory[0][1]),
                  initial_memory_sha256=memory[0][2])


if __name__ == '__main__':
    print(json.dumps(validate_vectors(), indent=2))
