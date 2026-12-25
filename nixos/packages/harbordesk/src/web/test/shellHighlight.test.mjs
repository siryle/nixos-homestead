import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import assert from 'node:assert/strict';
import { test } from 'node:test';
import ts from 'typescript';

const source = await readFile(
  new URL('../src/shellHighlight.ts', import.meta.url),
  'utf8',
);
const compiled = ts.transpileModule(source, {
  compilerOptions: {
    target: ts.ScriptTarget.ES2022,
    module: ts.ModuleKind.CommonJS,
  },
}).outputText;

const mod = { exports: {} };
const require = createRequire(import.meta.url);
new Function('exports', 'require', 'module', compiled)(mod.exports, require, mod);

const {
  findShellPromptEnd,
  isShellFileName,
  tokenizeShellLine,
  initialShellState,
  nextShellToken,
} = mod.exports;

const pairs = (line) =>
  tokenizeShellLine(line).map((t) => [line.slice(t.start, t.end), t.kind]);

test('isShellFileName detects shell extensions and shebangs', () => {
  assert.equal(isShellFileName('backup.sh'), true);
  assert.equal(isShellFileName('init.bash'), true);
  assert.equal(isShellFileName('.env'), true);
  assert.equal(isShellFileName('script', '#!/usr/bin/env bash\necho hi'), true);
  assert.equal(isShellFileName('compose.yaml', 'services:\n  app:'), false);
  assert.equal(isShellFileName('data.json', '{}'), false);
});

test('tokenizeShellLine highlights user script statements cleanly', () => {
  assert.deepEqual(pairs('#!/usr/bin/env bash'), [
    ['#!/usr/bin/env bash', 'shebang'],
  ]);
  assert.deepEqual(pairs('set -euo pipefail'), [
    ['set', 'command'],
    ['-euo', 'flag'],
  ]);
  assert.deepEqual(pairs('echo "Hello $USER!" # greet'), [
    ['echo', 'command'],
    ['"Hello ', 'string'],
    ['$USER', 'variable'],
    ['!"', 'string'],
    ['# greet', 'comment'],
  ]);
  assert.deepEqual(pairs('FOO=123 docker ps -a | grep nginx'), [
    ['FOO', 'def'],
    ['=', 'operator'],
    ['123', 'number'],
    ['docker', 'command'],
    ['-a', 'flag'],
    ['|', 'operator'],
    ['grep', 'command'],
  ]);
  assert.deepEqual(pairs('sudo docker ps -a'), [
    ['sudo', 'command'],
    ['docker', 'command'],
    ['-a', 'flag'],
  ]);
});

test('findShellPromptEnd recognizes interactive prompts without matching output', () => {
  const nixPrompt = '[harbordesk@homelab-vm-validation:~]$ ';
  assert.equal(findShellPromptEnd(nixPrompt + 'docker ps -a'), nixPrompt.length);

  const debPrompt = 'root@nas:/opt/stacks# ';
  assert.equal(findShellPromptEnd(debPrompt + 'ls -la'), debPrompt.length);

  const demoPrompt = 'harbordesk-demo$ ';
  assert.equal(findShellPromptEnd(demoPrompt + 'uname -a'), demoPrompt.length);

  assert.equal(findShellPromptEnd('total 42'), -1);
  assert.equal(findShellPromptEnd('drwxr-xr-x 2 root root 4096 app'), -1);
});

test('heredoc state preserves body highlighting across lines', () => {
  const state = initialShellState();
  const scan = (line) => {
    let pos = 0;
    const out = [];
    while (pos < line.length) {
      const { end, kind } = nextShellToken(line, pos, state);
      if (kind) out.push([line.slice(pos, end), kind]);
      pos = end > pos ? end : pos + 1;
    }
    return out;
  };
  assert.equal(scan('cat <<EOF').some(([txt, kind]) => txt === '<<' && kind === 'operator'), true);
  assert.deepEqual(scan('hello $NAME'), [
    ['hello ', 'string'],
    ['$NAME', 'variable'],
  ]);
  assert.deepEqual(scan('EOF'), [['EOF', 'operator']]);
  assert.equal(state.heredoc, null);
});
