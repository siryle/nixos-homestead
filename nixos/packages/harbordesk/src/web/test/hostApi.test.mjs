import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve(import.meta.dirname, '..');

test('host views use renamed labels and clean title without export NixOS snippet button', () => {
  const indexHtml = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
  assert.doesNotMatch(indexHtml, /Debian NAS/);
  assert.match(indexHtml, /HarborDesk · NAS 工作台/);

  const appLabels = fs.readFileSync(path.join(root, 'src/components/desktop/desktopApps.tsx'), 'utf8');
  assert.doesNotMatch(appLabels, /反向代理/);
  assert.match(appLabels, /文件共享/);
  assert.doesNotMatch(appLabels, /最近访问/);
  assert.doesNotMatch(appLabels, /网关与反代/);
  assert.doesNotMatch(appLabels, /SMB 共享/);

  const smbView = fs.readFileSync(path.join(root, 'src/components/SmbView.tsx'), 'utf8');
  assert.match(smbView, /文件 \{sh\.createMask\} · 目录 \{sh\.directoryMask\}/);
  assert.doesNotMatch(smbView, /SMB 共享管理/);
  assert.doesNotMatch(smbView, /导出 NixOS/);

  const diskView = fs.readFileSync(path.join(root, 'src/components/DisksView.tsx'), 'utf8');
  assert.match(diskView, /同时添加为文件空间挂载卷/);
  assert.match(diskView, /同时开启局域网文件共享/);
  assert.match(diskView, /mergerfs 联合存储池/);
  assert.doesNotMatch(diskView, /导出 NixOS/);
  assert.doesNotMatch(diskView, /RAID/);

  const netView = fs.readFileSync(path.join(root, 'src/components/NetworkView.tsx'), 'utf8');
  assert.match(netView, /useVisibilityPoll/);
  assert.match(netView, /inFlightRef/);
  assert.match(netView, /扫描连接/);
  assert.match(netView, /删除配置/);
});
