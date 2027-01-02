export type PageId =
  | 'files'
  | 'recent'
  | 'starred'
  | 'shares'
  | 'trash'
  | 'stacks'
  | 'scripts'
  | 'terminal'
  | 'tasks'
  | 'logs'
  | 'smb'
  | 'network'
  | 'resources'
  | 'disks'
  | 'usbcopy'
  | 'backup'
  | 'ups'
  | 'settings';

export type MountId = string;

export type ThemeMode = 'light' | 'dark' | 'system';

export interface AuthUser {
  id: number;
  username: string;
  role: 'admin' | 'user' | string;
}

export interface EngineStatus {
  name: string;
  configured: boolean;
  healthy: boolean;
  demo: boolean;
  mode: string;
  detail?: string;
}

export interface SystemStatus {
  app: string;
  version: string;
  mode: string;
  demo: boolean;
  hostname: string;
  os: string;
  arch: string;
  goVersion: string;
  dataDir: string;
  stacksDir: string;
  webHost?: string;
  webPort?: string;
  database?: string;
  authMode?: string;
  ffmpeg: boolean;
  time: string;
  services: Record<string, EngineStatus>;
}

export interface DemoFile {
  id: string;
  mount: MountId;
  folder: string;
  name: string;
  kind:
    | 'dir'
    | 'img'
    | 'vid'
    | 'yaml'
    | 'json'
    | 'env'
    | 'md'
    | 'text'
    | 'file'
    | 'audio'
    | 'pdf'
    | 'archive'
    | 'dxf'
    | 'vsdx'
    | 'docx'
    | 'xlsx'
    | 'pptx';
  cat: 'dir' | 'img' | 'vid' | 'code' | 'audio' | 'pdf' | 'archive';
  size: string;
  sizeBytes?: number;
  modifiedAt?: string;
  createdAt?: string;
  accessAt?: string;
  thumbUrl?: string;
  mtime: string;
  perm: string;
  mode?: string;
  owner?: string;
  group?: string;
  starred?: boolean;
  stackRef?: string;
  content?: string;
  rawUrl?: string;
  downloadUrl?: string;
  webdavUrl?: string;
  relPath?: string;
}

export interface DemoShare {
  label?: string;
  paused?: boolean; views?: number; downloads?: number; maxDownloads?: number; expiresAt?: string;
  id: string;
  name: string;
  code: string;
  expiry: string;
  mode: string;
  url: string;
}

export interface DemoTrashItem {
  originalPath?: string;
  bytes?: number;
  id: string;
  name: string;
  mount: string;
  size: string;
  deleted: string;
}

export interface DemoStack {
  name: string;
  status: 'running' | 'partial' | 'stopped' | 'inactive';
  services: string;
  cpu: string;
  mem: string;
  port: number;
  hasUpdate?: boolean;
  blacklisted?: boolean;
  desc: string;
  tint: string;
  composeYaml: string;
  envText: string;
}

export interface DemoImage {
  id: string;
  repository: string;
  tag: string;
  sizeMb: number;
  inUse: boolean;
}

export interface DemoVolume {
  name: string;
  driver: string;
  inUse: boolean;
}

export interface DemoNetwork {
  id: string;
  name: string;
  driver: string;
  subnet: string;
  gateway?: string;
  ipRange?: string;
  mode?: 'range' | 'dynamic';
  dynamicCidrs?: string[];
  parent?: string;
  hostAccess?: boolean;
  shimName?: string;
  containers: number;
}

export interface MacvlanParentOption {
  name: string;
  driver?: string;
  mac?: string;
  speedMbps?: number;
  state: string;
  ipv4?: string;
  subnet?: string;
  gateway?: string;
  suggestedIpRange?: string;
  defaultRoute?: boolean;
  shimName: string;
}

export interface DemoRegistryAccount {
  server: string;
  platform: string;
  username: string;
}

export interface DemoAutomation {
  hostLabel: string;
  backupSchedule: string;
  updateCheckSchedule: string;
  autoUpdateSchedule: string;
  blacklist: string[];
}

export interface DemoMount {
  id: string;
  name: string;
  type: 'local' | 'pan115' | 'smb';
  path: string;
  access: 'rw' | 'ro' | '302';
  note: string;
  slug?: string;
  disk?: { id?: string; total: number; used: number; free: number };
  config115?: { cookie?: string; rootCid: string; redirect302: boolean };
  configSmb?: {
    host: string;
    port: number;
    share: string;
    username: string;
    password?: string;
    domain: string;
    basePath: string;
  };
}

export interface DemoSnapshot {
  demo: boolean;
  workspace?: LiveWorkspace;
  containers?: LiveContainer[];
  files: DemoFile[];
  shares: DemoShare[];
  trash: DemoTrashItem[];
  stacks: DemoStack[];
  images: DemoImage[];
  volumes: DemoVolume[];
  networks: DemoNetwork[];
  unusedVols: string[];
  registries: DemoRegistryAccount[];
  automation: DemoAutomation;
  mounts: DemoMount[];
}

export interface LiveContainer {
  id: string;
  name: string;
  image: string;
  stack: string;
  service?: string;
  state: string;
  status: string;
  ports: string;
  portMappings: {
    hostPort: string;
    containerPort: string;
    protocol: string;
    localOnly: boolean;
    hostIp?: string;
    ambiguous?: boolean;
  }[];
  networks?: {
    name: string;
    driver?: string;
    ipAddress?: string;
    prefixLen?: number;
    gateway?: string;
  }[];
  cpu: number | null;
  memory: number | null;
}
export interface LiveTask {
  id: string;
  title: string;
  status: string;
  output?: string;
  createdAt: string;
  finishedAt?: string;
}

export interface LiveBackup {
  id: string;
  name: string;
  kind: string;
  size: number;
  createdAt: string;
  stacks?: number;
  volume?: string;
  skipped?: string[];
  encrypted?: boolean;
  hot?: boolean;
  excludedMounts?: string[];
  sha256: string;
}
export interface LiveWorkspace {
  hostIp?: string;
  info: {
    name: string;
    version: string;
    os: string;
    arch: string;
    cpus: number;
    totalMemory: number;
    usedMemory?: number;
    cpu?: number;
    connected: boolean;
    error?: string;
    uptime?: string;
  };
  backups: LiveBackup[];
  events: {
    id: string;
    title: string;
    detail: string;
    kind: string;
    at: string;
  }[];
  updates: {
    checkedAt: string | null;
    updates: Record<string, boolean>;
    errors: Record<string, string>;
  };
  settings: DemoAutomation & {
    lastScheduledBackup?: string;
    lastScheduledUpdateCheck?: string;
    lastScheduledAutoUpdate?: string;
  };
}

export interface FanInfo {
  label: string;
  rpm: number;
}

export interface DiskInfo {
  device: string;
  model: string;
  kind?: string;
  sizeBytes?: number;
  tempC?: number | null;
}

export interface HardwareInfo {
  cpuCores?: number;
  cpuThreads?: number;
  cpuModel?: string;
  cpuTempC?: number | null;
  fans?: FanInfo[];
  disks?: DiskInfo[];
  demo?: boolean;
}
