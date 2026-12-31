import { useId, type ReactNode } from 'react';
import type { PageId } from '../../types';

export interface DesktopAppDef {
  id: PageId;
  name: string;
  keywords: string;
  group: 'core' | 'sys';
  desktop?: boolean;
  adminOnly?: boolean;
  hideInDemo?: boolean;
}

export const DESKTOP_APPS: DesktopAppDef[] = [
  // Column 1 (top -> bottom)
  {
    id: 'settings',
    name: '控制面板',
    keywords: 'settings 用户 权限 备份 主题',
    group: 'sys',
    desktop: true,
  },
  {
    id: 'files',
    name: '文件空间',
    keywords: 'files fileshelf 全部文件 星标收藏 外链分享 回收站 挂载 115 smb webdav',
    group: 'core',
    desktop: true,
  },
  {
    id: 'stacks',
    name: '容器与栈',
    keywords: 'docker compose stackpier containers images volumes 镜像仓库 维护 栈备份 定时',
    group: 'core',
    desktop: true,
    adminOnly: true,
  },
  {
    id: 'smb',
    name: '文件共享',
    keywords: 'smb samba cifs 局域网 共享',
    group: 'core',
    desktop: true,
    adminOnly: true,
  },
  {id:'resources',name:'资源监控',keywords:'CPU 温度 风扇 资源 监控 进程 流量 IOPS',group:'sys',desktop:true,adminOnly:true},
  // Column 2 (top -> bottom)
  {
    id: 'disks',
    name: '磁盘管理',
    keywords: 'disk smart nvme hdd raid 存储',
    group: 'sys',
    desktop: true,
    adminOnly: true,
  },
  {
    id: 'usbcopy',
    name: 'USB 拷贝',
    keywords: 'usb copy sync mirror 拷贝 同步 移动硬盘 u盘 外接 弹出',
    group: 'sys',
    desktop: true,
    adminOnly: true,
    hideInDemo: true,
  },
  {
    id: 'backup',
    name: '数据备份',
    keywords: 'backup restic rclone usb snapshot restore 备份 快照 恢复 云端',
    group: 'sys',
    desktop: true,
    adminOnly: true,
    hideInDemo: true,
  },
  {
    id: 'ups',
    name: 'UPS 保护',
    keywords: 'ups nut battery power shutdown 电源 电池 断电 自动关机',
    group: 'sys',
    desktop: true,
    adminOnly: true,
  },
  {
    id: 'network',
    name: '网络管理',
    keywords: 'network nic ipv4 ipv6 端口 openwrt 管理端口',
    group: 'sys',
    desktop: true,
    adminOnly: true,
  },
  {
    id: 'scripts',
    name: '用户脚本',
    keywords: 'script cron 定时 脚本 自动化',
    group: 'core',
    desktop: true,
    adminOnly: true,
  },
  {
    id: 'terminal',
    name: '本地终端',
    keywords: 'terminal ssh shell tty xterm 命令行',
    group: 'sys',
    desktop: true,
    adminOnly: true,
  },
  {
    id: 'logs',
    name: '运行日志',
    keywords: 'logs journal audit 日志 审计',
    group: 'sys',
    desktop: true,
    adminOnly: true,
  },
  // Extra launcher apps (visible in Main Menu & shortcuts)
  {
    id: 'tasks',
    name: '任务中心',
    keywords: 'tasks queue progress 任务 进度',
    group: 'sys',
    desktop: false,
    hideInDemo: true,
  },
];

export function getAppDef(id: PageId): DesktopAppDef {
  return (
    DESKTOP_APPS.find((a) => a.id === id) ?? {
      id,
      name: '文件空间',
      keywords: '',
      group: 'core',
    }
  );
}

export function visibleAppsFor(isAdmin: boolean, isDemo: boolean): DesktopAppDef[] {
  return DESKTOP_APPS.filter((a) => {
    if (a.adminOnly && !isAdmin) return false;
    if (a.hideInDemo && isDemo) return false;
    return true;
  });
}

function Squircle({
  top,
  bot,
  rim = 'rgba(255,255,255,0.34)',
  className = 'w-full h-full block',
  children,
}: {
  top: string;
  bot: string;
  rim?: string;
  className?: string;
  children: ReactNode;
}) {
  const uid = useId().replace(/:/g, '');
  const gId = `hdg_${uid}`;
  const sId = `hds_${uid}`;
  return (
    <svg viewBox="0 0 44 44" fill="none" className={className} aria-hidden="true">
      <defs>
        <linearGradient id={gId} x1="4" y1="2" x2="40" y2="42" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor={top} />
          <stop offset="100%" stopColor={bot} />
        </linearGradient>
        <linearGradient id={sId} x1="22" y1="2" x2="22" y2="23" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#FFFFFF" stopOpacity="0.30" />
          <stop offset="100%" stopColor="#FFFFFF" stopOpacity="0" />
        </linearGradient>
      </defs>
      <rect x="2" y="2" width="40" height="40" rx="10.5" fill={`url(#${gId})`} />
      <rect x="2" y="2" width="40" height="21" rx="10.5" fill={`url(#${sId})`} />
      <rect x="2.5" y="2.5" width="39" height="39" rx="10" stroke={rim} strokeWidth="0.9" />
      {children}
    </svg>
  );
}

export function DesktopAppIcon({
  id,
  className = 'w-full h-full block',
}: {
  id: PageId;
  className?: string;
}) {
  switch (id) {
    case 'settings':
      return (
        <Squircle top="#8B9BB4" bot="#46546C" className={className}>
          <rect x="11" y="12.5" width="22" height="5" rx="2.5" fill="#fff" fillOpacity="0.28" />
          <rect x="11" y="20" width="22" height="5" rx="2.5" fill="#fff" fillOpacity="0.28" />
          <rect x="11" y="27.5" width="22" height="5" rx="2.5" fill="#fff" fillOpacity="0.28" />
          <circle cx="17" cy="15" r="3.4" fill="#fff" />
          <circle cx="27" cy="22.5" r="3.4" fill="#fff" />
          <circle cx="20" cy="30" r="3.4" fill="#fff" />
        </Squircle>
      );
    case 'files':
    case 'recent':
      return (
        <Squircle top="#60A5FA" bot="#1D4ED8" className={className}>
          <path
            d="M10 15.5a3.5 3.5 0 0 1 3.5-3.5h5.2l2.6 2.8h9.2a3.5 3.5 0 0 1 3.5 3.5v10.2a3.5 3.5 0 0 1-3.5 3.5h-17a3.5 3.5 0 0 1-3.5-3.5v-13Z"
            fill="#93C5FD"
            fillOpacity="0.85"
          />
          <rect x="10" y="17.5" width="24" height="14.5" rx="3.4" fill="#FFFFFF" fillOpacity="0.95" />
          <rect x="14" y="21.5" width="16" height="2" rx="1" fill="#3B82F6" fillOpacity="0.35" />
        </Squircle>
      );
    case 'starred':
      return (
        <Squircle top="#FBBF24" bot="#D97706" className={className}>
          <path
            d="m22 10.5 3.3 6.7 7.4 1.1-5.35 5.2 1.26 7.4L22 27.4l-6.61 3.5 1.26-7.4-5.35-5.2 7.4-1.1L22 10.5Z"
            fill="#fff"
            fillOpacity="0.95"
          />
        </Squircle>
      );
    case 'stacks':
      return (
        <Squircle top="#38BDF8" bot="#0F4C81" className={className}>
          <path
            d="M22 9.5 33 15.8v12.4L22 34.5 11 28.2V15.8L22 9.5Z"
            fill="#fff"
            fillOpacity="0.20"
            stroke="#fff"
            strokeWidth="1.6"
            strokeLinejoin="round"
          />
          <path
            d="m11 15.8 11 6.3 11-6.3M22 22.1v12.4"
            stroke="#fff"
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <path d="M22 9.5 33 15.8l-11 6.3-11-6.3 11-6.3Z" fill="#fff" fillOpacity="0.38" />
        </Squircle>
      );
    case 'smb':
      return (
        <Squircle top="#2DD4BF" bot="#0E7490" className={className}>
          <path
            d="M10.5 16a3 3 0 0 1 3-3h4.5l2 2.4h10.5a3 3 0 0 1 3 3V27a3 3 0 0 1-3 3h-17a3 3 0 0 1-3-3V16Z"
            fill="#fff"
            fillOpacity="0.92"
          />
          <circle cx="17.5" cy="23.2" r="1.9" fill="#0E7490" />
          <circle cx="26" cy="20.4" r="1.9" fill="#0E7490" />
          <circle cx="26" cy="26" r="1.9" fill="#0E7490" />
          <path d="M19.2 22.5 24.4 20.9M19.2 23.9l5.2 1.6" stroke="#0E7490" strokeWidth="1.35" strokeLinecap="round" />
        </Squircle>
      );
    case 'shares':
      return (
        <Squircle top="#A78BFA" bot="#6D28D9" className={className}>
          <path
            d="M18.2 25.8a4.5 4.5 0 0 1 0-6.4l2.8-2.8a4.5 4.5 0 0 1 6.4 6.4l-1.4 1.4M25.8 18.2a4.5 4.5 0 0 1 0 6.4L23 27.4a4.5 4.5 0 0 1-6.4-6.4l1.4-1.4"
            stroke="#fff"
            strokeWidth="2.5"
            strokeLinecap="round"
          />
        </Squircle>
      );
    case 'resources':
      return <Squircle top="#38bdf8" bot="#115e59" className={className}>
        <path d="M7 23h7l4-10 7 18 4-11 3 3h5" fill="none" stroke="white" strokeWidth="2.6" strokeLinejoin="round" strokeLinecap="round"/>
      </Squircle>;
    case 'disks':
      return (
        <Squircle top="#E2E8F0" bot="#94A3B8" rim="rgba(255,255,255,0.62)" className={className}>
          <rect
            x="11"
            y="9.5"
            width="22"
            height="25"
            rx="4.5"
            fill="#1E293B"
            fillOpacity="0.14"
            stroke="#fff"
            strokeWidth="1.1"
          />
          <circle cx="22" cy="19.5" r="7.2" fill="#334155" />
          <circle cx="22" cy="19.5" r="2.7" fill="#E2E8F0" />
          <rect x="14.5" y="29.5" width="15" height="2.4" rx="1.2" fill="#334155" fillOpacity="0.45" />
          <circle cx="16.5" cy="30.7" r="1.1" fill="#10B981" />
        </Squircle>
      );
    case 'usbcopy':
      return (
        <Squircle top="#22D3EE" bot="#0369A1" rim="rgba(255,255,255,0.44)" className={className}>
          <rect x="16" y="8.8" width="12" height="7" rx="1.8" fill="#E0F2FE" fillOpacity="0.92" />
          <rect x="18.6" y="10.8" width="2.2" height="2.6" rx="0.6" fill="#0369A1" />
          <rect x="23.2" y="10.8" width="2.2" height="2.6" rx="0.6" fill="#0369A1" />
          <rect x="13" y="15.2" width="18" height="19.5" rx="4.2" fill="#FFFFFF" fillOpacity="0.96" />
          <path
            d="M17.2 22.8h9.2l-2.3-2.3M26.8 27.4h-9.2l2.3 2.3"
            stroke="#0284C7"
            strokeWidth="2.1"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </Squircle>
      );
    case 'backup':
      return (
        <Squircle top="#34D399" bot="#047857" className={className}>
          <rect x="11" y="11" width="22" height="7" rx="2.5" fill="#fff" fillOpacity="0.92" />
          <path d="M13 18h18v12a3 3 0 0 1-3 3H16a3 3 0 0 1-3-3V18Z" fill="#fff" fillOpacity="0.28" stroke="#fff" strokeWidth="1.4" strokeLinejoin="round" />
          <path d="M18.5 23.5h7" stroke="#fff" strokeWidth="2.1" strokeLinecap="round" />
          <path d="M22 20.5v6.5" stroke="#fff" strokeWidth="1.8" strokeLinecap="round" strokeOpacity="0.9" />
          <path d="m19.5 25 2.5 2.4 2.5-2.4" stroke="#fff" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
        </Squircle>
      );
    case 'ups':
      return (
        <Squircle top="#FBBF24" bot="#B45309" className={className}>
          <rect x="11.5" y="15" width="19" height="14" rx="3" fill="#fff" fillOpacity="0.25" stroke="#fff" strokeWidth="1.7" />
          <rect x="30.5" y="19" width="2.8" height="6" rx="1.2" fill="#fff" fillOpacity="0.92" />
          <path d="M22.2 17.4 17.5 22.8h3.7l-1.4 4.2 5-5.6h-3.7l1.1-4Z" fill="#fff" />
        </Squircle>
      );
    case 'network':
      return (
        <Squircle top="#38BDF8" bot="#0284C7" className={className}>
          <circle cx="22" cy="13.5" r="3.2" fill="#fff" />
          <circle cx="14" cy="28" r="3.2" fill="#fff" />
          <circle cx="30" cy="28" r="3.2" fill="#fff" />
          <path
            d="M20.4 16.3 15.6 25.1M23.6 16.3l4.8 8.8M17.2 28h9.6"
            stroke="#fff"
            strokeWidth="2"
            strokeLinecap="round"
            strokeOpacity="0.85"
          />
        </Squircle>
      );
    case 'scripts':
      return (
        <Squircle top="#FB923C" bot="#C2410C" className={className}>
          <rect x="11.5" y="10" width="21" height="24" rx="4" fill="#fff" fillOpacity="0.94" />
          <rect x="15.5" y="15.5" width="13" height="2.2" rx="1.1" fill="#EA580C" />
          <rect x="15.5" y="20.6" width="9" height="2.2" rx="1.1" fill="#FDBA74" />
          <rect x="15.5" y="25.7" width="11.5" height="2.2" rx="1.1" fill="#FDBA74" />
        </Squircle>
      );
    case 'terminal':
      return (
        <Squircle top="#334155" bot="#0F172A" rim="rgba(255,255,255,0.22)" className={className}>
          <path
            d="m13.5 16.5 5.5 4.8-5.5 4.7"
            stroke="#6EE7B7"
            strokeWidth="2.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <rect x="21" y="24" width="9.5" height="2.4" rx="1.2" fill="#93C5FD" />
        </Squircle>
      );
    case 'logs':
      return (
        <Squircle top="#38BDF8" bot="#1E3A8A" className={className}>
          <rect x="11.5" y="10" width="21" height="24" rx="4" fill="#fff" fillOpacity="0.94" />
          <rect x="15.5" y="15.5" width="13" height="2.1" rx="1" fill="#2563EB" />
          <rect x="15.5" y="20.5" width="10" height="2.1" rx="1" fill="#60A5FA" />
          <rect x="15.5" y="25.5" width="12" height="2.1" rx="1" fill="#94A3B8" />
        </Squircle>
      );
    case 'trash':
      return (
        <Squircle top="#CBD5E1" bot="#64748B" rim="rgba(255,255,255,0.48)" className={className}>
          <rect x="14.5" y="16" width="15" height="16.5" rx="3" fill="#fff" fillOpacity="0.9" />
          <rect x="12.5" y="12.8" width="19" height="2.6" rx="1.3" fill="#fff" />
          <rect x="18.2" y="10.2" width="7.6" height="2.2" rx="1.1" fill="#fff" fillOpacity="0.85" />
          <path
            d="M18.8 19.8v8.8M22 19.8v8.8M25.2 19.8v8.8"
            stroke="#64748B"
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeOpacity="0.55"
          />
        </Squircle>
      );
    case 'tasks':
      return (
        <Squircle top="#6366F1" bot="#3730A3" className={className}>
          <circle cx="15" cy="15.5" r="1.8" fill="#fff" />
          <rect x="19.5" y="14.3" width="11" height="2.4" rx="1.2" fill="#fff" fillOpacity="0.92" />
          <circle cx="15" cy="22" r="1.8" fill="#A5B4FC" />
          <rect x="19.5" y="20.8" width="11" height="2.4" rx="1.2" fill="#fff" fillOpacity="0.72" />
          <circle cx="15" cy="28.5" r="1.8" fill="#6EE7B7" />
          <rect x="19.5" y="27.3" width="8" height="2.4" rx="1.2" fill="#fff" fillOpacity="0.72" />
        </Squircle>
      );
  }
}
