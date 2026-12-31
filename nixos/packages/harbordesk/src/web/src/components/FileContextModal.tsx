import { useState } from 'react';
import type { DemoFile } from '../types';
import { Modal } from './Modal';
import { ActionDialog, buttonClass, fieldClass } from './ManagementUI';

export function FileContextModal({
  item,
  onClose,
  onAction,
  onTransfer,
  onShare,
  permanentDelete = false,
}: {
  item: DemoFile;
  onClose: () => void;
  onAction: (type: string, payload?: Record<string, unknown>) => Promise<void>;
  onTransfer: (move?: boolean) => void;
  onShare: () => void;
  permanentDelete?: boolean;
}) {
  const [operation, setOperation] = useState<
      'rename' | 'extract' | 'trash' | null
    >(null),
    [name, setName] = useState(item.name);
  const [error, setError] = useState('');
  async function submit() {
    if (operation === 'rename')
      await onAction('file.rename', {
        mountId: Number(item.mount),
        path: item.relPath,
        newName: name.trim(),
      });
    else if (operation === 'extract')
      await onAction('file.extract', {
        mountId: Number(item.mount),
        path: item.relPath,
      });
    else await onAction('file.trash', { ids: [item.id], permanentIds: permanentDelete ? [item.id] : [] });
    onClose();
  }
  return (
    <>
      <Modal title={item.name} onClose={onClose}>
        <div className="grid sm:grid-cols-2 gap-3 text-xs">
          <button
            className={buttonClass}
            onClick={() =>
              void onAction('file.star', { id: item.id })
                .then(onClose)
                .catch((e) => setError(e.message))
            }
          >
            {item.starred ? '取消星标' : '添加星标'}
          </button>
          <button className={buttonClass} onClick={onShare}>
            分享
          </button>
          <button className={buttonClass} onClick={() => onTransfer(false)}>
            复制到...
          </button>
          <button
            disabled={item.perm !== 'RW'}
            className={buttonClass}
            onClick={() => onTransfer(true)}
          >
            移动到...
          </button>
          <button
            disabled={item.perm !== 'RW'}
            className={buttonClass}
            onClick={() => setOperation('rename')}
          >
            重命名
          </button>
          {item.downloadUrl && item.kind !== 'dir' && (
            <a className={buttonClass + ' text-center'} href={item.downloadUrl}>
              下载
            </a>
          )}
          {/\.(zip|tar\.gz|tgz|rar)$/i.test(item.name) && (
            <button
              disabled={item.perm !== 'RW'}
              className={buttonClass}
              onClick={() => setOperation('extract')}
            >
              解压到同级新文件夹
            </button>
          )}
          <button
            disabled={item.perm !== 'RW'}
            className={buttonClass + ' text-[var(--danger)]'}
            onClick={() => setOperation('trash')}
          >
            {permanentDelete ? '永久删除' : '移入回收站'}
          </button>
        </div>
        {error && (
          <p role="alert" className="text-xs text-[var(--danger)]">
            {error}
          </p>
        )}
      </Modal>
      {operation && (
        <ActionDialog
          title={
            operation === 'rename'
              ? '重命名'
              : operation === 'extract'
                ? '解压文件'
                : permanentDelete ? '永久删除' : '移入回收站'
          }
          danger={operation === 'trash'}
          message={
            operation === 'extract'
              ? '解压到同级的新文件夹，重名时自动编号。'
              : operation === 'trash'
                ? permanentDelete ? '此远程挂载不支持工作台回收站，文件将永久删除，无法从工作台还原。' : '文件将移入所属挂载卷的回收站。'
                : undefined
          }
          onClose={() => setOperation(null)}
          onSubmit={submit}
        >
          {operation === 'rename' && (
            <input
              required
              pattern="[^/\\]+"
              aria-label="新名称"
              className={fieldClass}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          )}
        </ActionDialog>
      )}
    </>
  );
}
