import fs from 'node:fs';
import assert from 'node:assert/strict';
import { config, remote } from './vm.mjs';
const { cookie, url } = JSON.parse(fs.readFileSync('bin/e2e-session.json','utf8'));
const secrets = JSON.parse(fs.readFileSync('bin/e2e-secrets.json','utf8'));
const checks=[];
async function api(path,method='GET',body) {
  const r=await fetch(url+path,{method,headers:{Cookie:cookie,'Content-Type':'application/json'},...(body===undefined?{}:{body:JSON.stringify(body)})});
  const text=await r.text();assert.ok(r.ok,`${method} ${path}: ${r.status} ${text}`);return text?JSON.parse(text):null;
}
const mounts=(await api('/api/mounts')).mounts;
const local=mounts.find(m=>m.slug==='e2e-local'),smb=mounts.find(m=>m.slug==='e2e-smb');
const dir='transfer-'+Date.now();
await api('/api/files/mkdir','POST',{mountId:local.id,path:'',name:dir});
const {task}=await api('/api/files/copy','POST',{srcMountId:smb.id,paths:['ui-retry.txt'],dstMountId:local.id,dstPath:dir});
let complete=false;
for(let i=0;i<100;i++){
  const current=await api('/api/harbordesk/tasks/'+encodeURIComponent('task:'+task.id));
  assert.ok(!['error','canceled'].includes(current.status),current.output);
  if(current.status==='success'){complete=true;break;}
  await new Promise(resolve=>setTimeout(resolve,100));
}
assert.ok(complete);
assert.equal(remote(`stat -c %a '${config.root}/mounts/${dir}/ui-retry.txt'`).trim(),'644');
const copied=await fetch(url+`/api/files/raw?mountId=${local.id}&path=${dir}/ui-retry.txt`,{headers:{Cookie:cookie}}).then(r=>r.text());
assert.equal(copied,'SMB-real-retry-preserved');
checks.push({name:'Real SMB to local copy publishes matching bytes with POSIX mode 0644',status:'passed'});

const ssdRoot='/srv/data-ssd/harbordesk-e2e-'+config.runId+'/dav';
remote(`install -d -o harbordesk -g harbordesk -m 0750 '${ssdRoot}'`);
if(!mounts.some(m=>m.slug==='e2e-dav-ssd'))await api('/api/admin/mounts','POST',{name:'E2E DAV SSD',slug:'e2e-dav-ssd',kind:'local',path:ssdRoot});
const file='dav-'+Date.now()+'.txt';
const authorization='Basic '+Buffer.from(secrets.adminUser+':'+secrets.adminPass).toString('base64');
async function dav(path,method,body,headers={}){
  const r=await fetch(url+path,{method,headers:{Authorization:authorization,...headers},body});
  assert.ok(r.ok,`WebDAV ${method}: ${r.status}`);return r;
}
await dav('/dav/e2e-local/'+file,'PUT','first');
assert.equal(remote(`stat -c %a '${config.root}/mounts/${file}'`).trim(),'644');
remote(`chmod 0640 '${config.root}/mounts/${file}'`);
await dav('/dav/e2e-local/'+file,'PUT','replacement');
assert.equal(remote(`stat -c %a '${config.root}/mounts/${file}'`).trim(),'640');
await dav('/dav/e2e-local/'+file,'MOVE',undefined,{Destination:url+'/dav/e2e-dav-ssd/'+file});
const moved=await dav('/dav/e2e-dav-ssd/'+file,'GET');assert.equal(await moved.text(),'replacement');
assert.equal(remote(`stat -c %a '${ssdRoot}/${file}'`).trim(),'640');
assert.equal((await fetch(url+'/dav/e2e-local/'+file,{headers:{Authorization:authorization}})).status,404);
const devices=remote(`stat -c %d '${config.root}/mounts' '${ssdRoot}'`).trim().split('\n');
assert.notEqual(devices[0],devices[1]);
checks.push({name:'Real WebDAV PUT/overwrite preserves 0640 and cross-disk MOVE preserves bytes and mode',status:'passed',sourceDevice:devices[0],destinationDevice:devices[1]});
await dav('/dav/e2e-dav-ssd/'+file,'DELETE');
fs.writeFileSync('docs/validation/permissions-results.json',JSON.stringify({kind:'real-Linux-SMB-WebDAV',at:new Date().toISOString(),checks},null,2)+'\n');
for(const check of checks)console.log('PASS '+check.name);
