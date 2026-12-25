import {test} from 'node:test';
import assert from 'node:assert/strict';
import {buildSync} from 'esbuild';
const {outputFiles}=buildSync({entryPoints:[new URL('../src/lib/workbench.ts',import.meta.url).pathname.replace(/^\/([A-Z]:)/i,'$1')],bundle:true,write:false,format:'cjs',platform:'node'});
const module={exports:{}};
new Function('module','exports',outputFiles[0].text)(module,module.exports);
const {workbenchRestartURL}=module.exports;
test('native HTTP restart URL switches ports, preserving the host, path and IPv6 syntax',()=>{
  const config={httpPort:8091,runningPort:8090};
  assert.equal(workbenchRestartURL(config,'http://nas.local:8090/?tab=settings'),'http://nas.local:8091/?tab=settings');
  assert.equal(workbenchRestartURL(config,'http://[::1]:8090/'),'http://[::1]:8091/');
});
test('forwarded HTTPS and external mapped ports keep their original entry',()=>{
  const config={httpPort:8091,runningPort:8090};
  for(const url of ['https://nas.example.com/','http://127.0.0.1:18090/']) assert.equal(workbenchRestartURL(config,url),url);
});
