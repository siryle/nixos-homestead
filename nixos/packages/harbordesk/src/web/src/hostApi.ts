import { request } from './api';

export interface HostCapabilities {
  helperConnected: boolean;
  socketPath: string;
  stateDir: string;
  platform: string;
  tools: Record<string, boolean>;
  notes?: string[];
  demo?: boolean;
}

export interface HostSMBGlobal {
  workgroup: string;
  interfaces: string[];
  minProtocol: string;
  smbEncrypt: string;
}

export interface HostSMBShare {
  name: string;
  path: string;
  readOnly: boolean;
  browseable: boolean;
  validUsers: string[];
  createMask: string;
  directoryMask: string;
  comment?: string;
  sessions?: number;
}

export interface HostSMBUser {
  username: string;
  enabled: boolean;
}

export interface HostSMBSession {
  pid: string;
  username: string;
  group?: string;
  machine: string;
  share?: string;
  protocol: string;
  encrypt?: string;
  locks: number;
}

export interface HostSMBStatus {
  serviceActive: boolean;
  serviceUnit: string;
  configPath: string;
  managed: boolean;
  testparmOk: boolean;
  testparmError?: string;
  hostAddress?: string;
  config: {
    global: HostSMBGlobal;
    shares: HostSMBShare[];
  };
  users: HostSMBUser[];
  sessions: HostSMBSession[];
  notice?: string;
}

export interface HostNetInterface {
  name: string;
  kind: 'ethernet' | 'wireless' | 'bridge' | 'loopback' | 'virtual' | string;
  state: string;
  mac?: string;
  mtu?: number;
  speedMbps?: number;
  driver?: string;
  ipv4: string[];
  ipv6: string[];
  connection?: string;
  savedConnection?: string;
  nmState?: string;
  active?: boolean;
  carrier?: boolean;
  ipv4Method?: string;
  ipv6Method?: string;
  gateway?: string;
  dns?: string[];
  managed: boolean;
  defaultRoute?: boolean;
}

export interface HostNetTrafficPoint {
  timestamp: string;
  interface: string;
  rxBytesPerSec: number;
  txBytesPerSec: number;
}

export interface HostNetRoute {
  destination: string;
  gateway?: string;
  interface: string;
  metric?: string;
  proto?: string;
}

export interface HostNetPort {
  protocol: string;
  local: string;
  process?: string;
}

export interface HostNetRollback {
  pending: boolean;
  connection?: string;
  interface?: string;
  deadlineUnix?: number;
  remainingSec?: number;
  previousLabel?: string;
}

export interface HostNetOverview {
  manager: string;
  interfaces: HostNetInterface[];
  bridgeCount: number;
  defaultGateway?: string;
  dnsServers: string[];
  routes: HostNetRoute[];
  listeningPorts: HostNetPort[];
  rollback: HostNetRollback;
  trafficHistory?: HostNetTrafficPoint[];
  wifiEnabled?: boolean;
  helperConnected: boolean;
}

export interface HostWifiNetwork {
  ssid: string;
  signal: number;
  security?: string;
  inUse: boolean;
}

export interface HostWifiScanResult {
  interface: string;
  networks: HostWifiNetwork[];
}

export interface HostNetDiagResult {
  kind: string;
  target: string;
  ok: boolean;
  output: string;
  latency?: string;
}

export interface HostDiskPartition {
  name: string;
  path: string;
  sizeBytes: number;
  fsType?: string;
  label?: string;
  uuid?: string;
  mountPoint?: string;
  managed?: boolean;
  protected?: boolean;
  protectWhy?: string;
}

export interface HostSMARTAttribute {
  id: number;
  name: string;
  raw: string;
  value?: number;
  worst?: number;
  threshold?: number;
}

export interface HostSMARTDetail {
  device: string;
  available: boolean;
  standby?: boolean;
  health?: string;
  model?: string;
  serial?: string;
  protocol?: string;
  tempC?: number | null;
  powerOnHours?: number | null;
  percentUsed?: number | null;
  mediaErrors?: number | null;
  reallocated?: number | null;
  attributes?: HostSMARTAttribute[];
  selfTestStatus?: string;
  error?: string;
}

export interface HostDiskDevice {
  name: string;
  path: string;
  model: string;
  serial?: string;
  kind: string;
  sizeBytes: number;
  tempC?: number | null;
  health?: string;
  powerOnHours?: number | null;
  percentUsed?: number | null;
  standby?: boolean;
  protected: boolean;
  protectReason?: string;
  idle: boolean;
  partitions: HostDiskPartition[];
  managedMountIds?: string[];
}

export interface HostManagedMount {
  id: string;
  name: string;
  deviceUuid: string;
  partPath?: string;
  diskName?: string;
  fsType: string;
  label?: string;
  mountPoint: string;
  options: string;
  mounted: boolean;
  totalBytes?: number;
  usedBytes?: number;
  createdAt: string;
}

export interface HostMergerFSPool {
  id: string;
  name: string;
  branches: string[];
  mountPoint: string;
  createPolicy: string;
  minFreeSpace: string;
  options: string;
  mounted: boolean;
  totalBytes?: number;
  usedBytes?: number;
  createdAt: string;
}

export interface HostDiskOverview {
  disks: HostDiskDevice[];
  managedMounts: HostManagedMount[];
  mergerfsPools?: HostMergerFSPool[];
  smartctlReady: boolean;
  formatReady: boolean;
  mergerfsReady?: boolean;
  helperConnected: boolean;
  supportedFs: string[];
  notice?: string;
}

export interface HostDiskInitPlan {
  instance: string;
  device: string;
  model?: string;
  serial?: string;
  sizeBytes: number;
  fsType: string;
  label?: string;
  mountPoint: string;
  steps: string[];
}

export function fetchHostCapabilities(): Promise<HostCapabilities> {
  return request('/api/host/capabilities');
}

export function fetchSMBStatus(): Promise<HostSMBStatus> {
  return request('/api/host/smb/status');
}

export function saveSMBShare(share: HostSMBShare): Promise<HostSMBStatus> {
  return request('/api/host/smb/shares', {
    method: 'POST',
    body: JSON.stringify(share),
  });
}

export function deleteSMBShare(name: string): Promise<HostSMBStatus> {
  return request('/api/host/smb/shares/delete', {
    method: 'POST',
    body: JSON.stringify({ name }),
  });
}

export function saveSMBGlobal(global: HostSMBGlobal): Promise<HostSMBStatus> {
  return request('/api/host/smb/global', {
    method: 'PUT',
    body: JSON.stringify(global),
  });
}

export function reloadSMB(): Promise<{ reloaded?: boolean; restarted?: boolean }> {
  return request('/api/host/smb/reload', { method: 'POST' });
}

export function saveSMBUser(username: string, password: string): Promise<{ saved: boolean }> {
  return request('/api/host/smb/users', {
    method: 'POST',
    body: JSON.stringify({ username, password }),
  });
}

export function deleteSMBUser(username: string): Promise<{ deleted: boolean }> {
  return request('/api/host/smb/users/delete', {
    method: 'POST',
    body: JSON.stringify({ username }),
  });
}

export function disconnectSMBSession(pid: string): Promise<{ disconnected: boolean }> {
  return request('/api/host/smb/sessions/disconnect', {
    method: 'POST',
    body: JSON.stringify({ pid }),
  });
}

export function fetchNetworkOverview(): Promise<HostNetOverview> {
  return request('/api/host/network/overview');
}

export function applyNetworkConfig(payload: {
  connection: string;
  interface: string;
  ipv4Method: 'manual' | 'auto';
  address?: string;
  gateway?: string;
  dns?: string[];
  ipv6Method?: string;
}): Promise<HostNetRollback> {
  return request('/api/host/network/apply', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function confirmNetworkConfig(): Promise<HostNetRollback> {
  return request('/api/host/network/confirm', { method: 'POST' });
}

export function rollbackNetworkConfig(): Promise<HostNetRollback> {
  return request('/api/host/network/rollback', { method: 'POST' });
}

export function runNetworkDiag(payload: {
  kind: 'ping' | 'dns' | 'tcp';
  target: string;
  port?: number;
}): Promise<HostNetDiagResult> {
  return request('/api/host/network/diag', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function setNetworkDeviceState(
  iface: string,
  action: 'up' | 'down',
): Promise<HostNetOverview> {
  return request('/api/host/network/device', {
    method: 'POST',
    body: JSON.stringify({ interface: iface, action }),
  });
}

export function setWifiRadio(enabled: boolean): Promise<HostNetOverview> {
  return request('/api/host/network/wifi/radio', {
    method: 'POST',
    body: JSON.stringify({ enabled }),
  });
}

export function scanWifiNetworks(iface: string): Promise<HostWifiScanResult> {
  return request(`/api/host/network/wifi/scan?interface=${encodeURIComponent(iface)}`);
}

export function connectWifiNetwork(payload: {
  interface: string;
  ssid: string;
  password?: string;
}): Promise<HostNetOverview> {
  return request('/api/host/network/wifi/connect', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function disconnectWifiNetwork(iface: string): Promise<HostNetOverview> {
  return request('/api/host/network/wifi/disconnect', {
    method: 'POST',
    body: JSON.stringify({ interface: iface }),
  });
}

export function deleteNetworkConnection(connection: string): Promise<HostNetOverview> {
  return request('/api/host/network/connection/delete', {
    method: 'POST',
    body: JSON.stringify({ connection }),
  });
}

export function fetchDisksOverview(): Promise<HostDiskOverview> {
  return request('/api/host/disks/overview');
}

export function fetchDiskSMART(device: string): Promise<HostSMARTDetail> {
  return request(`/api/host/disks/smart?device=${encodeURIComponent(device)}`);
}

export function startDiskSelfTest(device: string, mode: 'short' | 'long'): Promise<{ output: string }> {
  return request('/api/host/disks/selftest', {
    method: 'POST',
    body: JSON.stringify({ device, mode }),
  });
}

export function initDiskDryRun(payload: {
  device: string;
  fsType: 'ext4' | 'xfs';
  label?: string;
  mountPoint: string;
}): Promise<HostDiskInitPlan> {
  return request('/api/host/disks/init', {
    method: 'POST',
    body: JSON.stringify({ ...payload, dryRun: true }),
  });
}

export function initDiskExecute(payload: {
  instance: string;
  device: string;
  fsType: 'ext4' | 'xfs';
  label?: string;
  mountPoint: string;
  confirmName: string;
}): Promise<{ mount: HostManagedMount; output: string }> {
  return request('/api/host/disks/init', {
    method: 'POST',
    body: JSON.stringify({ ...payload, dryRun: false }),
  });
}

export function mountManagedDisk(id: string): Promise<HostManagedMount> {
  return request('/api/host/disks/mount', {
    method: 'POST',
    body: JSON.stringify({ id }),
  });
}

export function unmountManagedDisk(id: string, remove = false): Promise<{ unmounted: boolean }> {
  return request('/api/host/disks/unmount', {
    method: 'POST',
    body: JSON.stringify({ id, remove }),
  });
}

export function saveMergerFSPool(payload: {
  id?: string;
  branches: string[];
  mountPoint: string;
  createPolicy: string;
  minFreeSpace?: string;
  mountNow: boolean;
}): Promise<HostMergerFSPool> {
  return request('/api/host/disks/mergerfs/save', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function mountMergerFSPool(id: string): Promise<HostMergerFSPool> {
  return request('/api/host/disks/mergerfs/mount', {
    method: 'POST',
    body: JSON.stringify({ id }),
  });
}

export function unmountMergerFSPool(id: string, remove = false): Promise<{ unmounted: boolean }> {
  return request('/api/host/disks/mergerfs/unmount', {
    method: 'POST',
    body: JSON.stringify({ id, remove }),
  });
}

// ---- NixOS System / Generations / Power ----

export interface HostSystemGitInfo {
  isRepo: boolean;
  branch?: string;
  commit?: string;
  commitDate?: string;
  lastMessage?: string;
  remoteUrl?: string;
  dirty: boolean;
  changedFiles?: string[];
}

export interface HostSystemGeneration {
  number: number;
  date: string;
  nixosVersion?: string;
  kernelVersion?: string;
  configRev?: string;
  current: boolean;
  storePath?: string;
}

export interface HostSystemJobState {
  id?: string;
  mode?: string;
  status: 'idle' | 'running' | 'success' | 'error';
  stage?: string;
  startedAt?: string;
  finishedAt?: string;
  exitCode?: number;
  error?: string;
  targetGen?: number;
  resultPath?: string;
  diffSummary?: string;
  preflightWarnings?: string[];
  logTail?: string[];
  unit?: string;
}

export interface HostSystemPowerState {
  pending: boolean;
  action?: 'reboot' | 'poweroff';
  executeAtUnix?: number;
  remainingSec?: number;
}

export interface HostSystemFlakeInfo {
  nixpkgsUrl?: string;
  mode?: 'channel' | 'pinned' | 'unknown';
  channel?: string;
  lockedRev?: string;
  lockedDate?: string;
  stateVersion?: string;
}

export interface HostSystemOverview {
  hostname: string;
  nixosVersion?: string;
  kernelVersion?: string;
  uptimeSec: number;
  activeGen: number;
  rootTotalBytes: number;
  rootUsedBytes: number;
  rootFreeBytes: number;
  flakeRoot: string;
  flakeAttr: string;
  flake?: HostSystemFlakeInfo;
  git: HostSystemGitInfo;
  generations: HostSystemGeneration[];
  job: HostSystemJobState;
  power: HostSystemPowerState;
  tools: Record<string, boolean>;
  helperConnected: boolean;
  actionReady: boolean;
  notice?: string;
}

export interface HostSystemDiffResult {
  from: number;
  to: number;
  fromPath: string;
  toPath: string;
  tool: string;
  output: string;
}

export type HostUpgradeMode =
  | 'pull'
  | 'update'
  | 'build'
  | 'pull_build'
  | 'pull_switch'
  | 'update_switch'
  | 'switch'
  | 'set_channel_build'
  | 'set_channel';

export function fetchSystemOverview(signal?: AbortSignal): Promise<HostSystemOverview> {
  return request('/api/host/system/overview', { signal });
}

export function fetchSystemJob(signal?: AbortSignal): Promise<HostSystemJobState> {
  return request('/api/host/system/job', { signal });
}

export function startSystemUpgrade(
  mode: HostUpgradeMode,
  confirm?: string,
  channel?: string,
): Promise<HostSystemJobState> {
  return request('/api/host/system/upgrade', {
    method: 'POST',
    body: JSON.stringify({ mode, confirm, ...(channel ? { channel } : {}) }),
  });
}

export function diffSystemGenerations(
  from: number,
  to = 0,
  signal?: AbortSignal,
): Promise<HostSystemDiffResult> {
  return request('/api/host/system/generations/diff', {
    method: 'POST',
    signal,
    body: JSON.stringify({ from, to }),
  });
}

export function startSystemRollback(
  generation: number,
  confirm: string,
): Promise<HostSystemJobState> {
  return request('/api/host/system/rollback', {
    method: 'POST',
    body: JSON.stringify({ generation, confirm }),
  });
}

export function startSystemGC(
  olderThanDays: number,
  confirm: string,
): Promise<HostSystemJobState> {
  return request('/api/host/system/gc', {
    method: 'POST',
    body: JSON.stringify({ olderThanDays, confirm }),
  });
}

export function sendSystemPower(
  action: 'reboot' | 'poweroff' | 'cancel',
  confirm?: string,
): Promise<HostSystemPowerState> {
  return request('/api/host/system/power', {
    method: 'POST',
    body: JSON.stringify({ action, confirm }),
  });
}
