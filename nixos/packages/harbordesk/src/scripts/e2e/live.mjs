import fs from 'node:fs';
import assert from 'node:assert/strict';
import path from 'node:path';
import cp from 'node:child_process';
import { config, remote } from './vm.mjs';

const { cookie, url } = JSON.parse(fs.readFileSync('bin/e2e-session.json', 'utf8'));
const secrets = JSON.parse(fs.readFileSync(path.join('bin', 'e2e-secrets.json'), 'utf8'));
const evidence = [];
const testedVersion = await fetch(url + '/api/harbordesk/status').then(r => r.json()).then(s => s.version);
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
async function response(endpoint, init = {}) {
  return fetch(url + endpoint, { ...init, headers: { Cookie: cookie, ...(init.headers || {}) } });
}
async function api(endpoint, method = 'GET', body) {
  const result = await response(endpoint, { method, headers: { 'Content-Type': 'application/json' }, ...(body === undefined ? {} : { body: JSON.stringify(body) }) });
  const text = await result.text();
  if (!result.ok) throw new Error(`${endpoint}: HTTP ${result.status} ${text}`);
  return text ? JSON.parse(text) : null;
}
async function check(name, action) {
  const started = Date.now();
  try { await action(); evidence.push({ name, status: 'passed', durationMs: Date.now() - started }); console.log('PASS '+name); }
  catch (error) { evidence.push({ name, status: 'failed', error: String(error), durationMs: Date.now() - started }); throw error; }
  finally { fs.writeFileSync('docs/validation/live-results.json', JSON.stringify({ host: config.host, version: testedVersion, updatedAt: new Date().toISOString(), checks: evidence }, null, 2)+'\n'); }
}
async function task(task) {
  assert.ok(task?.id, 'task id missing');
  for (let attempt = 0; attempt < 180; attempt++) {
    const current = await api('/api/stackpier/tasks/'+task.id);
    if (current.status === 'success') return current;
    if (['error', 'canceled'].includes(current.status)) throw new Error(current.output || current.status);
    await pause(500);
  }
  throw new Error('Task timed out: '+task.id);
}
async function upload(mountId, filename, text) {
  const bytes = Buffer.from(text);
  const { session } = await api('/api/upload/init','POST',{ mountId, path: filename, totalSize: bytes.length, chunkSize: 1024 });
  for (let index=0; index<session.totalChunks; index++) {
    const r = await response(`/api/upload/chunk/${session.uploadId}/${index}`, { method:'PUT', body: bytes.subarray(index*1024,(index+1)*1024) });
    if (!r.ok) throw new Error('Chunk rejected: '+r.status);
  }
  await api('/api/upload/complete','POST',{uploadId:session.uploadId,mountId});
}
const prefix = 'hd-e2e-094';
let localMount, smbMount, container;
await check('SMB3 authenticated mount and real upload/read/rename/delete', async()=>{
  remote(`chown root:harbordesk '${config.root}/smb'; chmod 0750 '${config.root}/smb'`);
  const list = await api('/api/admin/mounts');
  localMount = list.mounts.find(m=>m.slug==='e2e-local') || (await api('/api/admin/mounts','POST',{name:'E2E Local',slug:'e2e-local',kind:'local',path:config.root+'/mounts'})).mount;
  smbMount = list.mounts.find(m=>m.slug==='e2e-smb') || (await api('/api/admin/mounts','POST',{name:'E2E SMB3',slug:'e2e-smb',kind:'smb',configSmb:{host:'127.0.0.1',port:1445,share:'e2e',username:secrets.smbUser,password:secrets.smbPass}})).mount;
  await upload(smbMount.id,'network.txt','SMB3-live-roundtrip');
  assert.equal(await response(`/api/files/raw?mountId=${smbMount.id}&path=network.txt`).then(r=>r.text()),'SMB3-live-roundtrip');
  await api('/api/files/rename','POST',{mountId:smbMount.id,path:'network.txt',newName:'renamed.txt'});
  const result = await api(`/api/files?mountId=${smbMount.id}`);
  assert.ok(result.items.some(item=>item.name==='renamed.txt'));
  await api('/api/files/delete','POST',{mountId:smbMount.id,paths:['renamed.txt'],permanent:true});
});
await check('Local upload mode, overwrite mode and trash restore',async()=>{
	const current=await api(`/api/files?mountId=${localMount.id}`);
	if(current.items.some(item=>item.name==='mode.txt')) await api('/api/files/delete','POST',{mountId:localMount.id,paths:['mode.txt'],permanent:true});
  await upload(localMount.id,'mode.txt','first');
  assert.equal(remote(`stat -c %a '${config.root}/mounts/mode.txt'`).trim(),'644');
  remote(`chmod 0640 '${config.root}/mounts/mode.txt'`);
  await upload(localMount.id,'mode.txt','replacement');
  assert.equal(remote(`stat -c %a '${config.root}/mounts/mode.txt'`).trim(),'640');
  await api('/api/files/delete','POST',{mountId:localMount.id,paths:['mode.txt']});
  const trash=await api('/api/trash');
  const item=trash.items.find(item=>item.originalPath==='mode.txt');assert.ok(item);
  await api(`/api/trash/${item.id}/restore`,'POST',{});
  assert.equal(await response(`/api/files/raw?mountId=${localMount.id}&path=mode.txt`).then(r=>r.text()),'replacement');
});
await check('Public share file policy and authenticated WebDAV read',async()=>{
  await upload(localMount.id,'active.html','<!doctype html><title>e2e</title>');
  const {share}=await api('/api/shares','POST',{mountId:localMount.id,path:'active.html',allowDownload:true,expireHours:1});
  const result=await fetch(url+`/api/public/shares/${share.token}/raw`);
  assert.match(result.headers.get('content-security-policy'),/sandbox/);
  assert.match(result.headers.get('content-disposition'),/^attachment/);
  const dav=await fetch(url+'/dav/e2e-local/mode.txt',{headers:{Authorization:'Basic '+Buffer.from(secrets.adminUser+':'+secrets.adminPass).toString('base64')}});
  assert.equal(dav.status,200);assert.equal(await dav.text(),'replacement');
});
await check('Docker network and volume create; Compose validate/start',async()=>{
  let state=await api('/api/stackpier/state?fresh=1');
  assert.equal(state.info.connected,true);
  for(const [kind,name] of [['network',prefix+'-net'],['volume',prefix+'-data']]) {
    const collection=kind==='network'?state.networks:state.volumes;
    if(!collection.some(item=>item.name===name)) await task(await api('/api/stackpier/resources/'+kind,'POST',{name}));
  }
  const compose=`services:\n  worker:\n    image: alpine:3.21\n    command: ["sh", "-c", "echo live-e2e; sleep 3600"]\n    volumes: ["data:/data"]\nvolumes:\n  data:\n    external: true\n    name: ${prefix}-data\nnetworks:\n  default:\n    external: true\n    name: ${prefix}-net\n`;
  if(!state.stacks.some(item=>item.name===prefix)) await api('/api/stackpier/stacks','POST',{name:prefix,compose,env:'',description:'Disposable Linux end-to-end validation'});
  await task(await api(`/api/stackpier/stacks/${prefix}/validate`,'POST',{}));
  await task(await api(`/api/stackpier/stacks/${prefix}/start`,'POST',{}));
  state=await api('/api/stackpier/state?fresh=1');container=state.containers.find(item=>item.stack===prefix);assert.ok(container);assert.equal(container.state,'running');
});
await check('Real container logs and exec',async()=>{
  const logs=await api(`/api/stackpier/containers/${container.id}/logs`);assert.match(logs.output,/live-e2e/);
  await task(await api(`/api/stackpier/containers/${container.id}/exec`,'POST',{command:"/bin/sh -c 'printf volume-preserved > /data/probe.txt'"}));
});
await check('WebSocket console executes inside the real container',async()=>{
  const result=cp.spawnSync('go',['run','./scripts/e2e/console'],{encoding:'utf8',windowsHide:true,env:{...process.env,HDE2E_URL:url,HDE2E_COOKIE:cookie,HDE2E_CONTAINER:container.id}});
  assert.equal(result.status,0,result.stderr);
  assert.match(result.stdout,/console and resize verified/);
});
await check('Real volume backup, removal, restore and byte verification',async()=>{
  await task(await api(`/api/stackpier/stacks/${prefix}/stop`,'POST',{confirm:prefix}));
  await task(await api('/api/stackpier/backups','POST',{volume:prefix+'-data'}));
  const state=await api('/api/stackpier/state?fresh=1');
  const backup=state.backups.find(item=>item.kind==='volume'&&item.volume===prefix+'-data');assert.ok(backup);
  await task(await api(`/api/stackpier/stacks/${prefix}/deactivate`,'POST',{confirm:prefix}));
  await task(await api('/api/stackpier/resources/volume/remove','POST',{name:prefix+'-data',confirm:prefix+'-data'}));
  await task(await api(`/api/stackpier/backups/${backup.id}/restore`,'POST',{confirm:'RESTORE'}));
  const value=remote(`docker run --rm --network none -v '${prefix}-data:/data:ro' alpine:3.21 cat /data/probe.txt`);
  assert.equal(value,'volume-preserved');
});
console.log(`Completed ${evidence.length} real-service checks.`);
