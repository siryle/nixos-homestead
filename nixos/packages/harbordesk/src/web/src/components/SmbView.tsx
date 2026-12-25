import { useCallback, useEffect, useState } from 'react';
import {
  FolderCog,
  KeyRound,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
  Users,
  Wifi,
} from 'lucide-react';
import {
  deleteSMBShare,
  deleteSMBUser,
  disconnectSMBSession,
  fetchHostCapabilities,
  fetchSMBStatus,
  reloadSMB,
  saveSMBGlobal,
  saveSMBShare,
  saveSMBUser,
  type HostCapabilities,
  type HostSMBShare,
  type HostSMBStatus,
} from '../hostApi';
import { WindowSidebarLayout } from './WindowSidebarLayout';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';

type SmbTab = 'shares' | 'sessions' | 'users' | 'global';

export function SmbView({ onToast }: { onToast: (msg: string) => void }) {
  const [tab, setTab] = useState<SmbTab>('shares');
  const [status, setStatus] = useState<HostSMBStatus | null>(null);
  const [caps, setCaps] = useState<HostCapabilities | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  // Share editor modal
  const [shareDraft, setShareDraft] = useState<{
    name: string;
    path: string;
    readOnly: boolean;
    browseable: boolean;
    validUsers: string;
    comment: string;
  } | null>(null);

  // User editor modal
  const [userDraft, setUserDraft] = useState<{ username: string; password: string } | null>(null);

  // Global form draft
  const [wgDraft, setWgDraft] = useState('WORKGROUP');
  const [ifacesDraft, setIfacesDraft] = useState('eno1');
  const [saving, setSaving] = useState(false);
  const [confirmState, setConfirmState] = useState<{
    title: string;
    message: string;
    label: string;
    danger?: boolean;
    onSubmit: () => Promise<void>;
  } | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [c, s] = await Promise.all([fetchHostCapabilities(), fetchSMBStatus()]);
      setCaps(c);
      setStatus(s);
      setWgDraft(s.config.global.workgroup || 'WORKGROUP');
      setIfacesDraft((s.config.global.interfaces || []).filter((x) => x !== 'lo').join(', '));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const canWrite = Boolean(caps?.helperConnected || caps?.demo);

  async function handleSaveShare(e: React.FormEvent) {
    e.preventDefault();
    if (!shareDraft) return;
    setSaving(true);
    try {
      const users = shareDraft.validUsers
        .split(/[\s,;]+/)
        .map((u) => u.trim())
        .filter(Boolean);
      const next = await saveSMBShare({
        name: shareDraft.name.trim(),
        path: shareDraft.path.trim(),
        readOnly: shareDraft.readOnly,
        browseable: shareDraft.browseable,
        validUsers: users,
        createMask: '0660',
        directoryMask: '0770',
        comment: shareDraft.comment.trim(),
      });
      setStatus(next);
      setShareDraft(null);
      onToast(`已保存文件共享 ${shareDraft.name.trim()} 并校验重载`);
    } catch (err) {
      onToast(`保存共享失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSaving(false);
    }
  }

  function handleDeleteShare(name: string) {
    setConfirmState({
      title: `删除共享 ${name}`,
      message: `确定删除文件共享 "${name}" 吗？（不会删除磁盘上的实际文件）`,
      label: '确认删除',
      danger: true,
      onSubmit: async () => {
        const next = await deleteSMBShare(name);
        setStatus(next);
        onToast(`已移除共享 ${name}`);
      },
    });
  }

  async function handleSaveGlobal(e: React.FormEvent) {
    e.preventDefault();
    const list = ifacesDraft
      .split(/[\s,;]+/)
      .map((x) => x.trim())
      .filter(Boolean);
    setSaving(true);
    try {
      const next = await saveSMBGlobal({
        workgroup: wgDraft.trim() || 'WORKGROUP',
        interfaces: list,
        minProtocol: 'SMB3',
        smbEncrypt: 'required',
      });
      setStatus(next);
      onToast('已保存全局 SMB 参数（若变更了绑定网卡，请确认防火墙 445 端口放行）');
    } catch (err) {
      onToast(`保存全局配置失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSaving(false);
    }
  }

  async function handleSaveUser(e: React.FormEvent) {
    e.preventDefault();
    if (!userDraft) return;
    setSaving(true);
    try {
      await saveSMBUser(userDraft.username.trim(), userDraft.password);
      setUserDraft(null);
      await load();
      onToast(`已保存 SMB 用户 ${userDraft.username.trim()}`);
    } catch (err) {
      onToast(`保存 SMB 用户失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSaving(false);
    }
  }

  const shares = status?.config.shares ?? [];
  const sessions = status?.sessions ?? [];
  const users = status?.users ?? [];
  const lanIfaces = (status?.config.global.interfaces ?? []).join(', ');

  const sidebarItems = [
    { id: 'shares' as const, label: '共享目录', icon: FolderCog, count: shares.length },
    { id: 'sessions' as const, label: '活跃会话', icon: Wifi, count: sessions.length },
    { id: 'users' as const, label: 'SMB 用户', icon: Users, count: users.length },
    { id: 'global' as const, label: '全局安全与绑定', icon: ShieldCheck },
  ];

  return (
    <WindowSidebarLayout
      items={sidebarItems}
      activeId={tab}
      onSelect={setTab}
      ariaLabel="文件共享导航"
    >
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 flex-wrap">
          <h1 className="hd-page-title">
            {sidebarItems.find((i) => i.id === tab)?.label ?? '文件共享'}
          </h1>
          <span
            className={`inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full text-[11px] font-medium ${
              status?.serviceActive
                ? 'bg-[var(--success-soft)] text-[var(--success)]'
                : 'bg-[var(--surface-2)] text-[var(--fg-2)]'
            }`}
          >
            <span
              className={`w-1.5 h-1.5 rounded-full ${
                status?.serviceActive ? 'bg-[var(--success)]' : 'bg-[var(--fg-3)]'
              }`}
            />
            {status?.serviceActive ? 'samba-smbd 运行中' : '未运行 / 只读'}
          </span>
          <span className="px-2 py-0.5 rounded-full text-[11px] font-medium border border-[var(--border)] bg-[var(--accent-soft)] text-[var(--accent)]">
            {canWrite ? 'Syshelper 托管' : '只读模式'}
          </span>
        </div>
        <div className="flex items-center gap-2">
          <button type="button" onClick={() => void load()} className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}>
            <RefreshCw className="w-3.5 h-3.5" /> 刷新
          </button>
          <button
            type="button"
            disabled={!canWrite}
            onClick={() =>
              void reloadSMB()
                .then(() => {
                  onToast('SMB 配置已重载');
                  return load();
                })
                .catch((err) => onToast(`重载失败：${err instanceof Error ? err.message : String(err)}`))
            }
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          >
            重载配置
          </button>
          <button
            type="button"
            disabled={!canWrite}
            onClick={() =>
              setShareDraft({
                name: '',
                path: '/srv/storage/',
                readOnly: false,
                browseable: true,
                validUsers: users[0]?.username || 'sean',
                comment: '',
              })
            }
            className="inline-flex items-center gap-1 h-8 px-3 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" /> 新建共享
          </button>
        </div>
      </header>

      <div className="flex-1 min-h-0 overflow-auto p-6 space-y-5">
        {error && (
          <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3.5 text-xs text-[var(--danger)]">
            {error}
          </div>
        )}
        {!canWrite && (
          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/70 p-3.5 text-xs text-[var(--fg-2)]">
            未检测到 <span className="font-mono-num">harbordesk-syshelper</span> Socket，当前仅提供只读视图。部署 NixOS 模块后即可在网页端实时管理共享与用户。
          </div>
        )}

        <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">协议与加密</div>
            <div className="text-sm font-semibold font-mono-num mt-0.5">SMB3 · 强制加密</div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">禁用访客与 root</div>
          </div>
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">监听接口 / 端口</div>
            <div className="text-sm font-semibold font-mono-num mt-0.5 truncate">{lanIfaces || '—'} :445</div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">bind interfaces only</div>
          </div>
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">活跃会话</div>
            <div className="text-sm font-semibold font-mono-num mt-0.5">{sessions.length} 个</div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">实时来自 smbstatus</div>
          </div>
          <div className="rounded-[14px] hd-card px-4 py-3">
            <div className="text-[11px] text-[var(--fg-3)]">配置校验</div>
            <div className={`text-sm font-semibold mt-0.5 ${status?.testparmOk ? 'text-[var(--success)]' : 'text-[var(--warning)]'}`}>
              {loading ? '读取中…' : status?.testparmOk ? 'testparm 通过' : status?.testparmError ? '校验异常' : '未校验'}
            </div>
            <div className="text-[11px] text-[var(--fg-3)] mt-0.5">{status?.managed ? '写入即生效 · 重启保留' : '当前为只读/默认配置'}</div>
          </div>
        </div>

        {tab === 'shares' && (
          <section className="rounded-[14px] hd-card overflow-hidden">
            <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
              <div>
                <h2 className="text-sm font-semibold m-0">导出共享目录</h2>
                <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                  修改前自动备份并执行 testparm 校验；与 /run/homelab/smb.conf 故障回退完全隔离
                </p>
              </div>
              {status?.hostAddress && (
                <span className="px-2.5 py-1 rounded-lg border border-[var(--border)] bg-[var(--surface-2)] font-mono-num text-[11px]">
                  \\{status.hostAddress}\
                </span>
              )}
            </div>
            <div className="p-4 grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
              {shares.length === 0 ? (
                <div className="text-xs text-[var(--fg-3)] py-6 col-span-full text-center">暂无导出共享目录</div>
              ) : (
                shares.map((sh) => (
                  <div key={sh.name} className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 p-4 flex flex-col gap-2.5">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="text-sm font-semibold truncate">{sh.name}</div>
                        <div className="text-[11px] font-mono-num text-[var(--fg-2)] truncate mt-0.5" title={sh.path}>
                          {sh.path}
                        </div>
                      </div>
                      <span className="px-2 py-0.5 rounded-full text-[10px] font-medium bg-[var(--success-soft)] text-[var(--success)] shrink-0">
                        启用
                      </span>
                    </div>
                    <div className="flex flex-wrap gap-1.5 text-[10.5px]">
                      <span className="px-2 py-0.5 rounded-md bg-[var(--accent-soft)] text-[var(--accent)]">
                        {sh.readOnly ? '只读' : '读写'}
                      </span>
                      <span className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface)] font-mono-num">
                        {sh.validUsers.join(', ') || '—'}
                      </span>
                      <span
                        className="px-2 py-0.5 rounded-md border border-[var(--border)] bg-[var(--surface)] font-mono-num cursor-help"
                        title={`新建文件权限 ${sh.createMask}（拥有者/同组可读写，不含执行位更安全）；新建目录权限 ${sh.directoryMask}（目录需执行位 x 才能进入打开）。三位依次为：拥有者 / 同组 / 其他人。`}
                      >
                        文件 {sh.createMask} · 目录 {sh.directoryMask}
                      </span>
                    </div>
                    <div className="pt-2 border-t border-[var(--border)] flex items-center justify-between text-[11px]">
                      <span className="font-mono-num text-[var(--fg-3)]">{sh.sessions ?? 0} 个在线会话</span>
                      <div className="flex items-center gap-2">
                        <button
                          type="button"
                          disabled={!canWrite}
                          onClick={() =>
                            setShareDraft({
                              name: sh.name,
                              path: sh.path,
                              readOnly: sh.readOnly,
                              browseable: sh.browseable,
                              validUsers: sh.validUsers.join(', '),
                              comment: sh.comment ?? '',
                            })
                          }
                          className="text-[var(--accent)] hover:underline disabled:opacity-40 cursor-pointer"
                        >
                          编辑
                        </button>
                        <button
                          type="button"
                          disabled={!canWrite}
                          onClick={() => void handleDeleteShare(sh.name)}
                          className="text-[var(--danger)] hover:underline disabled:opacity-40 cursor-pointer"
                        >
                          删除
                        </button>
                      </div>
                    </div>
                  </div>
                ))
              )}
            </div>
            <div className="px-5 py-2.5 border-t border-[var(--border)] bg-[var(--surface-2)]/50 flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--fg-3)]">
              <span>
                配置文件：<span className="font-mono-num text-[var(--fg-2)]">{status?.configPath || '—'}</span>
              </span>
              <span>
                工作组 <b className="font-mono-num text-[var(--fg)]">{status?.config.global.workgroup || 'WORKGROUP'}</b>
              </span>
            </div>
          </section>
        )}

        {tab === 'sessions' && (
          <section className="rounded-[14px] hd-card overflow-hidden">
            <div className="px-5 py-3.5 border-b border-[var(--border)]">
              <h2 className="text-sm font-semibold m-0">活跃 SMB 会话</h2>
            </div>
            <div className="overflow-x-auto">
              <table className="w-full text-xs">
                <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)]">
                  <tr>
                    <th className="text-left px-4 py-2.5 font-medium">用户</th>
                    <th className="text-left px-4 py-2.5 font-medium">客户端 IP</th>
                    <th className="text-left px-4 py-2.5 font-medium">共享</th>
                    <th className="text-left px-4 py-2.5 font-medium">协议与加密</th>
                    <th className="text-left px-4 py-2.5 font-medium">锁定文件</th>
                    <th className="text-right px-4 py-2.5 font-medium">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border)]">
                  {sessions.length === 0 ? (
                    <tr>
                      <td colSpan={6} className="px-4 py-8 text-center text-[var(--fg-3)]">
                        当前无活跃 SMB 会话
                      </td>
                    </tr>
                  ) : (
                    sessions.map((sess) => (
                      <tr key={sess.pid}>
                        <td className="px-4 py-2.5 font-medium">{sess.username}</td>
                        <td className="px-4 py-2.5 font-mono-num">{sess.machine}</td>
                        <td className="px-4 py-2.5 font-mono-num">{sess.share || '—'}</td>
                        <td className="px-4 py-2.5 font-mono-num">
                          {sess.protocol}
                          {sess.encrypt ? ` (${sess.encrypt})` : ''}
                        </td>
                        <td className="px-4 py-2.5 font-mono-num">{sess.locks}</td>
                        <td className="px-4 py-2.5 text-right">
                          <button
                            type="button"
                            disabled={!canWrite}
                            onClick={() =>
                              void disconnectSMBSession(sess.pid)
                                .then(() => {
                                  onToast(`已断开会话 PID ${sess.pid}`);
                                  return load();
                                })
                                .catch((err) => onToast(`断开失败：${err instanceof Error ? err.message : String(err)}`))
                            }
                            className="text-[var(--danger)] hover:underline disabled:opacity-40 cursor-pointer"
                          >
                            断开
                          </button>
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </section>
        )}

        {tab === 'users' && (
          <section className="rounded-[14px] hd-card overflow-hidden">
            <div className="flex items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
              <div>
                <h2 className="text-sm font-semibold m-0">SMB 用户（passdb.tdb）</h2>
                <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">需对应已存在的 Linux 本地账号；禁止在网页端管理 root</p>
              </div>
              <button
                type="button"
                disabled={!canWrite}
                onClick={() => setUserDraft({ username: '', password: '' })}
                className={`inline-flex items-center gap-1 h-8 ${buttonClass}`}
              >
                <KeyRound className="w-3.5 h-3.5" /> 新增 / 改密
              </button>
            </div>
            <div className="divide-y divide-[var(--border)]">
              {users.length === 0 ? (
                <div className="px-5 py-8 text-xs text-center text-[var(--fg-3)]">暂无 SMB 用户记录</div>
              ) : (
                users.map((u) => (
                  <div key={u.username} className="px-5 py-3 flex items-center justify-between gap-3">
                    <div className="flex items-center gap-2.5">
                      <span className="text-sm font-semibold font-mono-num">{u.username}</span>
                      <span className="px-2 py-0.5 rounded-full text-[10px] bg-[var(--success-soft)] text-[var(--success)]">已启用</span>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        disabled={!canWrite}
                        onClick={() => setUserDraft({ username: u.username, password: '' })}
                        className={`h-8 ${buttonClass}`}
                      >
                        重置密码
                      </button>
                      <button
                        type="button"
                        disabled={!canWrite}
                        onClick={() =>
                          setConfirmState({
                            title: `移除 SMB 用户 ${u.username}`,
                            message: `确定移除 SMB 用户 ${u.username} 吗？`,
                            label: '确认移除',
                            danger: true,
                            onSubmit: async () => {
                              await deleteSMBUser(u.username);
                              onToast(`已移除 SMB 用户 ${u.username}`);
                              await load();
                            },
                          })
                        }
                        className="w-8 h-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface)] grid place-items-center text-[var(--fg-2)] hover:text-[var(--danger)] hover:bg-[var(--danger-soft)] disabled:opacity-40 cursor-pointer"
                        aria-label={`删除 SMB 用户 ${u.username}`}
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>
          </section>
        )}

        {tab === 'global' && (
          <section className="rounded-[14px] hd-card overflow-hidden max-w-2xl">
            <form onSubmit={(e) => void handleSaveGlobal(e)}>
              <div className="px-5 py-3.5 border-b border-[var(--border)]">
                <h2 className="text-sm font-semibold m-0">全局安全与接口绑定</h2>
                <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                  安全基线强制锁定：SMB3、强制加密（AES）、禁用访客、禁止 root、仅绑定指定接口
                </p>
              </div>
              <div className="p-5 space-y-4 text-xs">
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">工作组（Workgroup）</span>
                  <input value={wgDraft} onChange={(e) => setWgDraft(e.target.value)} className={`${fieldClass} font-mono-num`} />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">监听网卡（逗号分隔，自动包含 lo）</span>
                  <input value={ifacesDraft} onChange={(e) => setIfacesDraft(e.target.value)} placeholder="eno1" className={`${fieldClass} font-mono-num`} />
                  <span className="text-[11px] text-[var(--warning)]">
                    提醒：若切换绑定到其他网卡（如 enp4s0），请同步确认防火墙已放行该接口的 TCP 445 端口。
                  </span>
                </label>
              </div>
              <div className="px-5 py-3 border-t border-[var(--border)] bg-[var(--surface-2)]/50 flex justify-end">
                <button
                  type="submit"
                  disabled={!canWrite || saving}
                  className="h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold disabled:opacity-40 cursor-pointer"
                >
                  {saving ? '正在校验并保存…' : '保存并重载'}
                </button>
              </div>
            </form>
          </section>
        )}
      </div>

      {shareDraft && (
        <Modal title="编辑文件共享" onClose={() => !saving && setShareDraft(null)}>
          <form className="space-y-3.5 text-xs" onSubmit={(e) => void handleSaveShare(e)}>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">共享名称</span>
              <input
                required
                value={shareDraft.name}
                onChange={(e) => setShareDraft({ ...shareDraft, name: e.target.value })}
                placeholder="movies"
                className={`${fieldClass} font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">目录路径（须位于 /srv/ 或 /mnt/ 下）</span>
              <input
                required
                value={shareDraft.path}
                onChange={(e) => setShareDraft({ ...shareDraft, path: e.target.value })}
                placeholder="/srv/storage/movies"
                className={`${fieldClass} font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">授权用户（逗号分隔）</span>
              <input
                required
                value={shareDraft.validUsers}
                onChange={(e) => setShareDraft({ ...shareDraft, validUsers: e.target.value })}
                placeholder="sean"
                className={`${fieldClass} font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">备注（可选）</span>
              <input
                value={shareDraft.comment}
                onChange={(e) => setShareDraft({ ...shareDraft, comment: e.target.value })}
                className={fieldClass}
              />
            </label>
            <div className="flex items-center gap-5 pt-1">
              <label className="inline-flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  checked={shareDraft.readOnly}
                  onChange={(e) => setShareDraft({ ...shareDraft, readOnly: e.target.checked })}
                />
                只读共享
              </label>
              <label className="inline-flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  checked={shareDraft.browseable}
                  onChange={(e) => setShareDraft({ ...shareDraft, browseable: e.target.checked })}
                />
                允许网络发现（browseable）
              </label>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setShareDraft(null)} className={buttonClass}>
                取消
              </button>
              <button type="submit" disabled={saving} className="h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer">
                {saving ? '校验保存中…' : '保存共享'}
              </button>
            </div>
          </form>
        </Modal>
      )}

      {userDraft && (
        <Modal title="设置 SMB 用户密码" onClose={() => !saving && setUserDraft(null)}>
          <form className="space-y-3.5 text-xs" onSubmit={(e) => void handleSaveUser(e)}>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">Linux 用户名</span>
              <input
                required
                value={userDraft.username}
                onChange={(e) => setUserDraft({ ...userDraft, username: e.target.value })}
                placeholder="sean"
                className={`${fieldClass} font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">SMB 密码（至少 6 位）</span>
              <input
                required
                minLength={6}
                type="password"
                value={userDraft.password}
                onChange={(e) => setUserDraft({ ...userDraft, password: e.target.value })}
                className={fieldClass}
              />
            </label>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setUserDraft(null)} className={buttonClass}>
                取消
              </button>
              <button type="submit" disabled={saving} className="h-8 px-4 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer">
                {saving ? '保存中…' : '保存密码'}
              </button>
            </div>
          </form>
        </Modal>
      )}

      {confirmState && (
        <ActionDialog
          title={confirmState.title}
          message={confirmState.message}
          label={confirmState.label}
          danger={confirmState.danger}
          onClose={() => setConfirmState(null)}
          onSubmit={confirmState.onSubmit}
        />
      )}
    </WindowSidebarLayout>
  );
}
