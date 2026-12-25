import fs from 'node:fs';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { buildSync } from '../../web/node_modules/esbuild/lib/main.js';
import { remote } from './vm.mjs';

const { cookie, url } = JSON.parse(fs.readFileSync('bin/e2e-session.json', 'utf8'));
const { outputFiles } = buildSync({ entryPoints:['web/src/liveAdapter.ts'], bundle:true, write:false, format:'cjs', platform:'node' });
const module = { exports:{} };
new Function('require','module','exports',outputFiles[0].text)(createRequire(import.meta.url),module,module.exports);
const nativeFetch = globalThis.fetch;
globalThis.window = Object.assign(new EventTarget(), { location:{origin:url} });
let pending = [];
globalThis.fetch = async (endpoint, init={}) => {
  const response = await nativeFetch(url+endpoint,{...init,headers:{...init.headers,Cookie:cookie}});
  if (init.method==='POST' && endpoint.startsWith('/api/docker/') && response.ok) {
    const body = await response.clone().json();
    if (body.id) pending.push(body.id);
  }
  return response;
};
async function api(path) {const r=await nativeFetch(url+path,{headers:{Cookie:cookie}});assert.ok(r.ok);return r.json();}
async function action(type, payload) {
  pending=[];
  await module.exports.runLiveAction(type,payload);
  for(const id of pending) {
    let complete=false;
    for(let i=0;i<100;i++) {
      const task=await api('/api/docker/tasks/'+id);
      assert.ok(!['error','canceled'].includes(task.status),task.output);
      if(task.status==='success'){complete=true;break;}
      await new Promise(resolve=>setTimeout(resolve,200));
    }
    assert.ok(complete,'task timed out');
  }
}
const results=[];
for(const kind of ['volume','network']) {
  const name='hd-e2e-094-adapter-'+kind;
  await action(kind+'.create',{name});
  const state=await api('/api/docker/state?fresh=1');
  assert.ok(state[kind+'s'].some(item=>item.name===name));
  await action(kind+'.remove',{name});
  const after=await api('/api/docker/state?fresh=1');
  assert.ok(!after[kind+'s'].some(item=>item.name===name));
  results.push({name:`Frontend adapter creates and removes real Docker ${kind}`,status:'passed'});
}
remote('docker image tag alpine:3.21 hd-e2e-094-adapter-image:latest');
const state=await api('/api/docker/state?fresh=1');
const image=state.images.find(item=>item.repository==='hd-e2e-094-adapter-image');
assert.ok(image);
await action('image.remove',{id:image.id,repository:image.repository,tag:image.tag});
assert.ok(!(await api('/api/docker/state?fresh=1')).images.some(item=>item.repository===image.repository));
results.push({name:'Frontend adapter removes a real disposable image tag with confirmation',status:'passed'});
fs.writeFileSync('docs/validation/frontend-protocol-results.json',JSON.stringify({kind:'actual-frontend-adapter-against-NixOS-Docker',at:new Date().toISOString(),results},null,2)+'\n');
for(const item of results) console.log('PASS '+item.name);
