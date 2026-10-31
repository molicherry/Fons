import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { verifyNotes } from './verify-notes.mjs';

const ACTIVE = 'docs/notes/implemented/process/2026-10-30-repository-notes.md';
const ARCHIVE = 'docs/notes/archived/architecture/2026-10-29-old-decision.md';
const MANIFEST = 'docs/notes/archived/manifest.json';
const SCRIPT = fileURLToPath(new URL('./verify-notes.mjs', import.meta.url));

function fixture(t) {
  const root = mkdtempSync(path.join(os.tmpdir(), 'fons-notes-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  put(root, ACTIVE, note());
  return root;
}

function put(root, name, content) {
  const file = path.join(root, name);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, content);
  if (name.startsWith('docs/notes/') && name.endsWith('.md') && !name.endsWith('.zh-CN.md')) {
    writeFileSync(file.replace(/\.md$/, '.zh-CN.md'), content);
  }
}

function note(state = 'implemented', extra = '') {
  const proposal = state === 'proposed' || state === 'rejected';
  const status = state === 'rejected' ? 'rejected — 不符合当前约束' : 'implemented';
  const heading = `# Agent Note: 使用仓库决策笔记\n\nStatus: ${state === 'proposed' ? state : status}\n${state === 'archived' ? 'Archived: 2026-10-30\n' : ''}\n`;
  return heading + [
    '## Problem\n\n不同会话需要共享约束。',
    `## ${proposal ? 'Proposal' : 'Decision'}\n\n规则保存在仓库。${extra}`,
    '## Alternatives considered\n\n聊天记录便于即时沟通，但难以稳定检索。',
    proposal ? '## Acceptance criteria\n\n校验能识别无效结构。\n\n## Risks\n\n规范需要维护。' : '## Consequences\n\n收益是可追溯，代价是同步维护。',
  ].join('\n\n') + '\n';
}

function seal(root) {
  const files = {};
  for (const suffix of ['.md', '.zh-CN.md']) {
    const name = ARCHIVE.replace(/\.md$/, suffix);
    files[path.posix.relative('docs/notes/archived', name)] = createHash('sha256').update(readFileSync(path.join(root, name))).digest('hex');
  }
  put(root, MANIFEST, JSON.stringify({ version: 1, files }));
}

function git(root, ...args) {
  return execFileSync('git', ['-C', root, ...args], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
}

function commit(root) {
  git(root, 'init', '-q');
  git(root, 'add', '.');
  git(root, '-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-q', '-m', 'fixture');
  return git(root, 'rev-parse', 'HEAD');
}

test('valid lifecycle formats and relative links to repository documents pass', (t) => {
  const root = fixture(t);
  put(root, 'docs/design.md', '# Design\n');
  put(root, ACTIVE, note('implemented', '\n\n[设计](../../../../docs/design.md#section)'));
  put(root, 'docs/notes/proposed/feature/2026-10-30-new-api.md', note('proposed'));
  put(root, 'docs/notes/rejected/feature/2026-10-30-old-api.md', note('rejected'));
  assert.deepEqual(verifyNotes({ root }).errors, []);
});

test('a missing notes tree fails rather than vacuously passing', (t) => {
  const root = fixture(t);
  rmSync(path.join(root, 'docs/notes'), { recursive: true });
  assert.match(verifyNotes({ root }).errors.join('\n'), /at least one decision note/);
});

test('illegal tree entries, impossible dates, and INDEX files fail', (t) => {
  const root = fixture(t);
  put(root, 'docs/notes/implemented/process/2026-02-30-invalid.md', note());
  put(root, 'docs/notes/implemented/process/INDEX.md', '# Index');
  put(root, 'docs/notes/implemented/other/2026-10-30-other.md', note());
  const errors = verifyNotes({ root }).errors.join('\n');
  assert.match(errors, /2026-02-30-invalid/);
  assert.match(errors, /INDEX/);
  assert.match(errors, /unexpected directory/);
});

test('wrong status, empty required sections, and proposal headings in implemented notes fail', (t) => {
  const root = fixture(t);
  put(root, ACTIVE, note().replace('Status: implemented', 'Status: proposed')
    .replace('聊天记录便于即时沟通，但难以稳定检索。', '<!-- not actual content -->') + '\n## Plan\n\n以后实现。\n');
  const errors = verifyNotes({ root }).errors.join('\n');
  assert.match(errors, /Status must match/);
  assert.match(errors, /Alternatives considered section is empty/);
  assert.match(errors, /contains Plan/);
});

test('code examples and inline code do not create false headings or link errors', (t) => {
  const root = fixture(t);
  put(root, ACTIVE, note('implemented', '\n\n```md\n## Proposal\n[示例](missing.md)\n```\n\n`[示例](also-missing.md)`'));
  assert.deepEqual(verifyNotes({ root }).errors, []);
});

test('HTML comment markers in code cannot swallow later headings or links', (t) => {
  const root = fixture(t);
  put(root, ACTIVE, note('implemented', "\n\n```js\nconst marker = '<!--';\n```\n\n`<!--` 后仍有正文。") + '\n<!-- review metadata -->\n');
  assert.deepEqual(verifyNotes({ root }).errors, []);
  put(root, ACTIVE, note('implemented', "\n\n```js\nconst marker = '<!--';\n```\n\n[缺失文档](missing.md)") + '\n<!-- review metadata -->\n');
  assert.match(verifyNotes({ root }).errors.join('\n'), /missing local link target/);
});

test('broken and escaping links are rejected while web and fragment links are ignored', (t) => {
  const root = fixture(t);
  put(root, ACTIVE, note('implemented', '\n\n[不存在](missing.md) [越界](../../../../../outside.md) [网络](https://example.invalid) [锚点](#x)'));
  const errors = verifyNotes({ root }).errors.join('\n');
  assert.match(errors, /missing local link target/);
  assert.match(errors, /link escapes repository/);
  assert.equal(verifyNotes({ root }).errors.length, 4);
});

test('note symlinks are rejected', { skip: process.platform === 'win32' ? 'Windows symlink creation may require privileges' : false }, (t) => {
  const root = fixture(t);
  symlinkSync(path.join(root, ACTIVE), path.join(root, 'docs/notes/implemented/process/2026-10-30-symlink.md'));
  assert.match(verifyNotes({ root }).errors.join('\n'), /symbolic links are not allowed/);
});

test('absolute local links are rejected rather than mistaken for external URI schemes', (t) => {
  const root = fixture(t);
  put(root, ACTIVE, note('implemented', '\n\n[本地](file:///outside.md) [盘符](C:/outside.md)'));
  const errors = verifyNotes({ root }).errors;
  assert.equal(errors.length, 4);
  assert.ok(errors.every((error) => error.includes('local links must use relative POSIX paths')));
});

test('a symlinked archive directory is rejected without reading its manifest', { skip: process.platform === 'win32' ? 'Windows symlink creation may require privileges' : false }, (t) => {
  const root = fixture(t);
  const target = path.join(root, 'external-archive');
  mkdirSync(target);
  writeFileSync(path.join(target, 'manifest.json'), 'must-not-be-parsed');
  symlinkSync(target, path.join(root, 'docs/notes/archived'));
  const errors = verifyNotes({ root }).errors;
  assert.equal(errors.length, 1);
  assert.match(errors[0], /symbolic links are not allowed/);
});

test('a symlinked notes root is rejected without parsing files through it', { skip: process.platform === 'win32' ? 'Windows symlink creation may require privileges' : false }, (t) => {
  const root = fixture(t);
  const target = path.join(root, 'external-notes');
  mkdirSync(path.join(target, 'archived'), { recursive: true });
  writeFileSync(path.join(target, 'archived/manifest.json'), 'must-not-be-parsed');
  rmSync(path.join(root, 'docs/notes'), { recursive: true });
  symlinkSync(target, path.join(root, 'docs/notes'));
  const errors = verifyNotes({ root }).errors.join('\n');
  assert.match(errors, /expected a real directory/);
  assert.doesNotMatch(errors, /invalid manifest/);
});

test('archives use raw-byte hashes and do not require historical links to remain live', (t) => {
  const root = fixture(t);
  put(root, ARCHIVE, note('archived', '\n\n[历史文件](removed.md)').replaceAll('\n', '\r\n'));
  seal(root);
  assert.deepEqual(verifyNotes({ root }).errors, []);
  put(root, ARCHIVE, note('archived', '\n\n[历史文件](removed.md)'));
  assert.match(verifyNotes({ root }).errors.join('\n'), /mismatched archive SHA-256/);
});

test('invalid archive headers and orphan manifest entries fail', (t) => {
  const root = fixture(t);
  put(root, ARCHIVE, note('archived').replace('Archived: 2026-10-30', 'Archived: 2026-02-30'));
  seal(root);
  assert.match(verifyNotes({ root }).errors.join('\n'), /expected valid Archived date/);
  rmSync(path.join(root, ARCHIVE));
  assert.match(verifyNotes({ root }).errors.join('\n'), /manifest has no matching archived note/);
});

test('a corrupt manifest fails and is never repaired', (t) => {
  const root = fixture(t);
  put(root, ARCHIVE, note('archived'));
  put(root, MANIFEST, '{invalid');
  assert.match(verifyNotes({ root }).errors.join('\n'), /invalid manifest/);
  assert.equal(readFileSync(path.join(root, MANIFEST), 'utf8'), '{invalid');
});

test('baseline prevents resealing changed history and deleting the complete archive directory', (t) => {
  const root = fixture(t);
  put(root, ARCHIVE, note('archived'));
  seal(root);
  const base = commit(root);
  assert.deepEqual(verifyNotes({ root, base }).errors, []);
  put(root, ARCHIVE, note('archived', '\n\n改写历史。'));
  seal(root);
  assert.deepEqual(verifyNotes({ root }).errors, []);
  assert.match(verifyNotes({ root, base }).errors.join('\n'), /previously sealed archive entry was changed or removed/);
  rmSync(path.join(root, 'docs/notes/archived'), { recursive: true });
  assert.match(verifyNotes({ root, base }).errors.join('\n'), /previously sealed archive entry was changed or removed/);
});

test('first archive is allowed only against a valid baseline without a manifest', (t) => {
  const root = fixture(t);
  const base = commit(root);
  put(root, ARCHIVE, note('archived'));
  seal(root);
  assert.deepEqual(verifyNotes({ root, base }).errors, []);
  assert.match(verifyNotes({ root, base: 'not-a-commit' }).errors.join('\n'), /cannot read trusted archive baseline/);
});

test('every note requires its language partner and matching lifecycle status', (t) => {
  const root = fixture(t);
  const chinese = ACTIVE.replace(/\.md$/, '.zh-CN.md');
  rmSync(path.join(root, chinese));
  assert.match(verifyNotes({ root }).errors.join('\n'), /both English .md and Chinese .zh-CN.md notes are required/);
  put(root, chinese, note('proposed'));
  assert.match(verifyNotes({ root }).errors.join('\n'), /bilingual note Status values must match/);
  put(root, chinese, note());
  assert.deepEqual(verifyNotes({ root }).errors, []);
});

test('legacy notes in the working tree cannot be silently ignored', (t) => {
  const root = fixture(t);
  put(root, '.agents/notes/implemented/process/2026-10-30-legacy.md', note());
  assert.match(verifyNotes({ root }).errors.join('\n'), /legacy notes must be moved to docs\/notes/);
});

test('legacy archive baseline protects the Chinese bytes after relocation and translation', (t) => {
  const root = fixture(t);
  const legacy = '.agents/notes/archived/architecture/2026-10-29-old-decision.md';
  const raw = note('archived');
  put(root, legacy, raw);
  put(root, '.agents/notes/archived/manifest.json', JSON.stringify({ version: 1, files: {
    'architecture/2026-10-29-old-decision.md': createHash('sha256').update(raw).digest('hex'),
  } }));
  const base = commit(root);
  rmSync(path.join(root, '.agents'), { recursive: true });
  put(root, ARCHIVE, note('archived', '\n\nNew English translation.'));
  put(root, ARCHIVE.replace(/\.md$/, '.zh-CN.md'), raw);
  seal(root);
  assert.deepEqual(verifyNotes({ root, base }).errors, []);
  put(root, ARCHIVE.replace(/\.md$/, '.zh-CN.md'), note('archived', '\n\n改写原中文。'));
  seal(root);
  assert.deepEqual(verifyNotes({ root }).errors, []);
  assert.match(verifyNotes({ root, base }).errors.join('\n'), /previously sealed archive entry was changed or removed/);
  rmSync(path.join(root, 'docs/notes/archived'), { recursive: true });
  assert.match(verifyNotes({ root, base }).errors.join('\n'), /previously sealed archive entry was changed or removed/);
});

test('a newer baseline manifest cannot shadow conflicting legacy history', (t) => {
  const root = fixture(t);
  put(root, ARCHIVE, note('archived'));
  seal(root);
  const legacyRaw = note('archived', '\n\nDifferent trusted history.');
  put(root, '.agents/notes/archived/architecture/2026-10-29-old-decision.md', legacyRaw);
  put(root, '.agents/notes/archived/manifest.json', JSON.stringify({ version: 1, files: {
    'architecture/2026-10-29-old-decision.md': createHash('sha256').update(legacyRaw).digest('hex'),
  } }));
  const base = commit(root);
  rmSync(path.join(root, '.agents'), { recursive: true });
  assert.match(verifyNotes({ root, base }).errors.join('\n'), /conflicting archive entries across note locations/);
});

test('an archive in either baseline location without its manifest is not a first archive', (t) => {
  for (const location of ['docs/notes', '.agents/notes']) {
    const root = fixture(t);
    put(root, `${location}/archived/architecture/2026-10-29-old-decision.md`, note('archived'));
    const base = commit(root);
    rmSync(path.join(root, location, 'archived'), { recursive: true });
    if (location.startsWith('.agents')) rmSync(path.join(root, '.agents'), { recursive: true });
    assert.match(verifyNotes({ root, base }).errors.join('\n'), /archive exists without a manifest/);
  }
});

test('CLI fails closed on an invalid baseline and reports the missing baseline scope', (t) => {
  const root = fixture(t);
  commit(root);
  const ordinary = spawnSync(process.execPath, [SCRIPT, '--root', root], { encoding: 'utf8' });
  assert.ifError(ordinary.error);
  assert.equal(ordinary.status, 0, ordinary.stderr);
  assert.match(ordinary.stdout, /current tree only/);
  const invalid = spawnSync(process.execPath, [SCRIPT, '--root', root, '--base', 'does-not-exist'], { encoding: 'utf8' });
  assert.ifError(invalid.error);
  assert.equal(invalid.status, 1);
  assert.match(invalid.stderr, /cannot read trusted archive baseline/);
});
