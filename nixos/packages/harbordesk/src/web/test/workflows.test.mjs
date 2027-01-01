import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { buildSync } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';

const require = createRequire(import.meta.url);
let dom, root, createRoot;
const cache = new Map();
function component(name) {
  if (cache.has(name)) return cache.get(name);
  const { outputFiles } = buildSync({
    entryPoints: [
      new URL(
        `../src/components/${name === 'BackupsPanel' ? 'MaintenancePanels' : name === 'TaskDialog' ? 'TaskCenter' : name}.tsx`,
        import.meta.url,
      ).pathname.replace(/^\/([A-Z]:)/i, '$1'),
    ],
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react/jsx-runtime'],
    loader: { '.css': 'empty' },
    jsx: 'automatic',
    logLevel: 'silent',
  });
  const module = { exports: {} };
  new Function('require', 'module', 'exports', outputFiles[0].text)(
    require,
    module,
    module.exports,
  );
  const exportName = name.includes('/') ? name.split('/').pop() : name;
  cache.set(name, module.exports[exportName]);
  return module.exports[exportName];
}
beforeEach(async () => {
  dom = new JSDOM(
    '<!doctype html><html><body><div id="root"></div></body></html>',
    { url: 'http://nas.test', pretendToBeVisual: true },
  );
  for (const key of [
    'window',
    'Window',
    'document',
    'HTMLElement',
    'Element',
    'Node',
    'Event',
    'MouseEvent',
    'KeyboardEvent',
    'CustomEvent',
    'MutationObserver',
  ])
    globalThis[key] = dom.window[key];
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  window.matchMedia = () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  });
  globalThis.fetch = async () =>
    new Response('{}', { headers: { 'Content-Type': 'application/json' } });
  ({ createRoot } = await import('react-dom/client'));
  root = createRoot(document.getElementById('root'));
});
afterEach(async () => {
  await act(async () => root.unmount());
  dom.window.close();
});
async function render(name, props) {
  const Component = component(name);
  await act(async () => root.render(React.createElement(Component, props)));
}
async function click(text) {
  const button = [...document.querySelectorAll('button')].find(
    (b) => b.textContent.trim() === text,
  );
  assert.ok(button, `Missing button: ${text}`);
  await act(async () =>
    button.dispatchEvent(new MouseEvent('click', { bubbles: true })),
  );
}
test('维护窗口保存会保留另一个页面刚更新的连接计划', async () => {
  let plan={Paused:false,Links:[],Checks:null,Archives:null}
  const writes=[]
  globalThis.fetch=async (_,init)=>{
    const p=JSON.parse(init.body)
    if(p.Action==='operations')return Response.json({plan,mounts:[],jobs:null,usb:[]})
    assert.equal(p.Action,'plan')
    writes.push(p.Plan);plan=p.Plan;return Response.json(true)
  }
  await render('OpsPanel',{view:'schedule'})
  plan={...plan,Links:[{Name:'test',Host:'localhost',Port:80,Mode:'http'}]}
  const pause=[...document.querySelectorAll('label')].find(l=>l.textContent.includes('暂停自动维护'))
  await act(async()=>pause.querySelector('input').click())
  await click('保存计划')
  assert.equal(writes.length,1)
  assert.equal(writes[0].Paused,true)
  assert.equal(writes[0].Links[0].Name,'test')
})
test('隔离还原修改目标后要求重新核对，提交携带预览摘要',async(t)=>{
  const old=globalThis.confirm
  globalThis.confirm=()=>true
  t.after(()=>{globalThis.confirm=old})
  let restore
  globalThis.fetch=async (_,init)=>{
    const p=JSON.parse(init.body)
    if(p.Action==='operations')return Response.json({plan:{},mounts:[{id:1,name:'数据盘'}]})
    if(p.Action==='restorePlan')return Response.json({Confirmation:'test-digest',Name:'demo',Bytes:123,Services:['service-A'],Warnings:['检查网络']})
    if(p.Action==='appRestore'){restore=p;return Response.json(true)}
    throw Error('unexpected action')
  }
  await render('OpsPanel',{view:'restore',id:'archive'})
  const select=document.querySelector('select[aria-label="本地存储"]')
  await act(async()=>{select.value='1';select.dispatchEvent(new Event('change',{bubbles:true}))})
  const input=document.querySelector('input[placeholder="卷内相对目录"]')
  const setPath=value=>act(async()=>{
    Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype,'value').set.call(input,value)
    input.dispatchEvent(new Event('input',{bubbles:true}))
  })
  const button=()=>[...document.querySelectorAll('button')].find(b=>b.textContent.trim()==='校验并解包')
  await setPath('stage')
  assert.equal(button().disabled,true)
  await click('检查恢复方案')
  assert.match(document.body.textContent,/service-A/)
  assert.equal(button().disabled,false)
  await setPath('other')
  assert.equal(button().disabled,true)
  await click('检查恢复方案')
  await click('校验并解包')
  assert.equal(restore.Query,'test-digest')
  assert.equal(restore.Path,'other')
  assert.equal(restore.Format,'none')
  assert.equal(restore.Job,'archive')
  assert.equal(button().disabled,true)
})
test('巡检计划在未建立基准时拒绝加入目录',async()=>{
  globalThis.fetch=async (_,init)=>{
    const p=JSON.parse(init.body)
    if(p.Action==='operations')return Response.json({plan:{},mounts:[{id:1,name:'文件'}],jobs:null,usb:[]})
    assert.equal(p.Action,'manifest')
    return Response.json({})
  }
  await render('OpsPanel',{})
  const select=document.querySelector('select[aria-label="本地存储"]')
  await act(async()=>{select.value='1';select.dispatchEvent(new Event('change',{bubbles:true}))})
  await click('加入每日巡检')
  assert.match(document.body.textContent,/请先建立基准/)
})
const noop = () => {};
const managementConfig = {httpPort:8090,runningPort:8090,restartRequired:false,instanceId:'instance-before'};

test('published TCP container ports open in new tabs using the binding or Docker host', async () => {
  const mapping = (hostPort,containerPort,hostIp='',protocol='tcp')=>({hostPort,containerPort,hostIp,protocol,localOnly:false});
  await render('LiveContainersPanel', {
    hostIp:'192.168.1.10',onAction:async()=>{},onExpose:noop,
    containers:[{id:'web',name:'web',state:'running',ports:'',image:'nginx',stack:'web',status:'Up',cpu:null,memory:null,
      portMappings:[mapping('8080','80'),mapping('8443','443','10.0.0.2'),mapping('9000','9000','2001:db8::1'),mapping('9090','80','0.0.0.0'),mapping('9091','80','::'),mapping('5353','53','','udp')]}],
  });
  const links=[...document.querySelectorAll('td a')];
  assert.deepEqual(links.map(a=>a.href),['http://192.168.1.10:8080/','https://10.0.0.2:8443/','http://[2001:db8::1]:9000/','http://192.168.1.10:9090/','http://192.168.1.10:9091/']);
  for (const a of links) {
    assert.equal(a.target,'_blank');
    assert.equal(a.rel,'noopener noreferrer');
    assert.match(a.getAttribute('aria-label'),/新标签页/);
  }
  assert.match(document.body.textContent,/5353 → 53\/udp/);
});

test('container port shortcuts keep unsupported or unreachable mappings as text', async () => {
  const base={name:'app',state:'running',ports:'',portMappings:[]};
  const port={hostPort:'8080',containerPort:'80',protocol:'tcp',localOnly:false};
  for (const [overrides,hostIp,reason] of [
    [{},'','尚未配置宿主机 IP'],
    [{localOnly:true},'192.168.1.10','仅绑定宿主机回环地址'],
    [{hostIp:'127.0.0.1'},'192.168.1.10','仅绑定宿主机回环地址'],
    [{hostIp:'::1'},'192.168.1.10','仅绑定宿主机回环地址'],
    [{ambiguous:true},'192.168.1.10','绑定了多个地址'],
    [{hostPort:'8080-8082'},'192.168.1.10','端口范围'],
    [{hostPort:'0'},'192.168.1.10','无有效发布端口'],
    [{hostPort:'65536'},'192.168.1.10','无有效发布端口'],
    [{protocol:'udp'},'192.168.1.10','不支持浏览器访问'],
    [{hostIp:'user@example.test/path'},'192.168.1.10','宿主机地址无效'],
  ]) {
    await render('ContainerPortMappings',{container:{...base,portMappings:[{...port,...overrides}]},hostIp});
    assert.equal(document.querySelector('a'),null);
    assert.equal(document.querySelector('#root span').title,reason);
  }
  await render('ContainerPortMappings',{container:{...base,state:'exited',portMappings:[port]},hostIp:'192.168.1.10'});
  assert.equal(document.querySelector('a'),null);
  assert.equal(document.querySelector('#root span').title,'容器未运行');
  await render('ContainerPortMappings',{container:{...base,ports:'5432/tcp'}});
  assert.equal(document.querySelector('#root').textContent,'5432/tcp');
  assert.equal(document.querySelector('a'),null);
});

test('Docker host port links are available in both the container tab and stack overview', async () => {
  await render('StacksView', {
    live:true, workspace:{...workspace,hostIp:'192.168.1.10'},stacks:[stack],
    containers:[{id:'web',name:'web',image:'nginx',stack:stack.name,state:'running',status:'Up',ports:'',cpu:null,memory:null,portMappings:[{hostPort:'8080',containerPort:'80',protocol:'tcp',localOnly:false}]}],
    images:[],volumes:[],networks:[],unusedVols:[],onAction:async()=>{},onClearInitialEditor:noop,onToast:noop,
  });
  await click('容器');
  assert.equal(document.querySelector('table[aria-label="容器列表"] a').href,'http://192.168.1.10:8080/');
  await click('应用栈');
  await act(async()=>document.querySelector('button[aria-label="查看与编辑配置 app"]').click());
  assert.equal(document.querySelector('[role="dialog"] table[aria-label="容器列表"] a').href,'http://192.168.1.10:8080/');
});

test('a rejected lazy module shows recovery instead of blanking the application', async () => {
  const Boundary = component('AppErrorBoundary');
  const Broken = React.lazy(() => Promise.reject(new Error('missing chunk after update')));
  const log = console.error;
  console.error = () => {};
  try {
    await act(async()=>root.render(React.createElement(Boundary,null,React.createElement(React.Suspense,{fallback:'loading'},React.createElement(Broken)))));
    assert.match(document.querySelector('[role="alert"]').textContent,/页面加载失败/);
    assert.ok([...document.querySelectorAll('button')].some(b=>b.textContent==='刷新页面'));
  } finally { console.error = log; }
});

test('DXF preview redraws its entities after a viewport resize', async (t) => {
  let width = 800, resize, draws = 0;
  t.after(()=>{delete globalThis.ResizeObserver;});
  globalThis.ResizeObserver = class {constructor(callback){resize=callback;}observe(){}disconnect(){}};
  Object.defineProperty(HTMLElement.prototype,'clientWidth',{configurable:true,get(){return width;}});
  Object.defineProperty(HTMLElement.prototype,'clientHeight',{configurable:true,get(){return 520;}});
  const context = new Proxy({}, { get: (_, key) => key === 'fillRect' ? ()=>draws++ : ()=>{} });
  window.HTMLCanvasElement.prototype.getContext = ()=>context;
  globalThis.fetch = async()=>new Response(['0','SECTION','2','ENTITIES','0','CIRCLE','10','50','20','50','40','20','0','ENDSEC','0','EOF'].join('\n'));
  await render('DxfPreview',{url:'/probe.dxf',name:'probe.dxf'});
  const before = draws;
  assert.ok(before>0);
  width = 650;
  await act(async()=>resize());
  assert.ok(draws>before,'resizing must redraw rather than only clear the canvas');
  assert.equal(document.querySelector('canvas').width,650);
});

test('remote file deletion discloses permanent removal and requires confirmation', async () => {
  const calls = [];
  await render('FileContextModal', {
    item: { id:'2::remote.txt', mount:'2', name:'remote.txt', relPath:'remote.txt', kind:'text', perm:'RW' },
    permanentDelete: true, onClose: noop, onTransfer: noop, onShare: noop,
    onAction: async (...args) => calls.push(args),
  });
  await click('永久删除');
  assert.match(document.body.textContent,/无法从工作台还原/);
  assert.equal(calls.length,0);
  const form = document.querySelector('form');
  await act(async()=>form.dispatchEvent(new Event('submit',{bubbles:true,cancelable:true})));
  assert.deepEqual(calls,[['file.trash',{ids:['2::remote.txt'],permanentIds:['2::remote.txt']}]]);
});

test('upload waits for conflict choices and measures bytes until publication', async () => {
  const decisions = [];
  let started = 0;
  let finish;
  globalThis.fetch = async (url, init = {}) => {
    if (url === '/api/upload/init') return Response.json({ session: { uploadId: String(++started), totalChunks: 1 }, uploadedChunks: [] });
    if (url === '/api/upload/complete') {
      const { conflict, uploadId } = JSON.parse(init.body);
      if (!conflict) return Response.json({ error: 'conflict' }, { status: 409 });
      decisions.push(conflict);
      if (uploadId === '2') await new Promise(resolve => { finish = resolve; });
    }
    return Response.json({});
  };
  await render('FileActionModal', {
    mode: 'upload', files: [], mounts: [{ id: '1', name: 'NAS', type: 'local', access: 'rw' }], mountId: '1', folder: '',
    initialFiles: [new File(['a'], 'a.txt'), new File(['123456789'], 'b.txt')], onClose: noop, onDone: noop,
  });
  await click('开始上传（2）');
  assert.match(document.body.textContent, /等待处理同名文件10%/);
  await act(async () => document.querySelector('[aria-label="同名文件处理"] input').click());
  await click('自动重命名');
  assert.deepEqual(decisions, ['rename', 'rename']);
  assert.match(document.body.textContent, /正在合并并保存…99%/);
  await act(async () => finish());
  assert.match(document.body.textContent, /上传完成100%/);
});

test('failed upload publication retries retained chunks without reuploading completed files', async () => {
  const calls = [];
  let completions = 0;
  globalThis.fetch = async (url, init = {}) => {
    calls.push([url, init.method, init.body]);
    if (url === '/api/upload/init') return Response.json({ session: { uploadId: `session-${calls.filter(c => c[0] === url).length}`, totalChunks: 1 }, uploadedChunks: [] });
    if (url === '/api/upload/complete' && ++completions === 2) return Response.json({ error: 'SMB unavailable' }, { status: 502 });
    return Response.json({});
  };
  let done = 0;
  await render('FileActionModal', {
    mode: 'upload', files: [], mounts: [{ id: '1', name: 'SMB', type: 'smb', access: 'rw' }], mountId: '1', folder: '',
    initialFiles: [new File(['first'], 'first.txt'), new File(['second'], 'second.txt')], onClose: noop, onDone: () => done++,
  });
  await click('开始上传（2）');
  assert.match(document.querySelector('[role="alert"]').textContent, /SMB unavailable/);
  assert.equal(calls.filter(c => c[1] === 'DELETE').length, 0);
  assert.equal(done, 1, 'successful files must refresh even if a later file fails');
  await click('开始上传（1）');
  assert.equal(calls.filter(c => c[0] === '/api/upload/init').length, 2);
  assert.equal(calls.filter(c => c[1] === 'PUT').length, 2);
  assert.deepEqual(calls.filter(c => c[0] === '/api/upload/complete').map(c => JSON.parse(c[2]).uploadId), ['session-1', 'session-2', 'session-2']);
  assert.equal(done, 2);
});

test('TaskDialog clears the previous task and ignores its delayed events when the task changes', async (t) => {
  const previous = globalThis.EventSource;
  t.after(()=>{globalThis.EventSource=previous;});
  const sources = [];
  globalThis.EventSource = class {
    constructor(){sources.push(this);}
    addEventListener(_,fn){this.receive=fn;}
    close(){}
  };
  const props = {taskId:'files:old',onClose:noop};
  await render('TaskDialog',props);
  await act(async()=>sources[0].receive({data:JSON.stringify({id:'files:old',title:'old task',status:'success',output:'old private output'})}));
  assert.match(document.body.textContent,/old private output/);
  await render('TaskDialog',{...props,taskId:'files:new'});
  assert.doesNotMatch(document.body.textContent,/old task|old private output|操作已完成/);
  assert.match(document.body.textContent,/正在连接任务输出/);
  await act(async()=>sources[0].receive({data:JSON.stringify({id:'files:old',title:'late task',status:'error',output:'late old output'})}));
  assert.doesNotMatch(document.body.textContent,/late old output/);
  await act(async()=>sources[1].receive({data:JSON.stringify({id:'files:new',title:'new task',status:'running',output:'new output'})}));
  assert.match(document.body.textContent,/new output/);
});

test('closing a failed upload cleans up its retained server session', async () => {
  const deleted = [];
  globalThis.fetch = async (url, init = {}) => {
    if (init.method === 'DELETE') deleted.push(url);
    if (url === '/api/upload/init') return Response.json({ session: { uploadId: 'retained', totalChunks: 1 }, uploadedChunks: [] });
    if (url === '/api/upload/complete') return Response.json({ error: 'SMB unavailable' }, { status: 502 });
    return Response.json({});
  };
  await render('FileActionModal', {
    mode: 'upload', files: [], mounts: [{ id: '1', name: 'SMB', type: 'smb', access: 'rw' }], mountId: '1', folder: '',
    initialFiles: [new File(['bytes'], 'retry.txt')], onClose: noop, onDone: noop,
  });
  await click('开始上传（1）');
  assert.deepEqual(deleted, []);
  await act(async () => root.render(null));
  assert.deepEqual(deleted, ['/api/upload/retained']);
});
const stack = {
  name: 'app',
  status: 'running',
  services: '2/2',
  cpu: '1%',
  mem: '64 MB',
  port: 8080,
  desc: '',
  tint: '#2563eb',
  composeYaml: '',
  envText: '',
};
const workspace = {
  info: {
    name: 'nas',
    connected: true,
    version: '27',
    os: 'Debian',
    arch: 'amd64',
    cpus: 4,
    totalMemory: 1024,
  },
  backups: [],
  events: [],
  updates: { checkedAt: null, updates: {}, errors: {} },
};

test('live stack overview and Docker CLI tabs are reachable', async () => {
  await render('StacksView', {
    live: true,
    workspace,
    stacks: [stack],
    containers: [{ id: 'a', state: 'running' }, { id: 'b', state: 'exited' }],
    images: [],
    volumes: [],
    networks: [],
    unusedVols: [],
    onAction: async () => {},
    onClearInitialEditor: noop,
    onToast: noop,
  });
  const buttons = [...document.querySelectorAll('button')].map((b) => b.textContent.trim());
  assert.ok(!buttons.includes('概览'));
  assert.equal(buttons[buttons.indexOf('更新') + 1], '镜像仓库');
  assert.equal(buttons[buttons.indexOf('镜像仓库') + 1], '镜像维护');
  assert.equal(buttons[buttons.indexOf('镜像维护') + 1], '栈备份');
  assert.equal(buttons[buttons.indexOf('栈备份') + 1], 'Docker CLI');
  await click('Docker CLI');
  assert.ok(document.querySelector('input[aria-label="Docker 命令"]'));
});

test('stack list and card views restore the last choice after tab changes and remounts', async () => {
  const props = {
    live: true, workspace, stacks: [stack], containers: [], images: [], volumes: [], networks: [], unusedVols: [],
    onAction: async () => {}, onClearInitialEditor: noop, onToast: noop,
  };
  const remount = async () => {
    await act(async () => root.unmount());
    root = createRoot(document.getElementById('root'));
    await render('StacksView', props);
  };
  await render('StacksView', props);
  assert.ok(document.querySelector('table[aria-label="应用栈列表"]'));
  await act(async () => document.querySelector('button[aria-label="卡片"]').click());
  await click('Docker CLI');
  await click('应用栈');
  assert.equal(document.querySelector('button[aria-label="卡片"]').getAttribute('aria-pressed'), 'true');
  assert.equal(document.querySelector('table[aria-label="应用栈列表"]'), null);
  await remount();
  assert.equal(document.querySelector('button[aria-label="卡片"]').getAttribute('aria-pressed'), 'true');
  assert.equal(document.querySelector('table[aria-label="应用栈列表"]'), null);
  assert.match(document.body.textContent, /app/);
  await act(async () => document.querySelector('button[aria-label="列表"]').click());
  await remount();
  assert.equal(document.querySelector('button[aria-label="列表"]').getAttribute('aria-pressed'), 'true');
  assert.ok(document.querySelector('table[aria-label="应用栈列表"]'));
});

test('invalid or blocked stack view storage keeps the default and switching functional', async () => {
  const props = {
    live: true, workspace, stacks: [stack], containers: [], images: [], volumes: [], networks: [], unusedVols: [],
    onAction: async () => {}, onClearInitialEditor: noop, onToast: noop,
  };
  window.localStorage.setItem('harbordesk-stack-view-mode', 'invalid');
  await render('StacksView', props);
  assert.ok(document.querySelector('table[aria-label="应用栈列表"]'));
  await act(async () => root.unmount());
  root = createRoot(document.getElementById('root'));
  Object.defineProperty(window, 'localStorage', { configurable: true, get() { throw new Error('storage unavailable'); } });
  await render('StacksView', props);
  assert.ok(document.querySelector('table[aria-label="应用栈列表"]'));
  await act(async () => document.querySelector('button[aria-label="卡片"]').click());
  assert.equal(document.querySelector('button[aria-label="卡片"]').getAttribute('aria-pressed'), 'true');
  assert.equal(document.querySelector('table[aria-label="应用栈列表"]'), null);
});

test('Settings runtime status keeps Docker collection errors visible and unknown metrics blank', async () => {
  await render('SettingsView', {
    live: true, isAdmin: true, currentUser: { id: 1, username: 'admin', role: 'admin' },
    status: { hostname:'nas', os:'linux', arch:'amd64', goVersion:'go1.27.5', dataDir:'/var/lib/harbordesk', stacksDir:'/opt/stacks', database:'/var/lib/harbordesk/harbordesk.db', webHost:'127.0.0.1', webPort:'8090', services:{} },
    theme:'light', stacks:[], mounts:[], registries:[],
    workspace: { ...workspace, info: { connected: false, error: 'Docker API GET /info: permission denied' } },
    containers: [],
    automation: { hostLabel:'nas', backupSchedule:'off', updateCheckSchedule:'off', autoUpdateSchedule:'off', blacklist:[] },
    onThemeChange:noop, onRefreshStatus:noop, onAction:async()=>{}, onToast:noop,
  });
  await click('常规与状态');
  assert.match(document.querySelector('[role="alert"]').textContent, /permission denied/);
  assert.ok(!document.body.textContent.includes('0 B / 0 B'));
});

test('system settings present one workbench, identity and configuration database', async () => {
  let refreshes = 0;
  globalThis.fetch=async(url)=>Response.json(String(url).includes('/backups') ? [] : {});
  await render('SettingsView', {
    live: true, isAdmin: true, currentUser: { id: 1, username: 'admin', role: 'admin' },
    status: { version:'9.8.7', hostname:'nas', os:'linux', arch:'amd64', goVersion:'go1.27.5', dataDir:'/var/lib/harbordesk', stacksDir:'/opt/stacks', database:'/var/lib/harbordesk/harbordesk.db', webHost:'127.0.0.1', webPort:'8090', services:{} },
    theme:'light', stacks:[], mounts:[], registries:[],
    automation: { hostLabel:'nas', backupSchedule:'off', updateCheckSchedule:'off', autoUpdateSchedule:'off', blacklist:[] },
    onThemeChange:noop, onRefreshStatus:()=>{refreshes++;}, onAction:async()=>{}, onToast:noop,
  });
  await click('常规与状态');
  assert.match(document.body.textContent, /路径与配置库/);
  assert.match(document.body.textContent, /harbordesk\.db/);
  assert.match(document.querySelector('.settings-status-hosts > :nth-child(3)').textContent,/HarborDesk 版本v9\.8\.7/);
  assert.equal((document.body.textContent.match(/v9\.8\.7/g)||[]).length,1);
  assert.doesNotMatch(document.querySelector('header').textContent,/v9\.8\.7/);
  assert.ok(!/工作台入口与转码|127\.0\.0\.1:8090/.test(document.body.textContent));
  assert.ok(!/FileShelf|StackPier|Linky|16601/.test(document.body.textContent));
  assert.equal(document.querySelector('input[aria-label="HTTP 管理端口"]'), null);
  assert.ok(!document.body.textContent.includes('修改端口'));
  assert.ok(![...document.querySelectorAll('button')].some(b=>b.textContent.trim()==='重启工作台'));
  await click('刷新状态');
  assert.equal(refreshes,1);
  for (const label of ['外观与桌面','账户与安全']) {
    await click(label);
    assert.ok(![...document.querySelectorAll('header button')].some(b=>b.textContent.trim()==='刷新状态'),label);
    assert.doesNotMatch(document.querySelector('header').textContent,/v9\.8\.7/);
    assert.doesNotMatch(document.body.textContent,/HarborDesk 版本/);
  }
  await click('更新与备份');
  assert.doesNotMatch(document.querySelector('header').textContent,/v9\.8\.7/);
  assert.equal([...document.querySelectorAll('button')].filter(b=>b.textContent.trim()==='重启工作台').length,0);
  assert.ok(document.querySelector('[aria-label="系统状态"]'));
  assert.ok(!document.body.textContent.includes('电源与危险操作'));
});

test('desktop power menu keeps three actions in one dialog with confirmation and cancellation', async()=>{
  const calls=[];
  let power={pending:false};
  globalThis.fetch=async(url,init={})=>{
    const body=init.body?JSON.parse(init.body):null;
    calls.push({url:String(url),body});
    if (init.method==='POST') {
      power=body.action==='cancel' ? {pending:false} : {pending:true,remainingSec:5,action:body.action};
      return Response.json(power);
    }
    return Response.json({helperConnected:true,actionReady:true,generations:[],uptimeSec:100,power});
  };
  await render('PowerMenuButton',{});
  assert.equal(document.querySelectorAll('button').length,1);
  const entry=document.querySelector('[aria-label="电源"]');
  await act(async()=>entry.click());
  const dialog=document.querySelector('[role="dialog"]');
  for (const label of ['重启工作台','重启服务器','关闭服务器']) {
    const buttons=[...document.querySelectorAll('button')].filter(b=>b.textContent.trim()===label);
    assert.equal(buttons.length,1,label);
    assert.ok(dialog.contains(buttons[0]),label);
  }
  assert.ok(!document.body.textContent.includes('电源与危险操作'));
  for (const [label,word,confirm] of [['重启服务器','REBOOT','确认重启'],['关闭服务器','POWEROFF','确认关机']]) {
    await click(label);
    const dialog=[...document.querySelectorAll('[role="dialog"]')].at(-1);
    assert.ok(dialog);
    assert.equal([...dialog.querySelectorAll('button')].find(b=>b.textContent===confirm).disabled,true);
    const input=dialog.querySelector('input');
    await act(async()=>{
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype,'value').set.call(input,word);
      input.dispatchEvent(new Event('input',{bubbles:true}));
    });
    await click(confirm);
    assert.match(document.body.textContent,/服务器将在.*秒后/);
    await click('取消操作');
    assert.ok(!document.body.textContent.includes('取消操作'));
  }
  assert.deepEqual(calls.filter(c=>c.body).map(c=>c.body.action),['reboot','cancel','poweroff','cancel']);
});

test('power menu disables actions during system jobs and restores pending cancellation after reopening',async()=>{
  let job={status:'running'};
  let power={pending:false};
  globalThis.fetch=async()=>Response.json({helperConnected:true,job,power});
  await render('PowerMenuButton',{});
  await act(async()=>document.querySelector('[aria-label="电源"]').click());
  for(const label of ['重启工作台','重启服务器','关闭服务器']) {
    assert.equal([...document.querySelectorAll('button')].find(b=>b.textContent.trim()===label).disabled,true);
  }
  await act(async()=>document.querySelector('[aria-label="关闭窗口"]').click());
  job={status:'idle'};power={pending:true,action:'reboot',remainingSec:4};
  await act(async()=>document.querySelector('[aria-label="电源"]').click());
  assert.match(document.body.textContent,/服务器将在.*4.*秒后重启/);
  assert.ok([...document.querySelectorAll('button')].some(b=>b.textContent.trim()==='取消操作'));
});

test('system widget starts with resources without health heading, branding or version',async()=>{
  await render('desktop/SystemWidget',{
    visible:true,isAdmin:true,live:false,status:{version:'9.9.9'},
    snapshot:{workspace:{info:{cpu:30,totalMemory:1024,usedMemory:512,connected:true}},containers:[],mounts:[],stacks:[]},
    hardware:null,storagePools:[],onOpenApp:noop,
  });
  const widget=document.querySelector('[aria-label="系统状态挂件"]');
  assert.ok(widget);
  assert.ok(!/HarborDesk|9\.9\.9/.test(widget.textContent));
  assert.doesNotMatch(widget.textContent,/健康|运行中/);
  assert.match(widget.firstElementChild.textContent,/系统资源/);
  assert.match(widget.textContent,/系统资源/);
  assert.match(widget.textContent,/容器运行/);
  assert.equal(widget.querySelector('img'),null);
});

async function changePort(label,value) {
  const input=document.querySelector(`input[aria-label="${label}"]`);
  await act(async()=>{
    Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype,'value').set.call(input,value);
    input.dispatchEvent(new Event('input',{bubbles:true}));
  });
}

test('management port saves separately and requires an explicit workbench restart', async()=>{
  const calls=[];
  globalThis.fetch=async(url,init={})=>{
    calls.push({url:String(url),method:init.method??'GET',body:init.body?JSON.parse(init.body):null});
    return Response.json(init.method==='PUT'?{...managementConfig,httpPort:8091,restartRequired:true}:managementConfig);
  };
  await render('ManagementPortPanel',{});
  assert.equal(document.querySelector('[role="dialog"]'),null);
  assert.match(document.body.textContent,/工作台访问.*http:\/\/nas.test/);
  await click('修改端口');
  await changePort('HTTP 管理端口','8091');
  await act(async()=>document.querySelector('form').dispatchEvent(new Event('submit',{bubbles:true,cancelable:true})));
  assert.deepEqual(calls.filter(c=>c.method==='PUT').map(c=>[c.url,c.body.httpPort]),[['/api/harbordesk/settings/management',8091]]);
  assert.match(document.body.textContent,/8091.*重启工作台后生效/);
  assert.equal(document.querySelector('[role="dialog"]'),null);
  assert.ok([...document.querySelectorAll('button')].some(b=>b.textContent.trim()==='重启工作台'));
  assert.ok(calls.every(c=>!c.url.endsWith('/restart')));
});

test('management port range validation rejects out-of-range ports before saving', async()=>{
  const calls=[];
  globalThis.fetch=async(url,init={})=>{
    calls.push(init.method??'GET');
    return Response.json(managementConfig);
  };
  await render('ManagementPortPanel',{});
  await click('修改端口');
  await changePort('HTTP 管理端口','65536');
  await act(async()=>document.querySelector('form').dispatchEvent(new Event('submit',{bubbles:true,cancelable:true})));
  assert.match(document.querySelector('[role="alert"]').textContent,/1–65535/);
  assert.ok(calls.every(method=>method==='GET'));
});

test('network tabs merge workbench access into interfaces and diagnostics into routes', async()=>{
  globalThis.fetch=async(url)=> {
    const u=String(url);
    if (u.includes('/settings/management')) return Response.json(managementConfig);
    return Response.json({interfaces:[],routes:[],listeningPorts:[{protocol:'tcp',local:'0.0.0.0:8090',process:'harbordesk'}],traffic:[]});
  };
  await render('NetworkView',{onToast:noop});
  assert.ok(document.querySelector('[aria-label="工作台访问"]'));
  assert.equal(document.querySelector('[aria-label="连通性诊断"]'),null);
  await click('修改端口');
  await changePort('HTTP 管理端口','8092');
  await click('取消');
  await click('修改端口');
  assert.equal(document.querySelector('input[aria-label="HTTP 管理端口"]').value,'8090');
  await click('取消');
  await click('路由与诊断');
  const mgmtPanel = document.querySelector('[aria-label="工作台访问"]');
  assert.ok(!mgmtPanel || mgmtPanel.closest('.hidden') !== null, '工作台访问 must be hidden on routes tab');
  assert.ok(document.querySelector('[aria-label="连通性诊断"]'));
  assert.ok(document.body.textContent.includes('0.0.0.0:8090'));
  assert.ok([...document.querySelectorAll('header button')].some(b=>b.textContent.trim()==='刷新状态'));
});

test('management port failed load can retry without allowing an uninitialized save', async()=>{
  let failed=true;
  const writes=[];
  globalThis.fetch=async(url,init={})=>{
    if (init.method==='PUT') writes.push(init.body);
    return failed ? Response.json({error:'无法加载端口'},{status:500}) : Response.json(managementConfig);
  };
  await render('ManagementPortPanel',{});
  assert.equal([...document.querySelectorAll('button')].find(b=>b.textContent==='修改端口').disabled,true);
  assert.equal(document.querySelector('[role="dialog"]'),null);
  failed=false;
  await click('重新加载');
  await click('修改端口');
  assert.equal(document.querySelector('input[aria-label="HTTP 管理端口"]').value,'8090');
  assert.equal(writes.length,0);
});

test('restart button reads saved ports and only sends a confirmed restart', async()=>{
  const calls=[];
  globalThis.fetch=async(url,init={})=>{
    calls.push({url:String(url),method:init.method??'GET',body:init.body?JSON.parse(init.body):null});
    return Response.json({...managementConfig,httpPort:8091,restartRequired:true});
  };
  await render('RestartWorkbenchButton',{});
  await click('重启工作台');
  assert.ok(document.querySelector('[role="dialog"]'));
  assert.match(document.body.textContent,/当前 8090/);
  assert.ok(calls.every(c=>c.method==='GET'));
  await click('确认重启');
  assert.deepEqual(calls.at(-1),{url:'/api/harbordesk/restart',method:'POST',body:{confirm:'RESTART'}});
  assert.match(document.body.textContent,/恢复后会自动重新连接/);
});

test('restart submission failure stays in the confirmation dialog with its error', async()=>{
  globalThis.fetch=async(url)=>String(url).endsWith('/restart')?Response.json({error:'port occupied; cancelled'},{status:409}):Response.json(managementConfig);
  await render('RestartWorkbenchButton',{});
  await click('重启工作台');await click('确认重启');
  assert.match(document.querySelector('[role="alert"]').textContent,/port occupied/);
  assert.ok([...document.querySelectorAll('button')].some(b=>b.textContent==='确认重启'&&!b.disabled));
});
test('ordinary users can change their password without seeing admin tabs', async () => {
  await render('SettingsView', {
    live: true,
    isAdmin: false,
    currentUser: { id: 2, username: 'guest', role: 'user' },
    status: null,
    theme: 'light',
    stacks: [],
    mounts: [],
    registries: [],
    automation: {
      hostLabel: 'nas',
      backupSchedule: 'off',
      updateCheckSchedule: 'off',
      autoUpdateSchedule: 'off',
      blacklist: [],
    },
    onThemeChange: noop,
    onRefreshStatus: noop,
    onAction: async () => {},
    onToast: noop,
  });
  assert.ok(
    ![...document.querySelectorAll('button')].some(
      (b) =>
        b.textContent.trim() === '存储挂载' ||
        b.textContent.trim() === '账户与安全' ||
        b.textContent.trim() === '存储与容器' ||
        b.textContent.trim() === '账户与备份' ||
        b.textContent.trim() === '网络与网关',
    ),
  );
  await click('我的账户');
  await click('修改我的密码');
  assert.ok(document.querySelector('input[autocomplete="current-password"]'));
  assert.ok(!document.body.textContent.includes('创建用户'));
});
test('relocated settings keep accounts/workbench-backup in SettingsView, mounts in FilesView, and registries/maintenance/backups in StacksView', async () => {
  globalThis.fetch=async url=>Response.json(String(url)==='/api/harbordesk/backups'?[]:{});
  const calls=[];
  await render('SettingsView',{live:true,isAdmin:true,status:null,currentUser:{id:1,username:'admin',role:'admin'},
    stacks:[],mounts:[],registries:[],automation:{hostLabel:'nas',backupSchedule:'off',updateCheckSchedule:'off',autoUpdateSchedule:'off',blacklist:[]},
    onRefreshStatus:noop,onToast:noop,onAction:async(type,payload)=>calls.push([type,payload])});
  assert.ok(![...document.querySelectorAll('button')].some(b=>b.textContent.trim()==='存储挂载'));
  assert.ok(![...document.querySelectorAll('button')].some(b=>b.textContent.trim()==='工作台备份'));
  await click('账户与安全');
  assert.doesNotMatch(document.body.textContent,/应用栈配置定时备份|用户管理|创建用户|工作台配置备份/);
  await click('更新与备份');
  assert.match(document.body.textContent,/工作台备份与灾难恢复/);

  await render('FilesView',{live:true,isAdmin:true,page:'files',mount:'1',mounts:[{id:'1',name:'主存储',type:'local',path:'/srv/storage',access:'rw',note:''}],
    files:[],shares:[],trash:[],onMountChange:noop,onOpenStackEditor:noop,onToast:noop,onAction:async(type,payload)=>calls.push([type,payload])});
  await click('存储挂载');
  for(const heading of ['存储挂载卷','文件搜索索引']) assert.match(document.body.textContent,new RegExp(heading));

  await render('StacksView',{live:true,stacks:[],images:[],volumes:[],networks:[],unusedVols:[],registries:[],
    workspace:{info:{connected:true},backups:[],settings:{hostLabel:'nas',backupSchedule:'off',updateCheckSchedule:'off',autoUpdateSchedule:'off',blacklist:[]}},
    automation:{hostLabel:'nas',backupSchedule:'off',updateCheckSchedule:'off',autoUpdateSchedule:'off',blacklist:[]},
    onClearInitialEditor:noop,onToast:noop,onAction:async(type,payload)=>calls.push([type,payload])});
  await click('镜像仓库');
  assert.match(document.body.textContent,/镜像仓库账号/);
  await click('镜像维护');
  assert.match(document.body.textContent,/容器镜像维护/);
  const select=document.querySelector('select[aria-label="定时镜像检查计划"]');
  await act(async()=>{select.value='daily';select.dispatchEvent(new Event('change',{bubbles:true}));});
  await click('栈备份');
  assert.match(document.body.textContent,/应用栈配置定时备份/);
  const backup=document.querySelector('select[aria-label="应用栈配置备份计划"]');
  await act(async()=>{backup.value='weekly';backup.dispatchEvent(new Event('change',{bubbles:true}));});
  await click('镜像维护');
  await click('保存策略');
  assert.equal(calls.at(-1)[1].updateCheckSchedule,'daily');
  assert.equal(calls.at(-1)[1].backupSchedule,'off','image save must not submit pending backup draft');
  await click('栈备份');await click('保存计划');
  assert.equal(calls.at(-1)[1].backupSchedule,'weekly');
  assert.equal(calls.at(-1)[1].updateCheckSchedule,'daily','backup save must preserve saved image policy');
});

test('remote mount editor fills existing safe connection metadata', async () => {
  await render('MountEditorModal', {
    mount: {
      id: '7',
      name: '存储',
      type: 'smb',
      path: 'smb://nas/share',
      access: 'rw',
      note: '',
      configSmb: {
        host: 'nas.local',
        port: 1445,
        share: 'media',
        username: 'reader',
        domain: 'HOME',
        basePath: 'movies',
      },
    },
    onSave: async () => {},
    onClose: noop,
  });
  const values = [...document.querySelectorAll('input')].map((i) => i.value);
  for (const value of [
    'nas.local',
    '1445',
    'media',
    'reader',
    'HOME',
    'movies',
  ])
    assert.ok(values.includes(value), `Missing mount metadata: ${value}`);
});
test('QuickLook loads and renders actual Markdown content', async () => {
  globalThis.fetch = async (url) => {
    assert.match(String(url), /\/api\/files\/content\?/);
    return new Response(
      JSON.stringify({ content: '# Actual document\n\n**Rendered text**' }),
      { headers: { 'Content-Type': 'application/json' } },
    );
  };
  const file = {
    id: '1::readme.md',
    mount: '1',
    folder: '',
    name: 'readme.md',
    kind: 'md',
    cat: 'code',
    size: '1 KB',
    mtime: 'now',
    perm: 'RW',
    relPath: 'readme.md',
    rawUrl: '/api/files/raw?mountId=1&path=readme.md',
  };
  await render('QuickLookModal', {
    item: file,
    siblings: [file],
    onClose: noop,
    onSelect: noop,
    onSave: async () => {},
    onOpenStackEditor: noop,
    onToast: noop,
  });
  assert.equal(
    document.querySelector('.markdown-body h1')?.textContent,
    'Actual document',
  );
  assert.equal(
    document.querySelector('.markdown-body strong')?.textContent,
    'Rendered text',
  );
});
test('PDF preview uses its real authenticated file URL', async () => {
  const file = {
    id: '1::manual.pdf',
    mount: '1',
    folder: '',
    name: 'manual.pdf',
    kind: 'pdf',
    cat: 'pdf',
    size: '1 KB',
    mtime: 'now',
    perm: 'RO',
    rawUrl: '/api/files/raw?mountId=1&path=manual.pdf',
  };
  await render('QuickLookModal', {
    item: file,
    siblings: [file],
    onClose: noop,
    onSelect: noop,
    onSave: async () => {},
    onOpenStackEditor: noop,
    onToast: noop,
  });
  assert.equal(
    document.querySelector('iframe')?.getAttribute('src'),
    file.rawUrl,
  );
});

test('QuickLookModal stacks file actions and WebDAV copy inside sidebar footer without overlap', async () => {
  const file = {
    id: '1::existing.txt',
    mount: '1',
    folder: 'appdata',
    name: 'existing.txt',
    kind: 'text',
    cat: 'doc',
    size: '18 B',
    mtime: '2026-12-22 14:41',
    perm: 'RW',
    content: 'hello',
  };
  await render('QuickLookModal', {
    item: file,
    siblings: [file],
    onMore: noop,
    onClose: noop,
    onSelect: noop,
    onSave: async () => {},
    onOpenStackEditor: noop,
    onToast: noop,
  });
  const toggleBtn = document.querySelector(
    'button[aria-label="切换文件信息面板"]',
  );
  assert.ok(toggleBtn, 'expected info panel toggle button');
  if (!document.querySelector('aside')) {
    await act(async () => {
      toggleBtn.click();
    });
  }
  const aside = document.querySelector('aside');
  assert.ok(aside, 'expected right info sidebar');
  const buttons = [...aside.querySelectorAll('button')];
  const moreBtn = buttons.find((b) => b.textContent?.includes('文件操作'));
  const webdavBtn = buttons.find((b) =>
    b.textContent?.includes('复制 WebDAV 地址'),
  );
  assert.ok(moreBtn, 'expected 文件操作 button inside aside');
  assert.ok(webdavBtn, 'expected 复制 WebDAV 地址 button inside aside');
  assert.equal(
    moreBtn.parentElement,
    webdavBtn.parentElement,
    'expected both buttons to share the sidebar footer container',
  );
  assert.doesNotMatch(moreBtn.className, /\babsolute\b/);
  const floatingMore = [...document.querySelectorAll('button')].filter(
    (b) =>
      b.textContent?.includes('文件操作') && /\babsolute\b/.test(b.className),
  );
  assert.equal(floatingMore.length, 0);
  const headerMore = document.querySelector('header button[aria-label="文件操作"]');
  assert.ok(headerMore, 'expected responsive header fallback button');
  assert.match(headerMore.className, /\bsm:hidden\b/);
});

test('TaskDialog renders live task modal in place with background continue and Task Center link', async () => {
  const prevES = globalThis.EventSource;
  let listener;
  globalThis.EventSource = class MockEventSource {
    addEventListener(type, fn) {
      if (type === 'task') listener = fn;
    }
    close() {}
  };
  let openedCenter = false;
  let closed = false;
  try {
    await render('TaskDialog', {
      taskId: 'container:t1',
      onClose: () => {
        closed = true;
      },
      onOpenTaskCenter: () => {
        openedCenter = true;
      },
    });
    await act(async () => {
      listener?.({
        data: JSON.stringify({
          id: 'container:t1',
          source: 'containers',
          title: '部署应用栈 nginx',
          status: 'running',
          createdAt: '2026-12-23T15:00:00Z',
          progress: 50,
          output: 'Pulling nginx:alpine...',
          canCancel: true,
        }),
      });
    });
    assert.ok(document.querySelector('[role="dialog"]'));
    assert.match(document.body.textContent, /部署应用栈 nginx/);
    assert.match(document.body.textContent, /Pulling nginx:alpine/);
    assert.match(document.body.textContent, /在后台继续/);
    assert.match(document.body.textContent, /终止任务/);
    await click('前往任务中心');
    assert.equal(openedCenter, true);
    await click('在后台继续');
    assert.equal(closed, true);
  } finally {
    globalThis.EventSource = prevES;
  }
});

test('Cron editor accepts custom expressions and previews server execution times', async () => {
  const changes = [];
  globalThis.fetch = async (url) => {
    assert.match(String(url), /\/api\/docker\/schedules\/preview\?cron=/);
    return new Response(
      JSON.stringify({ runs: ['2026-12-22T03:00:00+08:00'] }),
      { headers: { 'Content-Type': 'application/json' } },
    );
  };
  await render('ScheduleField', {
    value: 'off',
    onChange: (value) => changes.push(value),
  });
  const select = document.querySelector('select');
  await act(async () => {
    select.value = 'cron';
    select.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await click('每 30 分钟');
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 250));
  });
  assert.equal(
    document.querySelector('input[aria-label="Cron 表达式"]').value,
    '*/30 * * * *',
  );
  assert.match(document.body.textContent, /2026-12-22T03:00/);
  await click('使用此计划');
  assert.deepEqual(changes, ['*/30 * * * *']);
});

test('global search can navigate to a result in another mount', async () => {
  const navigations = [];
  globalThis.fetch = async (url) => {
    assert.match(String(url), /kind=pdf/);
    return new Response(
      JSON.stringify({
        items: [
          {
            mountId: 2,
            name: 'manual.pdf',
            relPath: 'docs/manual.pdf',
            isDir: false,
            kind: 'pdf',
          },
        ],
      }),
      { headers: { 'Content-Type': 'application/json' } },
    );
  };
  await render('FileSearchModal', {
    mounts: [{ id: '2', name: 'Documents', access: 'ro' }],
    onClose: noop,
    onNavigate: (...args) => navigations.push(args),
    onAction: async () => {},
    onToast: noop,
    onOpenStackEditor: noop,
    onShare: noop,
  });
  const select = document.querySelector('select[aria-label="搜索类型"]');
  await act(async () => {
    select.value = 'pdf';
    select.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 250));
  });
  await click('所在目录');
  assert.deepEqual(navigations, [['2', 'docs']]);
});

test('failed backup restore keeps the confirmation and error visible', async () => {
  const actions = [];
  await render('BackupsPanel', {
    backups: [
      {
        id: 'b1',
        name: '配置备份',
        kind: 'config',
        size: 100,
        createdAt: '2026-12-21T10:00:00Z',
        stacks: 2,
        sha256: 'test',
      },
    ],
    onAction: async (...args) => {
      actions.push(args);
      throw new Error('备份文件不存在');
    },
  });
  await click('恢复');
  await click('确认执行');
  assert.deepEqual(actions, [['backup.restore', { id: 'b1' }]]);
  assert.match(
    document.querySelector('[role=dialog]').textContent,
    /备份文件不存在/,
  );
});

test('code editor preserves CRLF when propagating changed content', async () => {
  const changes = [];
  const props = {
    name: 'config.yaml',
    value: 'first: 1\r\nsecond: 2',
    onChange: (value) => changes.push(value),
    readOnly: false,
  };
  await render('CodeEditor', props);
  assert.ok(document.querySelector('.cm-editor'));
  await render('CodeEditor', {
    ...props,
    value: 'first: 1\r\nsecond: 2\r\nthird: 3',
  });
  assert.equal(changes.at(-1), 'first: 1\r\nsecond: 2\r\nthird: 3');
});

const fileViewProps = {
  live: false,
  page: 'files',
  mount: '1',
  mounts: [{ id: '1', name: 'Storage', slug: 'storage', type: 'local', access: 'rw' }],
  files: [
    { id: 'a', name: 'a.txt', mount: '1', folder: '', kind: 'text', cat: 'code', size: '1 B', sizeBytes: 1, perm: 'RW', modifiedAt: '2026-12-01T00:00:00Z', createdAt: '2026-11-01T00:00:00Z', accessAt: '2026-12-20T00:00:00Z' },
    { id: 'z', name: 'z.txt', mount: '1', folder: '', kind: 'text', cat: 'code', size: '10 B', sizeBytes: 10, perm: 'RW', modifiedAt: '2026-12-02T00:00:00Z', createdAt: '2026-11-02T00:00:00Z', accessAt: '2026-12-21T00:00:00Z' },
  ],
  shares: [], trash: [], onMountChange: noop, onAction: async () => {}, onToast: noop, onOpenStackEditor: noop,
};

test('share address settings save and clear the external origin and refresh existing shares', async (t) => {
  let stored = 'https://share.example.com:8443';
  const writes = [], toasts = [];
  let refreshes = 0;
  const onRefresh = () => refreshes++;
  window.addEventListener('harbordesk:snapshot-refresh', onRefresh);
  t.after(() => window.removeEventListener('harbordesk:snapshot-refresh', onRefresh));
  globalThis.fetch = async (url, init = {}) => {
    assert.equal(url, '/api/harbordesk/settings/sharing');
    if (init.method === 'PUT') {
      writes.push(JSON.parse(init.body));
      stored = writes.at(-1).baseUrl;
    }
    return Response.json({ baseUrl: stored });
  };
  await render('FilesView', { ...fileViewProps, page: 'shares', live: true, onToast: message => toasts.push(message) });
  await click('分享地址设置');
  assert.equal(document.querySelector('input[aria-label="外网分享地址"]').value, stored);
  assert.match(document.querySelector('[role=dialog]').textContent, /https:\/\/share.example.com:8443\/s\/…/);
  await changePort('外网分享地址', 'https://files.example.com:9443');
  await act(async () => document.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })));
  assert.deepEqual(writes, [{ baseUrl: 'https://files.example.com:9443' }]);
  assert.equal(document.querySelector('[role=dialog]'), null);
  assert.equal(refreshes, 1);
  assert.deepEqual(toasts, ['分享地址已保存']);
  await click('分享地址设置');
  assert.equal(document.querySelector('input[aria-label="外网分享地址"]').value, stored);
  await changePort('外网分享地址', '');
  assert.match(document.querySelector('[role=dialog]').textContent, /http:\/\/nas.test\/s\/…/);
  await act(async () => document.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })));
  assert.deepEqual(writes.at(-1), { baseUrl: '' });
  assert.equal(refreshes, 2);
});

test('share address failed loads cannot overwrite settings and failed saves retain the form', async () => {
  let reads = 0, writes = 0;
  globalThis.fetch = async (_url, init = {}) => {
    if (init.method === 'PUT') {
      writes++;
      return Response.json({ error: '地址格式无效' }, { status: 400 });
    }
    if (++reads === 1) return Response.json({ error: '读取失败' }, { status: 503 });
    return Response.json({ baseUrl: 'https://share.example.com:8443' });
  };
  await render('ShareAddressButton', { onToast: noop });
  await click('分享地址设置');
  assert.match(document.querySelector('[role=alert]').textContent, /读取失败/);
  assert.equal([...document.querySelectorAll('button')].find(b => b.textContent.trim() === '保存地址').disabled, true);
  await act(async () => document.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })));
  assert.equal(writes, 0);
  await click('重新加载');
  await changePort('外网分享地址', 'https://other.example.com/path');
  await act(async () => document.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })));
  assert.equal(writes, 1);
  assert.match(document.querySelector('[role=alert]').textContent, /地址格式无效/);
  assert.equal(document.querySelector('input[aria-label="外网分享地址"]').value, 'https://other.example.com/path');
});

test('new share links and existing share lists display and copy the same external URL', async (t) => {
  const copied = [];
  const previousNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { clipboard: { writeText: async value => copied.push(value) } } });
  t.after(() => {
    if (previousNavigator) Object.defineProperty(globalThis, 'navigator', previousNavigator);
    else delete globalThis.navigator;
  });
  const url = 'https://share.example.com:8443/s/test-token';
  globalThis.fetch = async () => Response.json({ share: { token: 'test-token', url } });
  await render('FileActionModal', {
    mode: 'share', files: [fileViewProps.files[0]], mounts: fileViewProps.mounts,
    mountId: '1', folder: '', onClose: noop, onDone: noop,
  });
  await click('确认');
  const link = document.querySelector('[role=dialog] a');
  assert.equal(link.textContent, url);
  assert.equal(link.href, url);
  await click('复制链接');
  assert.deepEqual(copied, [url]);
  await render('FilesView', { ...fileViewProps, page: 'shares', live: true, shares: [
    { id: '1', name: 'shared.txt', code: '公开', expiry: '永久有效', mode: '可下载', url },
  ] });
  assert.match(document.body.textContent, /https:\/\/share.example.com:8443\/s\/test-token/);
  await click('复制');
  assert.deepEqual(copied, [url, url]);
});

async function remountFileView(props = fileViewProps) {
  await act(async () => root.unmount());
  root = createRoot(document.getElementById('root'));
  await render('FilesView', props);
}

const fileSortButton = (label) => [...document.querySelectorAll('thead button')].find((button) => button.textContent.trim().startsWith(label));
const listedFileNames = () => [...document.querySelectorAll('tbody tr')].map((row) => row.querySelector('span[title]').getAttribute('title'));

test('file browsing restores view, sorting, hidden files and inspector after remount', async () => {
  await render('FilesView', fileViewProps);
  await act(async () => document.querySelector('button[aria-label="列表视图"]').click());
  await act(async () => {
    const select = document.querySelector('select[aria-label="文件排序"]');
    select.value = 'size';
    select.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await act(async () => fileSortButton('大小').click());
  await act(async () => document.querySelector('button[aria-label="显示隐藏文件"]').click());
  await act(async () => document.querySelector('button[aria-label="文件信息面板"]').click());
  await remountFileView();
  assert.equal(document.querySelector('button[aria-label="列表视图"]').getAttribute('aria-pressed'), 'true');
  assert.equal(document.querySelector('select[aria-label="文件排序"]').value, 'size');
  assert.match(fileSortButton('大小').textContent, /▼/);
  assert.deepEqual(listedFileNames(), ['z.txt', 'a.txt']);
  assert.equal(document.querySelector('button[aria-label="隐藏点文件"]').getAttribute('aria-pressed'), 'true');
  assert.ok(document.querySelector('aside'));

  // Closing from the panel itself and switching back to grid must persist too.
  await act(async () => document.querySelector('button[aria-label="关闭文件信息面板"]').click());
  await act(async () => document.querySelector('button[aria-label="隐藏点文件"]').click());
  await act(async () => document.querySelector('button[aria-label="网格视图"]').click());
  await remountFileView();
  assert.equal(document.querySelector('button[aria-label="网格视图"]').getAttribute('aria-pressed'), 'true');
  assert.equal(document.querySelector('table'), null);
  assert.equal(document.querySelector('aside'), null);
  assert.equal(document.querySelector('button[aria-label="显示隐藏文件"]').getAttribute('aria-pressed'), 'false');
});

for (const [field, label] of [['name', '名称'], ['size', '大小'], ['time', '修改日期'], ['ctime', '创建日期'], ['atime', '最近访问时间']]) {
  test(`file header ${label} restores both sort directions and keeps the dropdown in sync`, async () => {
    window.localStorage.setItem('harbordesk-file-columns', JSON.stringify({ ctime: true, atime: true }));
    await render('FilesView', fileViewProps);
    await act(async () => document.querySelector('button[aria-label="列表视图"]').click());
    await act(async () => fileSortButton(label).click());
    if (!fileSortButton(label).textContent.includes('▼')) await act(async () => fileSortButton(label).click());
    await remountFileView();
    assert.equal(document.querySelector('select[aria-label="文件排序"]').value, field);
    assert.match(fileSortButton(label).textContent, /▼/);
    assert.deepEqual(listedFileNames(), ['z.txt', 'a.txt']);
    await act(async () => fileSortButton(label).click());
    await remountFileView();
    assert.match(fileSortButton(label).textContent, /▲/);
    assert.deepEqual(listedFileNames(), ['a.txt', 'z.txt']);
  });
}

test('remembered hidden-file preference applies to the first live directory request', async () => {
  window.localStorage.setItem('harbordesk-file-view-preferences', JSON.stringify({ showHidden: true }));
  const directoryRequests = [];
  globalThis.fetch = async (url) => {
    if (String(url).startsWith('/api/files?')) {
      directoryRequests.push(String(url));
      return new Response(JSON.stringify({ items: [{ name: '.env', relPath: '.env', isDir: false }], hasMore: false, access: 'rw' }));
    }
    return new Response(JSON.stringify({ items: [] }));
  };
  await render('FilesView', { ...fileViewProps, live: true });
  assert.ok(directoryRequests.length > 0);
  assert.ok(directoryRequests.every((url) => new URL(url, 'http://nas.test').searchParams.get('hidden') === '1'));
  assert.match(document.body.textContent, /\.env/);
});

test('invalid or unavailable file preference storage does not break browsing', async () => {
  for (const saved of ['null', '[]', '{invalid', JSON.stringify({ viewMode: 'invalid', sort: ['size'], sortDir: 'invalid', showHidden: 'false', inspectorOpen: 'false' })]) {
    window.localStorage.setItem('harbordesk-file-view-preferences', saved);
    await remountFileView();
    assert.equal(document.querySelector('button[aria-label="网格视图"]').getAttribute('aria-pressed'), 'true');
    assert.equal(document.querySelector('select[aria-label="文件排序"]').value, 'name');
    assert.equal(document.querySelector('button[aria-label="文件信息面板"]').getAttribute('aria-pressed'), 'false');
    assert.equal(document.querySelector('button[aria-label="显示隐藏文件"]').getAttribute('aria-pressed'), 'false');
  }
  Object.defineProperty(window, 'localStorage', { configurable: true, get() { throw new Error('storage unavailable'); } });
  await remountFileView();
  await act(async () => document.querySelector('button[aria-label="列表视图"]').click());
  assert.ok(document.querySelector('table'));
});

test('FilesView path bar supports breadcrumbs, history back/forward, and inline edit navigation', async () => {
  const mountChanges = [];
  await render('FilesView', {
    live: false,
    page: 'files',
    mount: '1',
    mounts: [
      { id: '1', name: 'Resilio Sync', slug: 'sync', type: 'local', access: 'rw' },
      { id: '2', name: 'Storage', slug: 'storage', type: 'local', access: 'rw' },
    ],
    onMountChange: (m) => mountChanges.push(m),
    files: [
      {
        id: 'd1',
        name: 'share',
        mount: '1',
        folder: '',
        relPath: 'share',
        kind: 'dir',
        cat: 'dir',
        size: '—',
        mtime: '2026-12-24 10:00',
        perm: 'RW',
      },
      {
        id: 'f1',
        name: 'notes.txt',
        mount: '1',
        folder: 'share',
        relPath: 'share/notes.txt',
        kind: 'text',
        cat: 'code',
        size: '12 B',
        mtime: '2026-12-24 10:01',
        perm: 'RW',
      },
    ],
    shares: [],
    trash: [],
    onAction: async () => {},
    onToast: noop,
    onOpenStackEditor: noop,
  });

  const navBar = document.querySelector('[aria-label="路径导航栏"]');
  assert.ok(navBar, 'expected explorer path bar');
  const backBtn = navBar.querySelector('button[aria-label="后退"]');
  const fwdBtn = navBar.querySelector('button[aria-label="前进"]');
  assert.equal(backBtn.disabled, true);
  assert.equal(fwdBtn.disabled, true);

  // Open subfolder "share"
  await act(async () => {
    const shareEl = [...document.querySelectorAll('div,button')].find(
      (el) => el.textContent === 'share',
    );
    shareEl?.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
    shareEl?.click();
  });
  const breadcrumb = navBar.querySelector('nav[aria-label="面包屑路径"]');
  assert.ok(breadcrumb?.textContent?.includes('Resilio Sync'));
  assert.ok(breadcrumb?.textContent?.includes('share'));
  assert.equal(backBtn.disabled, false);

  // Go back then forward
  await act(async () => backBtn.click());
  assert.equal(backBtn.disabled, true);
  assert.equal(fwdBtn.disabled, false);
  await act(async () => fwdBtn.click());
  assert.equal(backBtn.disabled, false);

  // Click blank hit area to enter edit mode
  const hitArea = navBar.querySelector('[title="点击编辑路径"]');
  await act(async () => hitArea.click());
  const input = navBar.querySelector('input[aria-label="编辑路径"]');
  assert.ok(input, 'expected editable path input');
  assert.equal(input.value, '/Resilio Sync/share');

  // Escape cancels back to breadcrumbs
  await act(async () => {
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  });
  assert.equal(navBar.querySelector('input[aria-label="编辑路径"]'), null);

  // Re-open edit mode and jump to another mount path via Enter
  await act(async () => navBar.querySelector('[title="点击编辑路径"]').click());
  const input2 = navBar.querySelector('input[aria-label="编辑路径"]');
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(
      window.HTMLInputElement.prototype,
      'value',
    ).set;
    setter.call(input2, '/Storage/public');
    input2.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await act(async () => {
    input2.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  });
  assert.deepEqual(mountChanges, ['2']);
});

test('transfer modal supports breadcrumb browsing, direct path editing, self-dir guard and task launch', async () => {
  const requests = [];
  const dispatched = [];
  const onTask = (e) => dispatched.push(e.detail);
  window.addEventListener('harbordesk:task', onTask);
  globalThis.fetch = async (url, init = {}) => {
    const u = String(url);
    requests.push({ url: u, method: init.method ?? 'GET', body: init.body ? JSON.parse(init.body) : null });
    if (u.startsWith('/api/files?')) {
      const qs = new URL(u, 'http://nas.test').searchParams;
      const m = qs.get('mountId');
      const p = qs.get('path');
      if (m === '1' && p === 'downloads') {
        return Response.json({
          items: [
            { name: 'folderA', relPath: 'downloads/folderA', isDir: true },
            { name: 'archive', relPath: 'downloads/archive', isDir: true },
            { name: 'movie.mkv', relPath: 'downloads/movie.mkv', isDir: false },
          ],
          hasMore: false,
          nextOffset: 3,
        });
      }
      if (m === '1' && p === 'downloads/archive') {
        return Response.json({
          items: [{ name: '2026', relPath: 'downloads/archive/2026', isDir: true }],
          hasMore: false,
          nextOffset: 1,
        });
      }
      if (m === '2' && p === 'photos') {
        return Response.json({ items: [], hasMore: false, nextOffset: 0 });
      }
      return Response.json({ items: [], hasMore: false, nextOffset: 0 });
    }
    if (u === '/api/files/move') {
      return Response.json({ task: { id: 'tx-123' } }, { status: 202 });
    }
    return Response.json({});
  };
  let closed = false;
  try {
    await render('FileActionModal', {
      mode: 'transfer',
      initialMove: true,
      files: [{ id: '1::downloads/folderA', mount: '1', name: 'folderA', relPath: 'downloads/folderA', kind: 'dir', perm: 'RW' }],
      mounts: [
        { id: '1', name: 'storage', type: 'local', access: 'rw' },
        { id: '2', name: 'backup', type: 'local', access: 'rw' },
      ],
      mountId: '1',
      folder: 'downloads',
      onClose: () => { closed = true; },
      onDone: noop,
    });
    const breadcrumb = document.querySelector('nav[aria-label="目标路径面包屑"]');
    assert.ok(breadcrumb.textContent.includes('storage'));
    assert.ok(breadcrumb.textContent.includes('downloads'));
    // Source directory being moved cannot be entered as its own target
    const selfBtn = [...document.querySelectorAll('button')].find((b) => b.textContent.includes('folderA'));
    assert.equal(selfBtn.disabled, true);
    assert.match(selfBtn.textContent, /不可移入自身/);
    // Drill into sibling folder
    await click('archive');
    assert.ok(document.querySelector('nav[aria-label="目标路径面包屑"]').textContent.includes('archive'));
    assert.ok([...document.querySelectorAll('button')].some((b) => b.textContent.trim() === '2026'));
    // Go up one level
    await act(async () => document.querySelector('button[aria-label="上一级目录"]').click());
    assert.ok(!document.querySelector('nav[aria-label="目标路径面包屑"]').textContent.includes('archive'));
    // Edit path and cancel with Escape without closing modal
    await act(async () => document.querySelector('button[aria-label="编辑目标路径"]').click());
    const input = document.querySelector('input[aria-label="目标路径"]');
    assert.equal(input.value, '/storage/downloads');
    await act(async () => {
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    });
    assert.equal(closed, false);
    assert.ok(document.querySelector('[role="dialog"]'));
    // Edit path to switch mount and submit move
    await act(async () => document.querySelector('button[aria-label="编辑目标路径"]').click());
    const input2 = document.querySelector('input[aria-label="目标路径"]');
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set.call(input2, '/backup/photos');
      input2.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await act(async () => {
      input2.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    });
    assert.equal(document.querySelector('[role="dialog"] h2').textContent, '移动');
    assert.ok(!document.body.textContent.includes('移动源文件'));
    assert.equal(document.querySelector('select[aria-label="目标挂载卷"]').value, '2');
    await click('确认移动');
    const moveReq = requests.find((r) => r.url === '/api/files/move');
    assert.deepEqual(moveReq.body, {
      srcMountId: 1,
      paths: ['downloads/folderA'],
      dstMountId: 2,
      dstPath: 'photos',
    });
    assert.deepEqual(dispatched, [{ id: 'task:tx-123' }]);
    assert.equal(closed, true);
  } finally {
    window.removeEventListener('harbordesk:task', onTask);
  }
});

test('TaskDialog shows progress bar, bytes and speed for transfer tasks', async (t) => {
  const previous = globalThis.EventSource;
  t.after(() => { globalThis.EventSource = previous; });
  const sources = [];
  globalThis.EventSource = class {
    constructor() { sources.push(this); }
    addEventListener(_, fn) { this.receive = fn; }
    close() {}
  };
  await render('TaskDialog', { taskId: 'task:tx-1', onClose: noop, onOpenTaskCenter: noop });
  await act(async () => {
    sources[0].receive({
      data: JSON.stringify({
        id: 'task:tx-1',
        source: 'files',
        type: 'move',
        title: '移动 7 项到 storage',
        status: 'running',
        createdAt: '2026-12-26T10:00:00Z',
        progress: 42,
        doneBytes: 42 * 1024 * 1024,
        totalBytes: 100 * 1024 * 1024,
        speedBps: 10 * 1024 * 1024,
        output: '/media',
        canCancel: true,
      }),
    });
  });
  const bar = document.querySelector('[role="progressbar"]');
  assert.ok(bar);
  assert.equal(bar.getAttribute('aria-valuenow'), '42');
  assert.match(document.body.textContent, /42%/);
  assert.match(document.body.textContent, /42\.0 MB \/ 100\.0 MB/);
  assert.match(document.body.textContent, /10\.0 MB\/s/);
  assert.match(document.body.textContent, /在后台继续/);
});

test('DesktopTopBar displays background transfer progress pill and popover controls', async () => {
  const inspected = [];
  await render('desktop/DesktopTopBar', {
    menuOpen: false,
    isDemo: false,
    widgetOpen: false,
    activeTaskCount: 1,
    tasks: [
      {
        id: 'task:tx-9',
        source: 'files',
        type: 'copy',
        title: '复制 3 项到 backup',
        status: 'running',
        createdAt: '2026-12-26T10:00:00Z',
        progress: 65,
        doneBytes: 65 * 1024 * 1024,
        totalBytes: 100 * 1024 * 1024,
        speedBps: 20 * 1024 * 1024,
        canCancel: true,
      },
    ],
    windows: [],
    focusedWinId: null,
    authUser: { id: 1, username: 'sean', role: 'admin' },
    avatarVer: 1,
    avatarMissing: true,
    onAvatarError: noop,
    onToggleMenu: noop,
    onShowDesktop: noop,
    onTaskClick: noop,
    onTaskClose: noop,
    onOpenTasks: noop,
    onInspectTask: (id) => inspected.push(id),
    onOpenSettings: noop,
    onToggleWidget: noop,
    onOpenSearch: noop,
    onLogout: noop,
  });
  const pill = document.querySelector('button[aria-label="后台传输进度"]');
  assert.ok(pill);
  assert.match(pill.textContent, /65%/);
  await act(async () => pill.click());
  const region = document.querySelector('[role="region"][aria-label="后台传输任务"]');
  assert.ok(region);
  assert.match(region.textContent, /65\.0 MB \/ 100\.0 MB/);
  assert.match(region.textContent, /20\.0 MB\/s/);
  await click('复制 3 项到 backup');
  assert.deepEqual(inspected, ['task:tx-9']);
});

test('LogsView detail modal uses Chinese field labels and displays source and destination paths', async () => {
  globalThis.fetch = async (url) => {
    if (String(url).startsWith('/api/harbordesk/logs')) {
      return Response.json({
        entries: [
          {
            id: 'task-abc',
            timestamp: '2026-12-26T16:06:35.052898457Z',
            component: 'files',
            component_label: '文件',
            level: 'SUCCESS',
            tag: 'move',
            message: '移动 2 项到 storage',
            detail: '源路径：\n/storage/吃食\n/storage/风物\n目的路径：/storage/data/photos',
          },
        ],
      });
    }
    return Response.json({});
  };
  await render('LogsView', { onToast: noop });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 250));
  });
  const row = document.querySelector('tbody tr');
  assert.ok(row, 'expected log entry row');
  await act(async () => row.click());
  const dialog = document.querySelector('[role="dialog"]');
  assert.ok(dialog);
  const terms = [...dialog.querySelectorAll('dt')].map((el) => el.textContent.trim());
  assert.deepEqual(terms, ['编号', '时间', '组件标识', '组件', '级别', '标签', '内容', '详情']);
  assert.match(dialog.textContent, /源路径：/);
  assert.match(dialog.textContent, /\/storage\/吃食/);
  assert.match(dialog.textContent, /\/storage\/风物/);
  assert.match(dialog.textContent, /目的路径：\/storage\/data\/photos/);
});
