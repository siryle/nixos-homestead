import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { build } from 'esbuild';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';

const require = createRequire(import.meta.url);
const { outputFiles } = await build({
  entryPoints: [new URL('../src/App.tsx', import.meta.url).pathname.replace(/^\/([A-Z]:)/i, '$1')],
  bundle: true, write: false, format: 'cjs', platform: 'node', jsx: 'automatic',
  external: ['react', 'react-dom', 'react/jsx-runtime', 'lucide-react'],
  plugins: [{ name: 'isolate-app-network-and-children', setup(build) {
    build.onResolve({ filter: /^\.\/(api|liveAdapter|components\/.*)$/ }, args => {
      if (args.path.startsWith('./components/desktop/')) return null;
      return { path: args.path, namespace: 'test' };
    });
    build.onResolve({ filter: /^\.\.\/BrandLogo$/ }, args => ({ path: './components/BrandLogo', namespace: 'test' }));
    build.onResolve({ filter: /^\.\.\/PowerMenuButton$/ }, args => ({ path: './components/PowerMenuButton', namespace: 'test' }));
    build.onResolve({ filter: /^\.\.\/\.\.\/hostApi$/ }, args => ({ path: './hostApi', namespace: 'test' }));
    build.onLoad({ filter: /.*/, namespace: 'test' }, args => {
      if (args.path === './api') return { contents: 'export const fetchStatus=(...a)=>globalThis.appTest.status(...a); export const fetchHardware=(...a)=>globalThis.appTest.hardware(...a); export const fetchSystemInfo=async()=>({needsSetup:false}); export const fetchAuthMe=async()=>globalThis.appTest.user; export const authLogout=(...a)=>globalThis.appTest.logout(...a); export const fetchDemoState=async()=>({}); export const runDemoAction=async()=>({});' };
      if (args.path === './hostApi') return { contents: 'export const fetchNetworkOverview=async()=>({interfaces:[],trafficHistory:[]});' };
      if (args.path === './liveAdapter') return { contents: 'export const loadLiveSnapshot=(...a)=>globalThis.appTest.snapshot(...a); export const runLiveAction=async()=>"done";' };
      const name = args.path.split('/').pop();
      if (name === 'AuthGate') return { contents: `import React from 'react'; export const AuthGate=({onAuthenticated})=>React.createElement('button',{onClick:()=>onAuthenticated(globalThis.appTest.nextUser)},'test-login');` };
      if (name === 'FilesView') return { contents: `import React from 'react'; export const FilesView=({mounts})=>React.createElement('div',{'data-testid':'files-mounts'},mounts.map(m=>m.name).join(','));` };
      if (name === 'SettingsView') return { contents: `import React from 'react'; export const SettingsView=({hardware})=>React.createElement('div',{'data-testid':'hw-model'},hardware?.cpuModel||'—');` };
      if (name === 'BrandLogo') return { contents: `export const BrandLogo=()=>null;` };
      if (name === 'TabErrorBoundary') return { contents: `export const TabErrorBoundary=({children})=>children;` };
      const names = name === 'TaskCenter' ? ['TaskDialog','TasksView'] : [name];
      return { contents: names.map(name => `export const ${name}=()=>null;`).join('\n') };
    });
  } }],
});
const module = { exports: {} };
new Function('require','module','exports',outputFiles[0].text)(require,module,module.exports);
const App = module.exports.default;
let root, dom;
function snapshot(name) {
  return { snapshot: { mounts: [{id:name,name}], files: [], stacks: [], shares: [], trash: [], images: [], volumes: [], networks: [] }, warnings: [] };
}
beforeEach(async () => {
  dom = new JSDOM('<div id="root"></div>', { url:'http://nas.test', pretendToBeVisual:true });
  for (const key of ['window','document','Event','CustomEvent','HTMLElement','localStorage']) globalThis[key] = dom.window[key];
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  window.matchMedia = (q) => ({matches: typeof q === 'string' && q.includes('min-width'),addEventListener(){},removeEventListener(){}});
  globalThis.EventSource = class { addEventListener() {} close() {} };
  globalThis.appTest = {
    user:{id:1,username:'first-admin',role:'admin'}, nextUser:{id:2,username:'second-user',role:'user'},
    status:async()=>({demo:false,version:'test'}), hardware:async()=>({}), logout:async()=>{}, snapshot:async()=>snapshot('first-private'),
  };
  const { createRoot } = await import('react-dom/client');
  root = createRoot(document.getElementById('root'));
  await act(async()=>root.render(React.createElement(App)));
});
afterEach(async()=>{ await act(async()=>root.unmount()); dom.window.close(); delete globalThis.appTest; });

test('logout failure keeps the account visible and reports revocation failure', async()=>{
  appTest.logout = async()=>{throw new Error('revocation unavailable');};
  await act(async()=>document.querySelector('[title="退出登录"]').click());
  assert.match(document.body.textContent,/first-admin/);
  assert.match(document.body.textContent,/revocation unavailable/);
  assert.doesNotMatch(document.body.textContent,/test-login/);
});

test('a delayed refresh from the previous account cannot replace the new account snapshot', async()=>{
  let resolveOld;
  appTest.snapshot = ()=>new Promise(resolve=>{resolveOld=resolve;});
  await act(async()=>window.dispatchEvent(new Event('harbordesk:snapshot-refresh')));
  await act(async()=>document.querySelector('[title="退出登录"]').click());
  appTest.snapshot = async()=>snapshot('second-files');
  await act(async()=>[...document.querySelectorAll('button')].find(b=>b.textContent==='test-login').click());
  await act(async()=>document.querySelector('[title="打开文件空间"]').click());
  assert.match(document.body.textContent,/second-files/);
  await act(async()=>resolveOld(snapshot('first-private')));
  assert.match(document.body.textContent,/second-files/);
  assert.doesNotMatch(document.body.textContent,/first-private/);
});

test('storage pool overview displays each distinct disk separately and deduplicates the same filesystem', async()=>{
  appTest.snapshot = async()=>{
    const result = snapshot('disk-a');
    result.snapshot.mounts = [
      {id:'1',name:'disk-a',path:'/mnt/a',disk:{id:'local:a',total:1024,used:512,free:512}},
      {id:'2',name:'disk-b',path:'/mnt/b',disk:{id:'local:b',total:2048,used:256,free:1792}},
      {id:'3',name:'disk-a-subfolder',path:'/mnt/a/sub',disk:{id:'local:a',total:1024,used:512,free:512}},
    ];
    return result;
  };
  await act(async()=>window.dispatchEvent(new Event('harbordesk:snapshot-refresh')));
  const text = document.body.textContent;
  assert.match(text,/2 个池/);
  assert.match(text,/disk-a · disk-a-subfolder/);
  assert.match(text,/512 B\/1\.0 KB/);
  assert.match(text,/disk-b/);
  assert.match(text,/256 B\/2\.0 KB/);
  assert.doesNotMatch(text,/768 B/);
});

test('hardware info is kept even when live snapshot refreshes immediately after entering settings', async()=>{
  let resolveHw;
  appTest.hardware = () => new Promise(resolve => { resolveHw = resolve; });
  await act(async()=>document.querySelector('[aria-label="系统设置"]').click());
  await act(async()=>resolveHw({cpuModel:'AMD Ryzen 7 5800X'}));
  assert.equal(document.querySelector('[data-testid="hw-model"]').textContent,'AMD Ryzen 7 5800X');
});

test('blocked browser storage does not prevent opening the workspace', async()=>{
  await act(async()=>root.unmount());
  Object.defineProperty(window,'localStorage',{configurable:true,get(){throw new Error('storage blocked');}});
  const { createRoot } = await import('react-dom/client');
  root = createRoot(document.getElementById('root'));
  await act(async()=>root.render(React.createElement(App)));
  assert.match(document.body.textContent,/first-admin/);
  assert.equal(document.documentElement.getAttribute('data-theme'),'light');
});

test('desktop windows open maximized on single click, support multi-window coexistence, and minimize to taskbar while staying mounted', async()=>{
  const openIcon = async (title) => {
    await act(async()=>document.querySelector(`[title="打开${title}"]`).click());
  };
  await openIcon('文件空间');
  const filesWin = document.querySelector('[role="region"][aria-label="文件空间"]');
  assert.ok(filesWin, 'Files window should open with role=region');
  assert.equal(document.querySelector('[role="dialog"][aria-modal="true"]'), null, 'DesktopWindow must not be a modal dialog');
  assert.match(filesWin.className, /hd-os-window-max/, 'New window should auto-maximize');

  await openIcon('控制面板');
  const settingsWin = document.querySelector('[role="region"][aria-label="控制面板"]');
  assert.ok(settingsWin, 'Settings window should open alongside Files');
  assert.ok(document.querySelector('[role="region"][aria-label="文件空间"]'), 'Both windows should coexist');

  // Minimize Settings to topbar — window stays mounted (hidden + aria-hidden)
  await act(async()=>document.querySelector('[aria-label="最小化 控制面板"]').click());
  const minimizedWin = document.querySelector('[role="region"][aria-label="控制面板"]');
  assert.ok(minimizedWin, 'Minimized window should remain mounted');
  assert.equal(minimizedWin.getAttribute('aria-hidden'), 'true');
  assert.equal(minimizedWin.hasAttribute('hidden'), true);
  assert.ok(document.querySelector('[title="控制面板"]'), 'Minimized tab should stay in taskbar');
});

test('desktop icon right-click removes shortcut and main menu right-click adds it back', async()=>{
  const target = document.querySelector('[title="打开运行日志"]');
  assert.ok(target, 'Logs icon should be on desktop initially');
  await act(async()=>target.dispatchEvent(new window.MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:120,clientY:200})));
  await act(async()=>[...document.querySelectorAll('[role="menuitem"]')].find(b=>b.textContent==='删除快捷方式').click());
  assert.equal(document.querySelector('[title="打开运行日志"]'), null, 'Logs icon should be removed from desktop');

  await act(async()=>document.querySelector('[aria-label="主菜单"]').click());
  const menuItem = [...document.querySelectorAll('[aria-label="主菜单"] button')].find(b=>b.textContent==='运行日志');
  assert.ok(menuItem, 'Logs should still exist inside Main Menu');
  await act(async()=>menuItem.dispatchEvent(new window.MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:160,clientY:220})));
  await act(async()=>[...document.querySelectorAll('[role="menuitem"]')].find(b=>b.textContent==='添加到桌面').click());
  assert.ok(document.querySelector('[title="打开运行日志"]'), 'Logs icon should return to desktop');
});
