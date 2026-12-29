#!/usr/bin/env node
// Retained, scoped F1 evidence. No npm dependencies or implicit downloads.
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
    if (flag === '--help') { console.log('Usage: npm run verify:f1 -- [--go PATH] [--out NEW_OR_EMPTY_DIRECTORY]'); process.exit(0); }
    if (!['--go', '--out'].includes(flag) || seen.has(flag) || !process.argv[i + 1] || process.argv[i + 1].startsWith('--')) throw new Error('Invalid or repeated argument');
    seen.add(flag); options[flag.slice(2)] = process.argv[++i];
  }
  if (options.out) {
    options.out = resolve(options.out);
    for (const protectedPath of ['cmd', 'internal', 'examples', 'tests', 'scripts']) {
      const r = relative(join(root, protectedPath), options.out);
      if (!r.startsWith('..') && !isAbsolute(r)) throw new Error('--out must be outside source directories');
    }
    if (existsSync(options.out) && (!statSync(options.out).isDirectory() || readdirSync(options.out).length)) throw new Error('--out must be new or empty');
    mkdirSync(options.out, { recursive: true });
  } else options.out = mkdtempSync(join(tmpdir(), 'fons-f1-'));
} catch (error) { console.error(`verify:f1: ${error.message}`); process.exit(2); }

console.log(`F1 evidence: ${options.out}`);
const hash = bytes => createHash('sha256').update(bytes).digest('hex');
const timestamp = () => new Date().toISOString();
const environment = { ...process.env, GOTOOLCHAIN: 'local', FONS_F1_METRICS_OUT: join(options.out, 'metrics.json') };
const goVersion = spawnSync(options.go, ['version'], { cwd: root, env: environment, encoding: 'utf8', timeout: 10000 });
const manifest = {
  version: 1, started_at: timestamp(),
  scope: 'F1 Linux amd64 native application regression; Windows amd64 build only; ARM64 deferred by maintainer on 2026-11-06',
  base_commit: spawnSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).stdout.trim(),
  dirty: spawnSync('git', ['status', '--porcelain'], { cwd: root, encoding: 'utf8' }).stdout.trim().length > 0,
  environment: { os: platform(), architecture: arch(), kernel: osRelease(), cpus: cpus().length, memory_bytes: String(totalmem()), go: (goVersion.stdout || '').trim(), node: process.version },
  sources: {}, commands: [], platform_status: { linux_amd64: 'not-run', windows_amd64: 'not-run', linux_arm64: 'deferred', windows_arm64: 'deferred' },
  limitation: 'A cross-build is not native Windows acceptance. Public SDK, plugins, multi-source execution and release qualification are not established.',
};
function collect(path) {
  const absolute = join(root, path);
  for (const item of readdirSync(absolute, { withFileTypes: true }).sort((a,b)=>a.name.localeCompare(b.name))) {
    const child = join(path, item.name);
    // Web projects install and publish independently of this Go executable.
    if (item.isDirectory() && /^examples\/web\/[^/]+\/(node_modules|dist)$/.test(child.replaceAll('\\','/'))) continue;
    if (item.isDirectory()) collect(child);
    else if (item.isFile()) manifest.sources[child.replaceAll('\\','/')] = hash(readFileSync(join(root,child)));
  }
}
for (const path of ['cmd', 'internal', 'examples', 'tests/f1']) collect(path);
for (const path of ['go.mod','go.sum','package.json','.gitattributes','scripts/verify-f1.mjs','scripts/verify-f1-windows.mjs','.github/workflows/f1-headless.yml','docs/acceptance-spec.md','docs/implementation-plan.md','docs/detailed-design/core.md','docs/f1-acceptance.md','docs/f1-acceptance.zh-CN.md']) {
  if (existsSync(join(root,path))) manifest.sources[path] = hash(readFileSync(join(root,path)));
}
function save(verdict) {
  manifest.verdict = verdict; manifest.finished_at = timestamp();
  if (existsSync(join(options.out, 'metrics.json'))) manifest.metrics_sha256 = hash(readFileSync(join(options.out, 'metrics.json')));
  writeFileSync(join(options.out, 'run.json'), `${JSON.stringify(manifest,null,2)}\n`);
}
if (goVersion.status !== 0 || !/^go version go1\.26\.0\b/.test(manifest.environment.go) || platform() !== 'linux' || arch() !== 'x64') {
  manifest.reason = 'This scoped acceptance requires Go 1.26.0 and native Linux amd64; use --go or FONS_GO to select the toolchain';
  save('blocked'); console.error(manifest.reason); process.exit(2);
}
function run(id, args, extra = {}) {
  const log = `${id}.log`;
  const fd = openSync(join(options.out, log), 'w');
  const command = { id, executable: options.go, argv: args, started_at: timestamp(), log };
  const started = performance.now();
  let result;
  try { result = spawnSync(options.go,args,{ cwd:root, env:{ ...environment,...extra }, stdio:['ignore',fd,fd], timeout:180000 }); }
  finally { closeSync(fd); }
  Object.assign(command, { status:result.status === 0 ? 'passed' : 'failed', exit_code:result.status, signal:result.signal, elapsed_ms:Math.round(performance.now()-started), finished_at:timestamp(), log_sha256:hash(readFileSync(join(options.out,log))) });
  if (result.error) command.reason = result.error.code || 'command did not complete';
  manifest.commands.push(command); console.log(`${id}: ${command.status}`); return command.status === 'passed';
}
let passed = run('go-tests',['test','-json','-race','-count=1','./...']);
passed = run('go-vet',['vet','./...']) && passed;
passed = run('linux-amd64-build',['build','-o',join(options.out,'fons-linux-amd64'),'./cmd/fons'],{ GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0' }) && passed;
manifest.platform_status.linux_amd64 = passed ? 'passed' : 'failed';
const windows = run('windows-amd64-build',['build','-o',join(options.out,'fons-windows-amd64.exe'),'./cmd/fons'],{ GOOS:'windows',GOARCH:'amd64',CGO_ENABLED:'0' });
const windowsTestsOut = join(options.out,'windows-test-binaries');
mkdirSync(windowsTestsOut);
const windowsTests = run('windows-amd64-tests-build',['test','-c','-o',`${windowsTestsOut}/`,'./...'],{ GOOS:'windows',GOARCH:'amd64',CGO_ENABLED:'0' });
manifest.platform_status.windows_amd64 = windows && windowsTests ? 'built-native-not-run' : 'build-failed';
passed = passed && windows && windowsTests;
const tests = readFileSync(join(options.out,'go-tests.log'),'utf8').split('\n').flatMap(line=>{try{return [JSON.parse(line)];}catch{return [];}});
manifest.tests = { passed:tests.filter(x=>x.Action==='pass'&&x.Test).length, failed:tests.filter(x=>x.Action==='fail'&&x.Test).length, skipped:tests.filter(x=>x.Action==='skip'&&x.Test).length };
if (!existsSync(join(options.out,'metrics.json'))) { passed=false; manifest.reason='Required native performance metrics are missing'; }
save(passed ? 'passed' : 'failed');
console.log(`F1 Linux scoped verdict: ${manifest.verdict}; Windows native: not-run; ARM64: deferred`);
process.exit(passed ? 0 : 1);
