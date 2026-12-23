#!/usr/bin/env node
// Native Windows minimum acceptance. Cross-builds never enter the passed path.
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, statSync, writeFileSync, openSync, closeSync } from 'node:fs';
import { tmpdir, platform, arch, release as osRelease, cpus, totalmem } from 'node:os';
import { dirname, join, resolve, relative, isAbsolute } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const options = { go: process.env.FONS_GO || 'go' };
const seen = new Set();
try {
  for (let i = 2; i < process.argv.length; i++) {
    const flag = process.argv[i];
    if (flag === '--help') { console.log('Usage: node scripts/verify-f1-windows.mjs [--go PATH] [--out NEW_OR_EMPTY_DIRECTORY]'); process.exit(0); }
    if (!['--go', '--out'].includes(flag) || seen.has(flag) || !process.argv[i + 1] || process.argv[i + 1].startsWith('--')) throw new Error('Invalid or repeated argument');
    seen.add(flag); options[flag.slice(2)] = process.argv[++i];
  }
  if (options.out) {
    options.out = resolve(options.out);
    for (const path of ['cmd', 'internal', 'examples', 'tests', 'scripts']) {
      const r = relative(join(root, path), options.out);
      if (!r.startsWith('..') && !isAbsolute(r)) throw new Error('--out must be outside source directories');
    }
    if (existsSync(options.out) && (!statSync(options.out).isDirectory() || readdirSync(options.out).length)) throw new Error('--out must be new or empty');
    mkdirSync(options.out, { recursive: true });
  } else options.out = mkdtempSync(join(tmpdir(), 'fons-f1-windows-'));
} catch (error) { console.error(`verify:f1:windows: ${error.message}`); process.exit(2); }

const hash = bytes => createHash('sha256').update(bytes).digest('hex');
const timestamp = () => new Date().toISOString();
const environment = { ...process.env, GOTOOLCHAIN: 'local' };
const goVersion = spawnSync(options.go, ['version'], { cwd: root, env: environment, encoding: 'utf8', timeout: 10000 });
const manifest = {
  version: 1, started_at: timestamp(),
  scope: 'F1 Windows amd64 native minimum acceptance: CLI workflow/restart/stop, fixed-slot exclusion, named-pipe frames, SID/ACL denial, path aliases and immutable publication',
  base_commit: (spawnSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).stdout || '').trim(),
  dirty: (spawnSync('git', ['status', '--porcelain'], { cwd: root, encoding: 'utf8' }).stdout || '').trim().length > 0,
  environment: { os: platform(), architecture: arch(), kernel: osRelease(), cpus: cpus().length, memory_bytes: String(totalmem()), go: (goVersion.stdout || '').trim(), node: process.version },
  sources: {}, commands: [], platform_status: { windows_amd64: 'not-run', linux_amd64: 'not-run', linux_arm64: 'deferred', windows_arm64: 'deferred' },
  limitation: 'This is native platform minimum acceptance, not release qualification, a power-loss durability proof, or the Linux performance workload. ARM64 remains deferred.',
};
function collect(path) {
  for (const item of readdirSync(join(root, path), { withFileTypes: true }).sort((a,b)=>a.name.localeCompare(b.name))) {
    const child = join(path, item.name);
    // Web projects install and publish independently of this Go executable.
    if (item.isDirectory() && /^examples\/web\/[^/]+\/(node_modules|dist)$/.test(child.replaceAll('\\','/'))) continue;
    if (item.isDirectory()) collect(child);
    else if (item.isFile()) manifest.sources[child.replaceAll('\\','/')] = hash(readFileSync(join(root,child)));
  }
}
for (const path of ['cmd', 'internal', 'examples', 'tests/f1']) collect(path);
for (const path of ['go.mod', 'go.sum', '.gitattributes', 'scripts/verify-f1-windows.mjs', '.github/workflows/f1-headless.yml', 'docs/acceptance-spec.md', 'docs/implementation-plan.md', 'docs/detailed-design/core.md']) manifest.sources[path] = hash(readFileSync(join(root,path)));
function save(verdict) {
  manifest.verdict = verdict; manifest.finished_at = timestamp();
  writeFileSync(join(options.out, 'run.json'), `${JSON.stringify(manifest,null,2)}\n`);
}
console.log(`F1 Windows evidence: ${options.out}`);
if (platform() !== 'win32' || arch() !== 'x64' || goVersion.status !== 0 || !/^go version go1\.26\.0\b/.test(manifest.environment.go)) {
  manifest.reason = 'Native Windows amd64 and Go 1.26.0 are required; a cross-build cannot pass this entry';
  save('blocked'); console.error(manifest.reason); process.exit(2);
}
if (!process.env.FONS_WINDOWS_TEST_USERNAME || !process.env.FONS_WINDOWS_TEST_PASSWORD) {
  manifest.reason = 'A separate ordinary local test account is required for the native SID/ACL denial test (FONS_WINDOWS_TEST_USERNAME and FONS_WINDOWS_TEST_PASSWORD)';
  save('blocked'); console.error(manifest.reason); process.exit(2);
}
function run(id, args) {
  const log = `${id}.log`, fd = openSync(join(options.out, log), 'w');
  const command = { id, executable: options.go, argv: args, started_at: timestamp(), log };
  const started = performance.now();
  let result;
  try { result = spawnSync(options.go, args, { cwd: root, env: environment, stdio: ['ignore', fd, fd], timeout: 300000 }); }
  finally { closeSync(fd); }
  Object.assign(command, { status: result.status === 0 ? 'passed' : 'failed', exit_code: result.status, signal: result.signal, elapsed_ms: Math.round(performance.now()-started), finished_at: timestamp(), log_sha256: hash(readFileSync(join(options.out, log))) });
  if (result.error) command.reason = result.error.code || 'command did not complete';
  manifest.commands.push(command); console.log(`${id}: ${command.status}`); return command.status === 'passed';
}
let passed = run('go-tests', ['test', '-json', '-count=1', './...']);
passed = run('go-vet', ['vet', './...']) && passed;
passed = run('windows-amd64-build', ['build', '-o', join(options.out, 'fons-windows-amd64.exe'), './cmd/fons']) && passed;
const tests = readFileSync(join(options.out, 'go-tests.log'), 'utf8').split('\n').flatMap(line => { try { return [JSON.parse(line)]; } catch { return []; } });
manifest.tests = { passed: tests.filter(x=>x.Action==='pass'&&x.Test).length, failed: tests.filter(x=>x.Action==='fail'&&x.Test).length, skipped: tests.filter(x=>x.Action==='skip'&&x.Test).length };
manifest.required_tests = ['TestF1WindowsNativeAcceptance', 'TestWindowsSlotAliasesAndHardlinks', 'TestWindowsHeldLockCannotBeDeletedOrReplaced', 'TestWindowsPublicationWithOccupiedDestination', 'TestWindowsPipeExplicitACLAndCrossAccountDenial'];
manifest.missing_tests = manifest.required_tests.filter(name => !tests.some(x=>x.Test===name && x.Action==='pass'));
if (manifest.tests.skipped || manifest.missing_tests.length) { passed = false; manifest.reason = 'Required native cases must execute without skipped or missing tests'; }
manifest.platform_status.windows_amd64 = passed ? 'passed' : 'failed';
save(passed ? 'passed' : 'failed');
console.log(`F1 Windows amd64 native verdict: ${manifest.verdict}; ARM64: deferred`);
process.exit(passed ? 0 : 1);
