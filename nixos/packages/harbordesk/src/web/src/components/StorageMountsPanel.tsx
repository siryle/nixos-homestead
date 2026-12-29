import { useState } from 'react';
import { HardDrive, Plus, RefreshCw, Trash2 } from 'lucide-react';
import type { DemoMount } from '../types';
import { buttonClass, fieldClass } from './ManagementUI';
import { Modal } from './Modal';
import { MountEditorModal } from './MountEditorModal';

interface StorageMountsPanelProps {
  live?: boolean;
  mounts: DemoMount[];
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
}

export function StorageMountsPanel({
  live = false,
  mounts,
  onAction,
}: StorageMountsPanelProps) {
  const [mountModal, setMountModal] = useState<DemoMount | null>(null);

  return (
    <div className="space-y-5">
      <section className="rounded-[14px] hd-card overflow-hidden flex flex-col">
        <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
          <h2 className="text-sm font-semibold m-0">存储挂载卷</h2>
          <button
            type="button"
            onClick={() =>
              setMountModal({
                id: '',
                name: '',
                type: 'local',
                path: '/mnt/',
                access: 'rw',
                note: '',
              })
            }
            className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent)] hover:bg-[var(--accent-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer transition-colors"
          >
            <Plus className="w-3.5 h-3.5" /> 添加挂载卷
          </button>
        </div>
        <div className="p-4 flex flex-col gap-2.5 flex-1">
          {mounts.map((m) => (
            <div
              key={m.id}
              className="flex items-center justify-between gap-3 px-4 py-3 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35"
            >
              <div className="flex items-center gap-3 min-w-0 flex-1">
                <HardDrive className="w-4 h-4 text-[var(--accent)] shrink-0" />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5 min-w-0">
                    <span className="text-sm font-semibold truncate">
                      {m.name}
                    </span>
                    <span className="px-1.5 py-0.5 rounded font-mono-num text-[10px] bg-[var(--surface)] border border-[var(--border)] shrink-0">
                      {m.type === 'local'
                        ? 'LOCAL'
                        : m.type === 'pan115'
                          ? '115'
                          : 'SMB'}
                    </span>
                    <span className="px-1.5 py-0.5 rounded font-mono-num text-[10px] bg-[var(--accent-soft)] text-[var(--accent)] shrink-0">
                      {m.access.toUpperCase()}
                    </span>
                  </div>
                  <div className="text-xs font-mono-num text-[var(--fg-2)] mt-0.5 truncate">
                    {m.path} {m.note ? `· ${m.note}` : ''}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                <button
                  type="button"
                  onClick={() => setMountModal(m)}
                  className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
                >
                  编辑
                </button>
                <button
                  type="button"
                  disabled={mounts.length <= 1}
                  aria-label={`删除挂载卷 ${m.name}`}
                  onClick={() =>
                    void onAction('mount.delete', { id: m.id }).catch(() => {})
                  }
                  className="w-8 h-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface)] shadow-[var(--shadow-sm)] grid place-items-center text-[var(--fg-2)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)] disabled:opacity-40 cursor-pointer transition-all"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          ))}
        </div>
        {live && (
          <section className="mt-auto border-t border-[var(--border)] bg-[var(--surface-2)]/40 px-5 py-3.5 flex flex-wrap items-center justify-between gap-3">
            <div className="min-w-0">
              <h2 className="text-sm font-semibold m-0">文件搜索索引</h2>
              <p className="text-[11px] text-[var(--fg-3)] m-0 mt-0.5">
                重建全部挂载卷的文件名检索索引
              </p>
            </div>
            <button
              type="button"
              onClick={() => void onAction('search.reindex').catch(() => {})}
              className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            >
              <RefreshCw className="w-3.5 h-3.5" /> 重建文件索引
            </button>
          </section>
        )}
      </section>

      {mountModal && live && (
        <MountEditorModal
          mount={mountModal}
          onClose={() => setMountModal(null)}
          onSave={(payload) => onAction('mount.save', payload)}
        />
      )}
      {mountModal && !live && (
        <Modal
          title={
            mountModal.id ? `编辑挂载卷 · ${mountModal.name}` : '添加挂载卷'
          }
          subtitle="支持本地目录、115 网盘（302 直链）与纯 Go SMB2/SMB3 共享。"
          onClose={() => setMountModal(null)}
          footer={
            <>
              <button
                type="button"
                onClick={() => setMountModal(null)}
                className={`h-8 ${buttonClass}`}
              >
                取消
              </button>
              <button
                type="button"
                onClick={() => {
                  void onAction('mount.save', {
                    id: mountModal.id,
                    name: mountModal.name,
                    type: mountModal.type,
                    path: mountModal.path,
                    access: mountModal.access,
                    note: mountModal.note,
                  })
                    .then(() => setMountModal(null))
                    .catch(() => {});
                }}
                className="h-8 px-3.5 rounded-[10px] hd-btn-primary text-xs font-semibold cursor-pointer"
              >
                保存挂载
              </button>
            </>
          }
        >
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 text-xs">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">显示名称</span>
              <input
                value={mountModal.name}
                onChange={(e) =>
                  setMountModal({ ...mountModal, name: e.target.value })
                }
                placeholder="例如 家庭相册"
                className={`${fieldClass} h-9`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">存储后端</span>
              <select
                value={mountModal.type}
                onChange={(e) =>
                  setMountModal({
                    ...mountModal,
                    type: e.target.value as DemoMount['type'],
                    access:
                      e.target.value === 'pan115' ? '302' : mountModal.access,
                  })
                }
                className={`${fieldClass} h-9`}
              >
                <option value="local">本地目录</option>
                <option value="pan115">115 网盘（302 直链）</option>
                <option value="smb">SMB 网络共享</option>
              </select>
            </label>
            <label className="flex flex-col gap-1.5 sm:col-span-2">
              <span className="font-medium text-[var(--fg-2)]">
                {mountModal.type === 'local'
                  ? '宿主机路径'
                  : mountModal.type === 'pan115'
                    ? '根目录 CID'
                    : 'SMB 共享地址'}
              </span>
              <input
                value={mountModal.path}
                onChange={(e) =>
                  setMountModal({ ...mountModal, path: e.target.value })
                }
                placeholder={
                  mountModal.type === 'local'
                    ? '/mnt/media'
                    : mountModal.type === 'pan115'
                      ? 'cid:0'
                      : 'smb://192.168.1.20/share'
                }
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">访问模式</span>
              <select
                value={mountModal.access}
                onChange={(e) =>
                  setMountModal({
                    ...mountModal,
                    access: e.target.value as DemoMount['access'],
                  })
                }
                className={`${fieldClass} h-9`}
              >
                <option value="rw">读写 (RW)</option>
                <option value="ro">只读 (RO)</option>
                <option value="302">302 直链</option>
              </select>
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">
                备注（可选）
              </span>
              <input
                value={mountModal.note}
                onChange={(e) =>
                  setMountModal({ ...mountModal, note: e.target.value })
                }
                className={`${fieldClass} h-9`}
              />
            </label>
          </div>
        </Modal>
      )}
    </div>
  );
}
