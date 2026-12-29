"""Check the reviewed dependency inventory and optionally assemble original notices.

Run on Linux amd64 after installing the locked Go modules and building all
three Web examples. No tool installation, downloads or editing the baseline.
"""
import argparse
from hashlib import sha256
import json
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
BASELINE = ROOT / 'docs/third-party.json'
PROJECTS = ('web', 'examples/web/editor', 'examples/web/inspector')
PROFILES = {
    'default': ('fons', ''),
    'processors': ('fons', 'fons_wasm'),
    'web': ('fons-workspace', 'fons_web'),
    'data': ('fons-workspace', 'fons_data'),
    'full': ('fons-workspace', 'fons_web,fons_data'),
    'recovery': ('fons-recovery', 'fons_web,fons_data,fons_recovery')
}
SERVICES = {
    'service-' + profile: ('fons-service', 'fons_service,' + PROFILES[profile][1])
    for profile in ('web', 'data', 'full')
}
# These classifications come from inspecting the pinned upstream texts.
# The comparison below also locks every byte and package version.
GO_LICENSES = {
    'MIT': {
        'github.com/Microsoft/go-winio', 'github.com/cespare/xxhash/v2',
        'github.com/dustin/go-humanize', 'github.com/jackc/pgpassfile',
        'github.com/jackc/pgservicefile', 'github.com/jackc/pgx/v5',
        'github.com/jackc/puddle/v2', 'github.com/mattn/go-isatty',
        'github.com/ncruces/go-strftime', 'github.com/tdewolff/parse/v2',
        'go.uber.org/atomic'
    },
    'BSD-2-Clause': {'github.com/redis/go-redis/v9'},
    'BSD-3-Clause': {
        'github.com/google/uuid', 'github.com/remyoudompheng/bigfft',
        'golang.org/x/sync', 'golang.org/x/sys', 'golang.org/x/text',
        'modernc.org/libc', 'modernc.org/mathutil', 'modernc.org/memory',
        'modernc.org/sqlite'
    },
    'Apache-2.0': {'github.com/tetratelabs/wazero'}
}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def digest(data):
    return sha256(data).hexdigest()


def read(path):
    def unique(pairs):
        require(len(dict(pairs)) == len(pairs), 'duplicate field in ' + path.name)
        return dict(pairs)
    return json.loads(path.read_bytes(), object_pairs_hook=unique)


def go(*args, target='linux', cwd=ROOT):
    env = dict(os.environ, GOWORK='off', GOPROXY='off', GOFLAGS='', GOTOOLCHAIN='local',
               GOOS=target, GOARCH='wasm' if target == 'wasip1' else 'amd64',
               CGO_ENABLED='1' if target == 'linux' else '0', GOEXPERIMENT='')
    return subprocess.check_output(['go', *args], env=env, cwd=cwd, encoding='utf-8').strip()


def legal(directory, texts, extra=()):
    names = [p.name for p in directory.iterdir() if p.is_file() and
             p.name.upper().startswith(('LICENSE', 'COPYING', 'PATENTS', 'NOTICE', 'THIRDPARTY'))]
    files = {}
    for name in sorted(set(names).union(extra)):
        path = directory / name
        require(not path.is_symlink() and path.is_file(), f'missing {name}')
        b = path.read_bytes()
        require(b.strip(), f'empty {name}')
        files[name] = digest(b)
        texts[files[name]] = b
    require(files, f'missing notices for {directory.name}')
    return files


def go_inventory(texts):
    require(go('version') == 'go version go1.26.0 linux/amd64', 'use Go 1.26.0 on Linux amd64')
    go('mod', 'verify')
    distribution = Path(go('env', 'GOROOT'))
    version = go('env', 'GOVERSION')
    vendor = distribution / 'src/vendor'
    bundled = {}
    for line in (vendor / 'modules.txt').read_text().splitlines():
        if line.startswith('# '):
            _, module, release = line.split()
            bundled[module] = release
    zone = (ROOT / 'internal/modules/tasks/zoneinfo.zip').read_bytes()
    require(zone == (distribution / 'lib/time/zoneinfo.zip').read_bytes(), 'zoneinfo mismatch')
    require('DATA=2025c' in (distribution / 'lib/time/update.bash').read_text(), 'tzdb changed')
    components = {
        'go': dict(version=version, license='BSD-3-Clause', files=legal(distribution, texts)),
        'tzdb': dict(version='2025c', license='LicenseRef-IANA-Public-Domain',
                     sha256=digest(zone), files=legal(distribution / 'lib/time', texts, ['README']))
    }
    expected = {m['Path']:m['Version'] for m in json.loads(go('mod','edit','-json'))['Require']}
    approved = {name:spdx for spdx,group in GO_LICENSES.items() for name in group}
    require(set(approved) == set(expected), 'unreviewed or unused Go requirement')
    sums = set((ROOT / 'go.sum').read_text().splitlines())
    used = set()
    profiles = {}

    def inspect(target, profile, cmd, tags, directory=ROOT):
        args = ['list', '-mod=readonly', '-deps', '-f',
                '{{.ImportPath}}|{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|'
                '{{.Module.Sum}}|{{.Module.Dir}}|{{if .Module.Replace}}replace{{end}}{{end}}']
        if tags:
            args += ['-tags', tags]
        lines = go(*args, cmd, target=target, cwd=directory).splitlines()
        packages = []
        deps = {'go'}
        for line in lines:
            package, data = line.split('|', 1)
            packages.append(package)
            if package == 'fons.dev/fons/internal/modules/tasks':
                deps.add('tzdb')
            if package.startswith('vendor/'):
                name, = [m for m in bundled if package.startswith('vendor/' + m + '/')]
                key = 'vendor/' + name
                deps.add(key)
                if key not in components:
                    components[key] = dict(version=bundled[name], license='BSD-3-Clause',
                                           files=legal(vendor / name, texts))
            if not data:
                continue
            name, v, checksum, source, replacement = data.split('|')
            require(not replacement, 'module replacement in ' + name)
            if name in ('fons.dev/fons','example.org/fons-processors'):
                continue
            require(v == expected.get(name) and f'{name} {v} {checksum}' in sums, 'version ' + name)
            used.add(name)
            deps.add(name)
            if name not in components:
                extra = ['mersenne/LICENSE'] if name == 'modernc.org/mathutil' else []
                components[name] = dict(version=v, license=approved[name], sum=checksum,
                                        files=legal(Path(source), texts, extra))
        require(not {'modernc.org/sqlite/vec','modernc.org/sqlite/vfs'}.intersection(packages),
                'review additional SQLite components')
        if profile == 'default':
            require(not any(p.startswith(('github.com/jackc/', 'github.com/tetratelabs/',
                                         'github.com/redis/', 'github.com/tdewolff/',
                                         'fons.dev/fons/internal/workspace')) for p in packages),
                    'default dependency boundary')
        profiles[target + '/' + profile] = dict(
            command=cmd, tags=tags, packages=len(packages), components=sorted(deps),
            packages_sha256=digest(('\n'.join(packages)+'\n').encode()))

    for target in ('linux','windows'):
        for name, (cmd, tags) in (PROFILES | (SERVICES if target == 'windows' else {})).items():
            inspect(target, name, './cmd/' + cmd, tags)
    inspect('wasip1', 'guest', '.', '', ROOT / 'examples/processors')
    require(used == set(expected), 'Go inputs differ from the approved component set')
    return dict(components=components, profiles=profiles)


def release_inputs(base, pin):
    require(read(base / 'dist/pin.json')['release'] == pin, 'Web v1 release')
    release = base / 'dist' / pin[7:]
    index = release / 'integrity.json'
    require(not release.is_symlink() and not index.is_symlink() and
            'sha256:' + digest(index.read_bytes()) == pin, 'Web v1 index')
    files = read(index)['files']
    require({p.name for p in release.iterdir()} == set(files) | {'integrity.json'},
            'Web release file set')
    for name, record in files.items():
        path = release / name
        require(path.is_file() and not path.is_symlink() and
                str(path.stat().st_size) == record['size'] and
                digest(path.read_bytes()) == record['sha256'], 'Web release file ' + name)
    return read(release / 'graph.json')['inputs']


def web_inventory(texts):
    pins = read(ROOT / 'tests/f2/web-v1.json')['artifacts']
    runtime = {}
    components = {}
    for project in PROJECTS:
        base = ROOT / project
        packages = read(base / 'package-lock.json')['packages']
        sdk = ROOT / 'sdk/web'
        sdk_meta = read(sdk / 'package.json')
        ref = packages['node_modules/@fons/web']
        require(ref['version'] == sdk_meta['version'] and
                ref['resolved'] == 'file:' + os.path.relpath(sdk, base), 'local Web SDK reference')
        for file in ['package.json', *sdk_meta['files']]:
            require((base / 'node_modules/@fons/web' / file).read_bytes() ==
                    (sdk / file).read_bytes(), 'local Web SDK copy')
        for name, info in packages.items():
            if not name or name == 'node_modules/@fons/web':
                continue
            require(name.startswith('node_modules/') and '..' not in name and
                    name.count('node_modules/') == 1, 'review new dependency layout')
            dep = name.removeprefix('node_modules/')
            license_id = info['license']
            require(license_id in ('MIT','Apache-2.0') and info['integrity'].startswith('sha512-'),
                    'unreviewed npm input ' + name)
            entry = dict(version=info['version'], integrity=info['integrity'], license=license_id)
            if dep.startswith('@esbuild/'):
                # Platform-specific builder binaries have package metadata.
                # Record all of them, including the ones npm did not install.
                require(info['optional'] and info['version']==packages['node_modules/esbuild']['version'],
                        'esbuild platform mismatch')
                entry.update(os=info['os'], cpu=info['cpu'], scope='platform-metadata')
            else:
                package = base / name
                meta = read(package / 'package.json')
                require(meta['name'] == dep and meta['version'] == entry['version'] and
                        meta['license'] == license_id, 'npm metadata ' + name)
                entry.update(files=legal(package, texts), scope='tooling')
            require(entry == components.setdefault(dep, entry), 'project drift in ' + dep)

        pin = pins[project]
        deps = set()
        for file in release_inputs(base, pin):
            if not file.startswith('node_modules/'):
                continue
            parts = file.split('/')
            name = '/'.join(parts[1:3]) if parts[1].startswith('@') else parts[1]
            if name != '@fons/web':
                require(name in components and 'files' in components[name], 'unknown Web input')
                deps.add(name)
        runtime[project] = dict(release=pin, components=sorted(deps))
    for name in runtime['web']['components']:
        components[name]['scope'] = 'shared-runtime'
    require(runtime['web']['components'] == ['react','react-dom','scheduler']
            and all(not runtime[p]['components'] for p in PROJECTS[1:]), 'Web bundling boundary')
    return dict(components=components, profiles=runtime)


def inventory():
    texts = {}
    locks = ['go.mod', 'go.sum', 'examples/processors/go.mod', 'tests/f2/web-v1.json']
    locks.extend(p + '/package-lock.json' for p in PROJECTS)
    result = {
        'schema': 'fons.dependency-evidence/v1',
        'locks': {p:digest((ROOT / p).read_bytes()) for p in locks},
        'go': go_inventory(texts),
        'npm': web_inventory(texts),
    }
    return result, texts


def verify(actual, baseline):
    require(actual['schema'] == baseline['schema'], 'unknown inventory')
    for area in ('go','npm'):
        for part in ('components','profiles'):
            a, b = actual[area][part], baseline[area][part]
            changed = sorted(k for k in set(a) | set(b) if a.get(k) != b.get(k))
            require(not changed, f'{area} {part} changed: {changed}')
    require(actual == baseline, 'lock or inventory changed')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--notices', type=Path, help='export reviewed texts to a new directory outside the repository')
    args = parser.parse_args()
    expected = read(BASELINE)
    current, texts = inventory()
    verify(current, expected)
    if args.notices:
        root = args.notices.resolve()
        require(not root.is_relative_to(ROOT), 'choose an external directory')
        root.mkdir(mode=0o700, parents=True, exist_ok=False)
        for key, content in sorted(texts.items()):
            (root / (key + '.txt')).write_bytes(content)
        (root / 'index.json').write_text(json.dumps(current, indent=2, sort_keys=True) + '\n',
                                         encoding='utf-8')
    print('Verified %d Go profiles, %d Web projects, %d original notice files by content.' %
          (len(current['go']['profiles']), len(PROJECTS), len(texts)))


if __name__ == '__main__':
    try:
        main()
    except (ValueError, KeyError, OSError, subprocess.CalledProcessError) as e:
        sys.exit(f'Dependency inventory failed: {e}')
