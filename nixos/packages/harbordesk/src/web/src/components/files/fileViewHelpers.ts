import { formatFileTimestamp } from '../../lib/fileMeta';
import type { DemoFile } from '../../types';

export type ListColumnKey =
  | 'size'
  | 'type'
  | 'mtime'
  | 'ctime'
  | 'atime'
  | 'perm'
  | 'owner'
  | 'group';

export type ListColumns = Record<ListColumnKey, boolean>;

export const DEFAULT_LIST_COLUMNS: ListColumns = {
  size: true,
  type: true,
  mtime: true,
  ctime: false,
  atime: false,
  perm: false,
  owner: false,
  group: false,
};

export const LIST_COLUMNS_KEY = 'harbordesk-file-columns';

export const LIST_COLUMN_DEFS: readonly (readonly [ListColumnKey, string])[] = [
  ['size', '大小'],
  ['type', '文件类型'],
  ['mtime', '修改日期'],
  ['ctime', '创建日期'],
  ['atime', '最近访问时间'],
  ['perm', '权限'],
  ['owner', '拥有者'],
  ['group', '群组'],
];

export function loadListColumns(): ListColumns {
  try {
    const raw = window.localStorage.getItem(LIST_COLUMNS_KEY);
    if (!raw) return DEFAULT_LIST_COLUMNS;
    const parsed = JSON.parse(raw) as Partial<ListColumns>;
    return {
      size: typeof parsed.size === 'boolean' ? parsed.size : true,
      type: typeof parsed.type === 'boolean' ? parsed.type : true,
      mtime: typeof parsed.mtime === 'boolean' ? parsed.mtime : true,
      ctime: typeof parsed.ctime === 'boolean' ? parsed.ctime : false,
      atime: typeof parsed.atime === 'boolean' ? parsed.atime : false,
      perm: typeof parsed.perm === 'boolean' ? parsed.perm : false,
      owner: typeof parsed.owner === 'boolean' ? parsed.owner : false,
      group: typeof parsed.group === 'boolean' ? parsed.group : false,
    };
  } catch {
    return DEFAULT_LIST_COLUMNS;
  }
}

export function saveListColumns(cols: ListColumns): void {
  try {
    window.localStorage.setItem(LIST_COLUMNS_KEY, JSON.stringify(cols));
  } catch {
    /* ignore storage quota/privacy errors */
  }
}

export function formatListDate(f: DemoFile): string {
  return formatFileTimestamp(f.modifiedAt, f.mtime);
}

export function countVisibleListColumns(cols: ListColumns): number {
  let count = 2; // name + trailing action column
  for (const [key] of LIST_COLUMN_DEFS) {
    if (cols[key]) count += 1;
  }
  return count;
}
