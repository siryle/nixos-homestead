export type FileSort = 'name' | 'size' | 'time' | 'ctime' | 'atime';

export interface FileViewPreferences {
  viewMode: 'grid' | 'list';
  sort: FileSort;
  sortDir: 'asc' | 'desc';
  showHidden: boolean;
  inspectorOpen: boolean;
}

const STORAGE_KEY = 'harbordesk-file-view-preferences';
const DEFAULTS: FileViewPreferences = {
  viewMode: 'grid',
  sort: 'name',
  sortDir: 'asc',
  showHidden: false,
  inspectorOpen: false,
};

export function loadFileViewPreferences(): FileViewPreferences {
  try {
    const saved: unknown = JSON.parse(window.localStorage.getItem(STORAGE_KEY) ?? 'null');
    if (!saved || typeof saved !== 'object' || Array.isArray(saved)) return { ...DEFAULTS };
    const value = saved as Record<string, unknown>;
    return {
      viewMode: value.viewMode === 'list' || value.viewMode === 'grid' ? value.viewMode : DEFAULTS.viewMode,
      sort: typeof value.sort === 'string' && ['name', 'size', 'time', 'ctime', 'atime'].includes(value.sort) ? value.sort as FileSort : DEFAULTS.sort,
      sortDir: value.sortDir === 'asc' || value.sortDir === 'desc' ? value.sortDir : DEFAULTS.sortDir,
      showHidden: typeof value.showHidden === 'boolean' ? value.showHidden : DEFAULTS.showHidden,
      inspectorOpen: typeof value.inspectorOpen === 'boolean' ? value.inspectorOpen : DEFAULTS.inspectorOpen,
    };
  } catch {
    return { ...DEFAULTS };
  }
}

export function saveFileViewPreferences(preferences: FileViewPreferences): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(preferences));
  } catch {
    // Storage can be disabled or full; file browsing must remain usable.
  }
}
