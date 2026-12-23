"""Build a pinned local processor/v1 example outside the Host."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess

PROJECT = Path(__file__).resolve().parents[1] / 'examples' / 'processors'


def build(name, operation, out):
    out.mkdir(parents=True, exist_ok=False)
    (out / 'contracts').mkdir()
    env = dict(os.environ, GOOS='wasip1', GOARCH='wasm', CGO_ENABLED='0', GOTOOLCHAIN='local')
    # Pins cover the exact Wasm bytes. Keep the surrounding checkout's
    # revision and dirty flag out of otherwise identical example releases.
    subprocess.run([os.environ.get('FONS_GO', 'go'), 'build', '-trimpath', '-buildvcs=false',
                    '-ldflags', '-s -w -X main.operation=' + operation,
                    '-o', str(out / 'processor.wasm'), '.'], cwd=PROJECT, env=env, check=True)
    for direction in ('input', 'output'):
        shutil.copyfile(PROJECT.parent / 'headless/contracts/text.schema.json', out / f'contracts/{direction}.schema.json')
    contribution = dict(id='normalize', kind='processor-wasm',
                        contract=dict(id='example.transform.normalize', version='1.0.0'),
                        entry='processor.wasm', input_schema='contracts/input.schema.json',
                        output_schema='contracts/output.schema.json')
    manifest = dict(schema='fons.plugin/v1', id=name, version='1.0.0', kinds=['processor-wasm'],
                    requires=dict(host_api=dict(min='1.0.0', max_exclusive='2.0.0'),
                                  processor_abi='processor/v1'), contributions=[contribution])
    if operation == 'lookup':
        manifest['queries'] = [dict(id='example.transform.get', version='1.0.0')]
    if operation in ('lookup', 'prefix'):
        manifest['config_schema'] = 'contracts/config.schema.json'
        shutil.copyfile(PROJECT.parent / 'headless' / manifest['config_schema'], out / manifest['config_schema'])
    if operation == 'final':
        contribution['plan_contract'] = 'example.transform-plan/v1'
    (out / 'plugin.json').write_bytes(json.dumps(manifest, sort_keys=True).encode())
    files = {}
    for path in sorted(out.rglob('*')):
        if path.is_file():
            data = path.read_bytes()
            files[path.relative_to(out).as_posix()] = dict(size=str(len(data)), sha256=hashlib.sha256(data).hexdigest())
    integrity = json.dumps(dict(schema='fons.integrity/v1', files=files), sort_keys=True).encode()
    (out / 'integrity.json').write_bytes(integrity)
    return 'sha256:' + hashlib.sha256(integrity).hexdigest()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('operation', choices=('trim', 'lower', 'wrap', 'prefix', 'lookup', 'final'))
    parser.add_argument('output', type=Path, help='new directory')
    parser.add_argument('--id', help='stable plugin ID for an upgrade')
    args = parser.parse_args()
    directory = args.output.resolve()
    plugin = args.id or 'example.' + args.operation
    release = build(plugin, args.operation, directory)
    print(json.dumps(dict(action='install', plugin_id=plugin, directory=str(directory),
                          release=release, operation_id='install-' + release[7:23])))
