import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const defaultRoot = path.resolve(__dirname, '..');

const VERSION_FILES = {
  version: 'VERSION',
  goServer: 'internal/server/server.go',
  fileshelfApi: 'internal/fileshelf/api/server.go',
  webPkg: 'web/package.json',
  iosProjectYml: '../../../../ios/project.yml',
  iosPbxproj: '../../../../ios/HarborDesk.xcodeproj/project.pbxproj',
  state: '.version-state.json',
};

const IGNORED_DIRS = new Set([
  '.git',
  'node_modules',
  'bin',
  'dist',
  'data',
  'scripts',
  'docs',
]);

/**
 * Increment X.Y.Z with base-10 carry at 9 ("逢9进1"):
 *   0.4.8 -> 0.4.9 -> 0.5.0 -> ... -> 0.9.9 -> 1.0.0
 */
export function bumpVersion(version) {
  const trimmed = String(version).trim();
  const match = /^(\d+)\.(\d)\.(\d)$/.exec(trimmed);
  if (!match) {
    throw new Error(
      `Invalid version "${trimmed}". Expected X.Y.Z with single-digit Y and Z (0-9).`,
    );
  }
  let major = Number(match[1]);
  let minor = Number(match[2]);
  let patch = Number(match[3]);
  patch += 1;
  if (patch > 9) {
    patch = 0;
    minor += 1;
    if (minor > 9) {
      minor = 0;
      major += 1;
    }
  }
  return `${major}.${minor}.${patch}`;
}

/**
 * Decide whether a repo-relative POSIX path affects runtime functionality.
 * Ancillary files (docs, markdown, tests, build artifacts, scripts, examples) return false.
 */
export function isFunctionalFile(relPath) {
  const p = relPath.replace(/\\/g, '/').replace(/^\.?\//, '');
  if (!p) return false;

  // Explicit ancillary exclusions
  if (
    p === 'VERSION' ||
    p === '.version-state.json' ||
    p === '.gitignore' ||
    p === 'LICENSE' ||
    p.endsWith('.md') ||
    p.endsWith('.example') ||
    p.endsWith('_test.go') ||
    /\.test\.[cm]?[jt]sx?$/.test(p) ||
    /\.spec\.[cm]?[jt]sx?$/.test(p) ||
    p.startsWith('docs/') ||
    p.startsWith('bin/') ||
    p.startsWith('scripts/') ||
    p.startsWith('web/test/') ||
    p.startsWith('web/node_modules/') ||
    p.startsWith('web/dist/') ||
    p.startsWith('internal/webui/dist/') ||
    p === 'deploy/linux/install_test.sh'
  ) {
    return false;
  }

  // Functional sources & runtime build/deploy manifests
  if (p.startsWith('cmd/') && p.endsWith('.go')) return true;
  if (p.startsWith('internal/') && p.endsWith('.go')) return true;
  if (p.startsWith('web/src/') || p.startsWith('web/public/')) return true;
  if (
    p === 'web/index.html' ||
    p === 'web/package.json' ||
    p === 'web/package-lock.json' ||
    p === 'web/tsconfig.json' ||
    p.startsWith('web/vite.config.') ||
    p === 'go.mod' ||
    p === 'go.sum' ||
    p === 'Makefile' ||
    p === 'deploy/linux/install.sh' ||
    p === 'deploy/linux/harbordesk.service' ||
    (p.startsWith('deploy/nixos/') && p.endsWith('.nix'))
  ) {
    return true;
  }

  return false;
}

function collectFiles(root, dir = '', out = []) {
  const absDir = path.join(root, dir);
  if (!fs.existsSync(absDir)) return out;
  for (const entry of fs.readdirSync(absDir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (IGNORED_DIRS.has(entry.name)) continue;
      if (dir === 'internal/webui' && entry.name === 'dist') continue;
      collectFiles(root, dir ? `${dir}/${entry.name}` : entry.name, out);
    } else if (entry.isFile()) {
      const rel = dir ? `${dir}/${entry.name}` : entry.name;
      if (isFunctionalFile(rel)) out.push(rel);
    }
  }
  return out;
}

function normalizeContent(relPath, buf) {
  const p = relPath.replace(/\\/g, '/');
  if (p === VERSION_FILES.goServer || p === VERSION_FILES.fileshelfApi) {
    return buf
      .toString('utf8')
      .replace(/const Version = "\d+\.\d+\.\d+"/, 'const Version = "__VERSION__"');
  }
  if (p === VERSION_FILES.webPkg) {
    return buf
      .toString('utf8')
      .replace(/"version":\s*"\d+\.\d+\.\d+"/, '"version": "__VERSION__"');
  }
  return buf;
}

export function computeFunctionalSnapshot(root = defaultRoot) {
  const files = collectFiles(root).sort();
  const fileHashes = {};
  const overall = crypto.createHash('sha256');
  for (const rel of files) {
    const raw = fs.readFileSync(path.join(root, rel));
    const normalized = normalizeContent(rel, raw);
    const h = crypto.createHash('sha256').update(normalized).digest('hex');
    fileHashes[rel] = h;
    overall.update(rel).update('\0').update(h).update('\n');
  }
  return { hash: overall.digest('hex'), files: fileHashes };
}

function readCurrentVersion(root) {
  const verPath = path.join(root, VERSION_FILES.version);
  if (fs.existsSync(verPath)) {
    return fs.readFileSync(verPath, 'utf8').trim();
  }
  const serverPath = path.join(root, VERSION_FILES.goServer);
  const content = fs.readFileSync(serverPath, 'utf8');
  const match = /const Version = "(\d+\.\d+\.\d+)"/.exec(content);
  if (!match) throw new Error('Cannot locate const Version in internal/server/server.go');
  return match[1];
}

function writeVersion(root, nextVersion) {
  fs.writeFileSync(path.join(root, VERSION_FILES.version), `${nextVersion}\n`, 'utf8');

  for (const rel of [VERSION_FILES.goServer, VERSION_FILES.fileshelfApi]) {
    const goPath = path.join(root, rel);
    if (fs.existsSync(goPath)) {
      const original = fs.readFileSync(goPath, 'utf8');
      const updated = original.replace(
        /const Version = "\d+\.\d+\.\d+"/,
        `const Version = "${nextVersion}"`,
      );
      if (updated !== original) fs.writeFileSync(goPath, updated, 'utf8');
    }
  }

  const webPkgPath = path.join(root, VERSION_FILES.webPkg);
  if (fs.existsSync(webPkgPath)) {
    const original = fs.readFileSync(webPkgPath, 'utf8');
    const updated = original.replace(
      /"version":\s*"\d+\.\d+\.\d+"/,
      `"version": "${nextVersion}"`,
    );
    if (updated !== original) fs.writeFileSync(webPkgPath, updated, 'utf8');
  }

  const iosYmlPath = path.join(root, VERSION_FILES.iosProjectYml);
  if (fs.existsSync(iosYmlPath)) {
    const original = fs.readFileSync(iosYmlPath, 'utf8');
    const updated = original.replace(
      /MARKETING_VERSION:\s*"\d+\.\d+\.\d+"/,
      `MARKETING_VERSION: "${nextVersion}"`,
    );
    if (updated !== original) fs.writeFileSync(iosYmlPath, updated, 'utf8');
  }

  const iosPbxPath = path.join(root, VERSION_FILES.iosPbxproj);
  if (fs.existsSync(iosPbxPath)) {
    const original = fs.readFileSync(iosPbxPath, 'utf8');
    const updated = original.replace(
      /MARKETING_VERSION = \d+\.\d+\.\d+;/g,
      `MARKETING_VERSION = ${nextVersion};`,
    );
    if (updated !== original) fs.writeFileSync(iosPbxPath, updated, 'utf8');
  }
}

export function runAutoBump(root = defaultRoot, options = {}) {
  const { check = false, init = false, force = false } = options;
  const current = readCurrentVersion(root);
  const snapshot = computeFunctionalSnapshot(root);
  const statePath = path.join(root, VERSION_FILES.state);

  if (check && !init && !fs.existsSync(statePath)) {
    return { action: 'missing-state', version: current, previous: current, changed: [] };
  }

  if (init || !fs.existsSync(statePath)) {
    writeVersion(root, current);
    fs.writeFileSync(
      statePath,
      `${JSON.stringify({ version: current, hash: snapshot.hash, files: snapshot.files }, null, 2)}\n`,
      'utf8',
    );
    return { action: 'initialized', version: current, previous: current, changed: [] };
  }

  const prev = JSON.parse(fs.readFileSync(statePath, 'utf8'));
  const changed = [];
  const allKeys = new Set([...Object.keys(prev.files ?? {}), ...Object.keys(snapshot.files)]);
  for (const key of [...allKeys].sort()) {
    if ((prev.files ?? {})[key] !== snapshot.files[key]) changed.push(key);
  }

  if (!force && prev.hash === snapshot.hash) {
    return { action: 'unchanged', version: current, previous: current, changed: [] };
  }

  const next = bumpVersion(current);
  if (check) {
    return { action: 'would-bump', version: next, previous: current, changed };
  }

  writeVersion(root, next);
  fs.writeFileSync(
    statePath,
    `${JSON.stringify({ version: next, hash: snapshot.hash, files: snapshot.files }, null, 2)}\n`,
    'utf8',
  );
  return { action: 'bumped', version: next, previous: current, changed };
}

if (process.argv[1] && path.resolve(process.argv[1]) === __filename) {
  const args = new Set(process.argv.slice(2));
  const result = runAutoBump(defaultRoot, {
    check: args.has('--check'),
    init: args.has('--init'),
    force: args.has('--force'),
  });
  if (result.action === 'initialized') {
    console.log(`[version] Baseline recorded at v${result.version}`);
  } else if (result.action === 'missing-state') {
    console.error(
      `[version] Missing state file ${VERSION_FILES.state}; run with --init to initialize baseline.`,
    );
    process.exitCode = 1;
  } else if (result.action === 'unchanged') {
    console.log(`[version] No functional changes; staying at v${result.version}`);
  } else if (result.action === 'would-bump') {
    console.log(
      `[version] Functional changes detected (${result.changed.join(', ')}); would bump v${result.previous} -> v${result.version}`,
    );
    process.exitCode = 1;
  } else {
    console.log(
      `[version] Bumped v${result.previous} -> v${result.version} (${result.changed.length} functional file(s) changed)`,
    );
    for (const file of result.changed.slice(0, 10)) {
      console.log(`  - ${file}`);
    }
    if (result.changed.length > 10) {
      console.log(`  ... and ${result.changed.length - 10} more`);
    }
  }
}
