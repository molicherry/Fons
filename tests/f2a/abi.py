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


COST_VARIANTS = ('go1', 'go3', 'wasm1', 'wasm3')


def invocation_verdicts(results):
    """Recompute each budget from the measurements, ignoring any recorded verdict."""
    limits = load('tests/f1/budgets.json')['thresholds']
    expected = {(task, size, workers) for task in ('validate', 'transform', 'compute')
                for size in (64, 4096) for workers in (1, 4, 8)}
    check(isinstance(results, dict) and set(results) == set(COST_VARIANTS), 'Incomplete invocation variants')

    def positive(n):
        return type(n) is int and n > 0

    passed = {}
    for variant, data in results.items():
        stages = int(variant[-1])
        check(data['variant'] == variant and type(data['stages']) is int and data['stages'] == stages,
              'Wrong cost variant')
        if variant.startswith('wasm'):
            check(re.fullmatch(r'sha256:[0-9a-f]{64}', data['guest_pin']), 'Missing cost guest pin')
            check(isinstance(data['cold'], list) and len(data['cold']) == stages
                  and all(positive(c['compile_us']) and positive(c['instantiate_us']) for c in data['cold']),
                  'Missing cold samples')
        else:
            check(data['guest_pin'] == '' and data['cold'] is None, 'Unexpected guest in Go comparison')
        rows = data['rows']
        check(isinstance(rows, list) and len(rows) == len(expected) and
              {(r['task'], r['input_bytes'], r['workers']) for r in rows} == expected,
              'Incomplete invocation cost coverage')
        peaks = [r['peak_so_far_kib'] for r in [*(data['cold'] or []), *rows]]
        check(all(map(positive, peaks)) and positive(data['max_rss_kib']) and
              peaks == sorted(peaks) and peaks[-1] <= data['max_rss_kib'],
              'Inconsistent process peak measurements ' + variant)
        for r in rows:
            rate = r['calls_per_second']
            check(all(type(r[k]) is int for k in ('input_bytes', 'workers', 'warmups', 'calls', 'errors',
                                                  'p50_ns', 'p95_ns', 'p99_ns')) and
                  type(rate) in (int, float) and 0 < rate < float('inf') and
                  r['warmups'] == 10 and r['calls'] == 100 and r['errors'] == limits['errors'] and
                  0 < r['p50_ns'] <= r['p95_ns'] <= r['p99_ns'], 'Invalid invocation sample ' + variant)
        passed[variant] = (data['max_rss_kib'] <= limits['max_rss_kib'] and all(
            r['p95_ns'] <= limits['p95_ms'] * 1_000_000 and r['p99_ns'] <= limits['p99_ms'] * 1_000_000
            and r['calls_per_second'] >= limits['throughput_per_second'] for r in rows))
    check(results['wasm1']['guest_pin'] == results['wasm3']['guest_pin'], 'Mismatched cost guest')
    return passed


def review_invocations(results):
    """Require a complete passing suite in an existing native report."""
    verdicts = invocation_verdicts(results)
    check(all(ok and results[name]['passed'] is True for name, ok in verdicts.items()),
          'Processor invocation budget or verdict')


def invocation_costs(run):
    """Use a separate OS process and high-water mark per combination of runtime and depth."""
    results = {}
    for variant in COST_VARIANTS:
        log = run('cost-' + variant, 'test', '-tags', 'fons_wasm,fons_cost', '-count=1', '-v',
                  '-run', '^TestProcessorV1Costs$/^' + variant + '$', './internal/plugin/wasm')
        lines = [line.split('F2A_COST ', 1)[1] for line in log.read_text().splitlines() if 'F2A_COST ' in line]
        check(len(lines) == 1, 'Missing invocation cost report ' + variant)
        results[variant] = json.loads(lines[0])
    for name, passed in invocation_verdicts(results).items():
        results[name]['passed'] = passed
    return results


if __name__ == '__main__':
    print(json.dumps(validate_vectors(), indent=2))
