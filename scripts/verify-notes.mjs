#!/usr/bin/env node
// Fons repository policy checker. Uses only Node.js built-ins; does not modify files.
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { lstatSync, readFileSync, readdirSync, realpathSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const LIFECYCLES = new Set(['proposed', 'implemented', 'rejected', 'archived']);
const CLASSES = new Set(['feature', 'bug-fix', 'simplification', 'architecture', 'process', 'testing']);
const NOTES = 'docs/notes';
const LEGACY_NOTES = '.agents/notes';
const MANIFEST = `${NOTES}/archived/manifest.json`;
const BASELINE_MANIFESTS = [MANIFEST, `${LEGACY_NOTES}/archived/manifest.json`];
const DEFAULT_ROOT = fileURLToPath(new URL('../', import.meta.url));
const PROPOSAL = ['Problem', 'Proposal', 'Alternatives considered', 'Acceptance criteria', 'Risks'];
const DECISION = ['Problem', 'Decision', 'Alternatives considered', 'Consequences'];
const FORBIDDEN = new Set(['Proposal', 'Plan', 'Migration plan', 'Acceptance criteria']);

function validDate(value) {
  const date = new Date(`${value}T00:00:00.000Z`);
  return !Number.isNaN(date.valueOf()) && date.toISOString().slice(0, 10) === value;
}

function validName(name) {
  const match = /^(\d{4}-\d{2}-\d{2})-[a-z0-9]+(?:-[a-z0-9]+)*(?:\.zh-CN)?\.md$/.exec(name);
  return Boolean(match && validDate(match[1]));
}

function manifestKey(key) {
  const parts = key.split('/');
  return parts.length === 2 && CLASSES.has(parts[0]) && validName(parts[1]);
}

function statOrMissing(file) {
  try { return lstatSync(file); } catch (error) {
    if (error.code === 'ENOENT') return null;
    throw error;
  }
}

function inside(root, target) {
  const relative = path.relative(root, target);
  return relative !== '..' && !relative.startsWith(`..${path.sep}`) && !path.isAbsolute(relative);
}

// Preserve line positions while excluding fenced/inline code from heading and link scans.
function proseOnly(text) {
  let fence;
  const lines = text.split('\n').map((line) => {
    const opening = /^ {0,3}(`{3,}|~{3,})/.exec(line);
    if (!fence && opening) {
      fence = opening[1];
      return line.replace(/[^\n]/g, ' ');
    }
    if (fence) {
      if (new RegExp(`^ {0,3}${fence[0]}{${fence.length},}\\s*$`).test(line)) fence = undefined;
      return line.replace(/[^\n]/g, ' ');
    }
    return line;
  });
  return lines.join('\n').replace(/(`+)([\s\S]*?)\1/g, (match) => match.replace(/[^\n]/g, ' '));
}

function markdownParts(text) {
  // Locate real comments after masking code; preserve original code as section content.
  const body = [];
  let cursor = 0;
  const prose = proseOnly(text).replace(/<!--[\s\S]*?-->/g, (comment, offset) => {
    body.push(text.slice(cursor, offset), text.slice(offset, offset + comment.length).replace(/[^\n]/g, ' '));
    cursor = offset + comment.length;
    return comment.replace(/[^\n]/g, ' ');
  });
  body.push(text.slice(cursor));
  return { prose, body: body.join('') };
}

function parseManifest(text, label, errors) {
  try {
    const value = JSON.parse(text);
    if (!value || value.version !== 1 || !value.files || Array.isArray(value.files)
      || typeof value.files !== 'object' || Object.keys(value).some((key) => !['version', 'files'].includes(key))) {
      throw new Error('expected {"version":1,"files":{...}}');
    }
    for (const [key, hash] of Object.entries(value.files)) {
      if (!manifestKey(key) || typeof hash !== 'string' || !/^[a-f0-9]{64}$/.test(hash)) {
        throw new Error(`invalid archive entry: ${key}`);
      }
    }
    return new Map(Object.entries(value.files));
  } catch (error) {
    errors.push(`${label}: invalid manifest (${error.message})`);
    return new Map();
  }
}

function checkFormat(text, lifecycle, label, errors) {
  const lines = text.split('\n');
  if (!/^# Agent Note: \S.*$/.test(lines[0] ?? '') || lines[1] !== '') {
    errors.push(`${label}: expected title and blank second line`);
  }
  const expected = lifecycle === 'archived' ? 'implemented' : lifecycle;
  const status = lines[2] ?? '';
  if (expected === 'rejected' ? !/^Status: rejected — \S.*$/.test(status) : status !== `Status: ${expected}`) {
    errors.push(`${label}: Status must match ${lifecycle}`);
  }
  if (lifecycle === 'archived') {
    const archived = /^Archived: (\d{4}-\d{2}-\d{2})$/.exec(lines[3] ?? '');
    if (!archived || !validDate(archived[1]) || lines[4] !== '') {
      errors.push(`${label}: expected valid Archived date immediately after Status and a blank line`);
    }
  } else if (lines[3] !== '') {
    errors.push(`${label}: expected a blank line after Status`);
  }

  const content = markdownParts(text);
  const bodyLines = content.body.split('\n');
  const prose = content.prose.split('\n');
  if (prose.filter((line) => /^Status:/.test(line)).length !== 1) {
    errors.push(`${label}: exactly one Status line is required`);
  }
  const headings = prose.flatMap((line, index) => {
    const match = /^## (.+?)\s*$/.exec(line);
    return match ? [{ name: match[1], index }] : [];
  });
  if (headings[0]?.name !== 'Problem') errors.push(`${label}: first section must be Problem`);
  const required = expected === 'implemented' ? DECISION : PROPOSAL;
  let previous = -1;
  for (const name of required) {
    const matches = headings.filter((heading) => heading.name === name);
    if (matches.length !== 1) {
      errors.push(`${label}: require exactly one ${name} section`);
      continue;
    }
    const heading = matches[0];
    if (heading.index <= previous) errors.push(`${label}: required sections are out of order`);
    previous = heading.index;
    const next = headings.find((candidate) => candidate.index > heading.index)?.index ?? lines.length;
    if (!bodyLines.slice(heading.index + 1, next).join('\n').trim()) {
      errors.push(`${label}: ${name} section is empty`);
    }
  }
  if (expected === 'implemented') {
    for (const heading of headings) {
      if (FORBIDDEN.has(heading.name)) errors.push(`${label}: implemented note contains ${heading.name}`);
    }
  }
}

function checkLinks(text, file, root, label, errors) {
  const prose = markdownParts(text).prose;
  // Deliberately limited to ordinary inline Markdown links, not a complete Markdown parser.
  for (const match of prose.matchAll(/\[[^\]\n]+\]\(\s*(?:<([^>]+)>|([^\s)]+))(?:\s+["'][^\n]*?["'])?\s*\)/g)) {
    const destination = match[1] ?? match[2];
    if (/^(?:file:|[A-Za-z]:[\\/])/i.test(destination)) {
      errors.push(`${label}: local links must use relative POSIX paths: ${destination}`);
      continue;
    }
    if (/^[a-z][a-z\d+.-]*:/i.test(destination) || destination.startsWith('//') || destination.startsWith('#')) continue;
    let local;
    try { local = decodeURIComponent(destination.split(/[?#]/, 1)[0]); } catch {
      errors.push(`${label}: malformed link encoding: ${destination}`);
      continue;
    }
    if (!local) continue;
    if (path.isAbsolute(local) || /^[A-Za-z]:[\\/]/.test(local) || local.includes('\\')) {
      errors.push(`${label}: local links must use relative POSIX paths: ${destination}`);
      continue;
    }
    const target = path.resolve(path.dirname(file), local);
    if (!inside(root, target)) {
      errors.push(`${label}: link escapes repository: ${destination}`);
      continue;
    }
    try {
      if (!inside(root, realpathSync(target))) errors.push(`${label}: link resolves outside repository: ${destination}`);
    } catch {
      errors.push(`${label}: missing local link target: ${destination}`);
    }
  }
}

function git(root, args) {
  return execFileSync('git', ['-C', root, ...args], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 8 * 1024 * 1024 });
}

function baselineManifest(root, base, errors) {
  try {
    const sha = git(root, ['rev-parse', '--verify', '--end-of-options', `${base}^{commit}`]).trim();
    if (!/^[a-f0-9]{40,64}$/.test(sha)) throw new Error('invalid resolved commit');
    const baseline = new Map();
    // A directory move must not turn previously sealed history into a new archive.
    // Read both locations, rather than letting a new empty manifest shadow the old one.
    for (const manifest of BASELINE_MANIFESTS) {
      const entry = git(root, ['ls-tree', '--full-tree', sha, '--', manifest]).trim();
      if (!entry) {
        const archive = path.posix.dirname(manifest);
        if (git(root, ['ls-tree', '--full-tree', '-r', sha, '--', archive]).trim()) {
          errors.push(`base ${sha}:${archive}: archive exists without a manifest`);
        }
        continue;
      }
      if (!entry.startsWith('100644 blob ') && !entry.startsWith('100755 blob ')) {
        throw new Error('baseline manifest is not a regular file');
      }
      for (const [originalKey, hash] of parseManifest(git(root, ['show', `${sha}:${manifest}`]), `base ${sha}:${manifest}`, errors)) {
        // Legacy notes were Chinese. Preserve their original bytes under the explicit
        // Chinese name; the newly added English translation has its own sealed entry.
        const key = manifest.startsWith(`${LEGACY_NOTES}/`) && !originalKey.endsWith('.zh-CN.md')
          ? originalKey.replace(/\.md$/, '.zh-CN.md') : originalKey;
        if (baseline.has(key) && baseline.get(key) !== hash) {
          errors.push(`base ${sha}:${key}: conflicting archive entries across note locations`);
        } else baseline.set(key, hash);
      }
    }
    return baseline;
  } catch {
    errors.push(`cannot read trusted archive baseline: ${base}`);
    return new Map();
  }
}

export function verifyNotes({ root = DEFAULT_ROOT, base } = {}) {
  const errors = [];
  const notes = [];
  let resolvedRoot;
  try { resolvedRoot = realpathSync(root); } catch {
    return { errors: [`repository root does not exist: ${root}`], notes: 0, baselineChecked: Boolean(base) };
  }
  const notesRoot = path.join(resolvedRoot, NOTES);
  for (const directory of [path.join(resolvedRoot, 'docs'), notesRoot]) {
    const stat = statOrMissing(directory);
    if (!stat || !stat.isDirectory() || stat.isSymbolicLink()) {
      errors.push(`${path.relative(resolvedRoot, directory)}: expected a real directory`);
    }
  }
  if (statOrMissing(path.join(resolvedRoot, LEGACY_NOTES))) {
    errors.push(`${LEGACY_NOTES}: legacy notes must be moved to ${NOTES}`);
  }

  function walk(directory, parts = []) {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const segments = [...parts, entry.name];
      const relative = segments.join('/');
      const file = path.join(directory, entry.name);
      if (entry.isSymbolicLink()) {
        errors.push(`${relative}: symbolic links are not allowed`);
      } else if (entry.isDirectory()) {
        const valid = parts.length === 0 ? LIFECYCLES.has(entry.name) : parts.length === 1 && CLASSES.has(entry.name);
        if (valid) walk(file, segments);
        else errors.push(`${relative}: unexpected directory`);
      } else if (entry.isFile() && relative === 'archived/manifest.json') {
        // Validated together with archive hashes below.
      } else if (entry.isFile() && segments.length === 3 && validName(entry.name)) {
        notes.push({ file, relative, lifecycle: segments[0] });
      } else {
        errors.push(`${relative}: unexpected file or invalid note filename`);
      }
    }
  }

  const accessibleTree = errors.length === 0;
  if (accessibleTree) walk(notesRoot);
  if (notes.length === 0) errors.push('at least one decision note is required');
  const archives = new Map();
  const pairs = new Map();
  for (const note of notes) {
    const raw = readFileSync(note.file);
    const text = raw.toString('utf8').replace(/^\uFEFF/, '').replace(/\r\n/g, '\n');
    checkFormat(text, note.lifecycle, note.relative, errors);
    const pairKey = note.relative.replace(/\.zh-CN\.md$/, '.md');
    const language = note.relative.endsWith('.zh-CN.md') ? 'zh-CN' : 'en';
    const pair = pairs.get(pairKey) ?? {};
    pair[language] = /^Status: (proposed|implemented|rejected)(?: — .+)?$/m.exec(text)?.[1];
    pairs.set(pairKey, pair);
    if (note.lifecycle === 'archived') {
      archives.set(note.relative.slice('archived/'.length), createHash('sha256').update(raw).digest('hex'));
    } else checkLinks(text, note.file, resolvedRoot, note.relative, errors);
  }
  for (const [key, pair] of pairs) {
    if (!Object.hasOwn(pair, 'en') || !Object.hasOwn(pair, 'zh-CN')) {
      errors.push(`${key}: both English .md and Chinese .zh-CN.md notes are required`);
    } else if (pair.en !== pair['zh-CN']) {
      errors.push(`${key}: bilingual note Status values must match`);
    }
  }

  const manifestFile = path.join(resolvedRoot, MANIFEST);
  const archiveDirectory = accessibleTree ? statOrMissing(path.join(notesRoot, 'archived')) : null;
  const safeArchiveDirectory = archiveDirectory?.isDirectory() && !archiveDirectory.isSymbolicLink();
  const manifestStat = safeArchiveDirectory ? statOrMissing(manifestFile) : null;
  let current = new Map();
  if (manifestStat) {
    if (!manifestStat.isFile() || manifestStat.isSymbolicLink()) errors.push(`${MANIFEST}: expected a regular file`);
    else current = parseManifest(readFileSync(manifestFile, 'utf8'), MANIFEST, errors);
  }
  for (const [key, hash] of archives) {
    if (current.get(key) !== hash) errors.push(`${key}: missing or mismatched archive SHA-256`);
  }
  for (const key of current.keys()) {
    if (!archives.has(key)) errors.push(`${key}: manifest has no matching archived note`);
  }
  if (base !== undefined) {
    for (const [key, hash] of baselineManifest(resolvedRoot, base, errors)) {
      if (current.get(key) !== hash) errors.push(`${key}: previously sealed archive entry was changed or removed`);
    }
  }
  return { errors, notes: notes.length, baselineChecked: base !== undefined };
}

function main() {
  const options = {};
  const args = process.argv.slice(2);
  for (let i = 0; i < args.length; i += 1) {
    if (args[i] === '--help') {
      console.log('Usage: node scripts/verify-notes.mjs [--root path] [--base git-ref]');
      return;
    }
    const key = { '--root': 'root', '--base': 'base' }[args[i]];
    if (!key || options[key] !== undefined || !args[i + 1] || args[i + 1].startsWith('--')) {
      throw new Error('Usage: node scripts/verify-notes.mjs [--root path] [--base git-ref]');
    }
    options[key] = args[++i];
  }
  const result = verifyNotes(options);
  if (!result.baselineChecked) console.log('Archive check: current tree only; pass --base <trusted pre-change commit> for append-only verification.');
  if (result.errors.length) {
    for (const error of result.errors) console.error(`ERROR: ${error}`);
    process.exitCode = 1;
  } else console.log(`Notes verified: ${result.notes}; archive baseline ${result.baselineChecked ? 'checked' : 'not checked'}.`);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try { main(); } catch (error) {
    console.error(`ERROR: ${error.message}`);
    process.exitCode = 1;
  }
}
