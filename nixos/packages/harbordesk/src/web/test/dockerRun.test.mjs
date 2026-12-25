import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import assert from 'node:assert/strict';
import { test } from 'node:test';
import ts from 'typescript';
import { parse } from 'yaml';

const source = await readFile(
  new URL('../src/dockerRun.ts', import.meta.url),
  'utf8',
);
const compiled = ts.transpileModule(source, {
  compilerOptions: {
    target: ts.ScriptTarget.ES2022,
    module: ts.ModuleKind.CommonJS,
    esModuleInterop: true,
  },
}).outputText;
const module = { exports: {} };
new Function('require', 'module', 'exports', compiled)(
  createRequire(import.meta.url),
  module,
  module.exports,
);
const { dockerRunToCompose } = module.exports;

test('converter preserves multiple ports, mounts and quoted command arguments', () => {
  const result = dockerRunToCompose(
    "docker run --name app -p 8080:80 -p 9090:90 -v /data:/data -e 'TITLE=hello world' nginx:alpine sh -c 'echo hello world'",
  );
  const compose = parse(result.yaml);
  const service = Object.values(compose.services)[0];
  assert.equal(service.image, 'nginx:alpine');
  assert.equal(service.ports.length, 2);
  assert.deepEqual(service.command, ['sh', '-c', 'echo hello world']);
  assert.match(result.yaml, /hello world/);
  assert.match(result.yaml, /\/data/);
});
test('converter rejects incomplete quoting and shell expansion', () => {
  assert.throws(
    () => dockerRunToCompose("docker run -e 'broken nginx"),
    /引号/,
  );
  assert.throws(
    () => dockerRunToCompose('docker run -v $(pwd):/data nginx'),
    /命令替换/,
  );
  assert.throws(
    () => dockerRunToCompose('docker run nginx; docker ps'),
    /连接符/,
  );
});
