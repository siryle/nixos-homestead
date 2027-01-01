import { useEffect, useState } from 'react';
import { request } from '../api';
import { Modal } from './Modal';
import { buttonClass as btn, fieldClass as field } from './ManagementUI';
import { call, card, line, post, endpoint, Versions } from './PersonalCenter';
import { formatBytes } from '../lib/format';
import { loadLiveFiles } from '../liveAdapter';
import type { DemoFile, DemoMount } from '../types';
type Place = { mount: string; folder: string };
type Hit = { Path: string; Page: number; Size: number; Snippet: string };
const rel = (f: DemoFile) => f.relPath || [f.folder, f.name].filter(Boolean).join('/');
const key = (f: DemoFile) => 'hd:mark:' + f.mount + ':' + rel(f);
export type Meta = Record<string, string>;
export function getMeta(meta: Meta, k: string) {
  if (Object.hasOwn(meta, k)) return meta[k];
  try {
    return localStorage.getItem(k) || '';
  } catch {
    return '';
  }
}
export function mark(f: DemoFile, meta: Meta) {
  return getMeta(meta, key(f));
}
export function folderCover(f: DemoFile, meta: Meta) {
  if (f.kind !== 'dir') return undefined;
  const cover = getMeta(meta, 'hd:cover:' + f.mount + ':' + rel(f));
  if (!cover || !/^[^/]+\.(jpe?g|png|webp)$/i.test(cover)) return undefined;
  return (
    '/api/files/thumb?' + new URLSearchParams({ mountId: f.mount, path: rel(f) + '/' + cover })
  );
}
export function FileWorkbench({
  items,
  meta,
  save,
  leftFiles,
  folder,
  mount,
  mounts,
  mode,
  onClose,
  go,
  refresh,
}: {
  items: DemoFile[];
  meta: Meta;
  save: (k: string, v: string) => Promise<void>;
  leftFiles: DemoFile[];
  folder: string;
  mount: DemoMount;
  mounts: DemoMount[];
  mode: string;
  onClose: () => void;
  go: (m: string, f: string) => void;
  refresh: () => void;
}) {
  const [view, setView] = useState(mode),
    [busy, setBusy] = useState(false),
    [message, setMessage] = useState(''),
    [query, setQuery] = useState(''),
    [hits, setHits] = useState<Hit[]>([]),
    [ext, setExt] = useState(''),
    [min, setMin] = useState(''),
    [max, setMax] = useState(''),
    [since, setSince] = useState(''),
    [exclude, setExclude] = useState(''),
    [text, setText] = useState(''),
    [pw, setPw] = useState(''),
    [member, setMember] = useState(''),
    [entries, list] = useState<string[]>([]),
    [picked, pick] = useState<string[]>([]),
    [truncated, short] = useState(false),
    [archive, setArchive] = useState('归档.zip'),
    [prefix, setPrefix] = useState(''),
    [find, setFind] = useState(''),
    [replace, setReplace] = useState(''),
    [serial, setSerial] = useState(false),
    [undo, setUndo] = useState(false),
    [recursive, recurse] = useState(true),
    [left, setLeft] = useState<Place>({ mount: mount.id, folder }),
    [source, setSource] = useState(leftFiles),
    [date, addDate] = useState(false),
    [extension, setExtension] = useState(''),
    [regex, pattern] = useState(false),
    [category, setCategory] = useState(''),
    [format, setFormat] = useState(''),
    [preview, project] = useState<string[]>([]),
    [right, setRight] = useState<Place>({ mount: mount.id, folder: '' }),
    [rightFiles, setRightFiles] = useState<DemoFile[]>([]),
    [diff, setDiff] = useState<Record<string, string>>({}),
    [selected, setSelected] = useState<string[]>([]),
    [jobs, setJobs] = useState<{ id: string; name: string; sources: string[] }[]>([]),
    [saved, setSaved] = useState<string[]>(() => {
      try {
        return JSON.parse(getMeta(meta, 'hd:queries') || '[]');
      } catch {
        return [];
      }
    });
  const file = items[0],
    paths = items.map(rel),
    base = {
      Mount: Number(mount.id),
      Path: folder,
      Destination: Number(right.mount),
      Target: right.folder,
    };
  const smartKey = 'hd:smart:' + mount.id;
  const filters = { query, ext, min, max, since };
  let folders: Record<string, typeof filters> = {};
  try {
    folders = JSON.parse(meta[smartKey] || '{}');
  } catch {}
  const smart = (v: typeof filters) =>
    run(async () => {
      setQuery(v.query);
      setExt(v.ext);
      setMin(v.min);
      setMax(v.max);
      setSince(v.since);
      const data = await call<Hit[]>('smart', {
        Mount: base.Mount,
        Query: v.query,
        Format: v.ext.replace(/^\./, ''),
        Min: Math.round(+v.min * 1048576),
        Max: Math.round(+v.max * 1048576),
        Since: v.since ? Date.parse(v.since) / 1000 : 0,
      });
      setHits(data);
      return '名称索引 · ' + data.length + ' 项，最多显示 500 项';
    });
  let re: RegExp | undefined;
  if (regex && find)
    try {
      re = new RegExp(find, 'gu');
    } catch {}
  const names = items.map((f, i) =>
    [
      f.folder,
      prefix +
        (date ? new Date().toLocaleDateString('sv-SE') + '-' : '') +
        (serial ? String(i + 1).padStart(3, '0') + '-' : '') +
        (find ? f.name.replaceAll(re || find, replace) : f.name).replace(/(\.[^.]*)?$/, (tail) =>
          extension ? '.' + extension.replace(/^\./, '') : tail,
        ),
    ]
      .filter(Boolean)
      .join('/'),
  );
  async function run(fn: () => Promise<unknown>) {
    setBusy(true);
    setMessage('');
    try {
      const v = await fn();
      if (typeof v === 'string') setMessage(v);
    } catch (e) {
      setMessage((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    if (view === '版本')
      void run(async () => {
        const v = await call<typeof jobs>('sources');
        setJobs(v || []);
      });
  }, [view]);
  useEffect(() => {
    if (view === '正文检索')
      void call<{ exclude: string }>('indexSettings', { Mount: Number(mount.id) })
        .then((r) => setExclude(r.exclude))
        .catch((e) => setMessage(e.message));
    if (view !== '双栏') return;
    const ac = new AbortController();
    setRightFiles([]);
    setDiff({});
    setSelected([]);
    void loadLiveFiles(mounts, right.mount, right.folder, 'files', ac.signal)
      .then((v) => {
        if (!ac.signal.aborted) setRightFiles(v);
      })
      .catch((e) => !ac.signal.aborted && setMessage(e.message));
    return () => ac.abort();
  }, [view, right, mounts, mount.id]);
  const jump = (m: string, f: string) => {
    go(m, f);
    onClose();
  };
  useEffect(() => {
    if (view !== '双栏') return;
    const ac = new AbortController();
    setSource([]);
    setDiff({});
    setSelected([]);
    void loadLiveFiles(mounts, left.mount, left.folder, 'files', ac.signal)
      .then((v) => {
        if (!ac.signal.aborted) setSource(v);
      })
      .catch((e) => {
        if (!ac.signal.aborted) setMessage(e.message);
      });
    return () => ac.abort();
  }, [view, left, mounts]);
  const [drag, setDrag] = useState<{ side: string; name: string }>();
  const dropZone = (side: string) => ({
    onDragOver: (ev: React.DragEvent) => {
      if (drag && drag.side !== side) ev.preventDefault();
    },
    onDrop: (ev: React.DragEvent) => {
      ev.preventDefault();
      if (!drag || drag.side === side) return;
      setDrag(undefined);
      if (!confirm('复制 ' + drag.name + ' 至' + side + '侧？若已存在同名文件将取消。')) return;
      void run(async () => {
        await call('mirror', {
          ...base,
          Mount: Number(left.mount),
          Path: left.folder,
          Paths: [drag.name],
          Names: ['仅' + drag.side + '侧'],
        });
        refresh();
        setLeft({ ...left });
        setRight({ ...right });
        return '已补齐 ' + drag.name;
      });
    },
  });
  const diffRun = (sync: boolean) =>
    run(async () => {
      const v = await call<Record<string, string>>('mirror', {
        ...base,
        Mount: Number(left.mount),
        Path: left.folder,
        Recursive: recursive,
        Paths: sync ? selected : [],
        Names: sync ? selected.map((n) => diff[n]) : [],
      });
      setDiff(v);
      setSelected([]);
      if (sync) {
        refresh();
        setLeft({ ...left });
        setRight({ ...right });
        return '已补齐 ' + selected.length + ' 项，同名冲突已跳过';
      }
      return Object.keys(v).length ? '' : '文件一致';
    });
  return (
    <Modal wide title={mount.name + ' / ' + folder} onClose={onClose}>
      <div className="grid gap-3 text-xs">
        <div className={line}>
          {['文件', '双栏', '正文检索', '批量改名', '压缩包', '版本'].map((n) => (
            <button
              key={n}
              className={btn}
              aria-pressed={view === n}
              style={{ color: view === n ? 'var(--accent)' : undefined }}
              onClick={() => {
                setMessage('');
                setView(n);
              }}
            >
              {n}
            </button>
          ))}
        </div>
        {busy && <progress className="w-full" />}
        {message && (
          <p role="status" className="break-all">
            {message}
          </p>
        )}
        {view === '版本' && (
          <Versions
            sources={jobs}
            initial={file ? mount.path.replace(/\/$/, '') + '/' + rel(file) : ''}
          />
        )}
        <fieldset disabled={busy} className="grid gap-3">
          {view === '文件' && (
            <div className={card}>
              <b>{file?.name || '当前目录'}</b>
              {file?.kind === 'img' && file.folder && (
                <button
                  className={btn}
                  onClick={() => {
                    void run(async () => {
                      await save('hd:cover:' + file.mount + ':' + file.folder, file.name);
                      return '已设为所在目录封面';
                    });
                  }}
                >
                  设为所在目录封面
                </button>
              )}
              <div className={line}>
                <button
                  className={btn}
                  onClick={() =>
                    run(async () =>
                      formatBytes(
                        await call<number>('size', { ...base, Path: file ? rel(file) : folder }),
                      ),
                    )
                  }
                >
                  统计大小
                </button>
                {(!file || file.kind === 'dir') && (
                  <button
                    className={btn}
                    onClick={() =>
                      run(async () => {
                        const path = file ? rel(file) : folder;
                        const s = await call<{ bytes: number; count: number; cover: string }>(
                          'folderSummary',
                          { ...base, Path: path },
                        );
                        if (s.cover && path && confirm('使用 ' + s.cover + ' 作为目录封面？'))
                          await save('hd:cover:' + mount.id + ':' + path, s.cover);
                        return '索引统计 · ' + s.count + ' 个文件 · ' + formatBytes(s.bytes);
                      })
                    }
                  >
                    索引统计与推荐封面
                  </button>
                )}
                {file && file.kind !== 'dir' && (
                  <button
                    className={btn}
                    onClick={() => run(() => call('digest', { ...base, Path: rel(file) }))}
                  >
                    SHA-256
                  </button>
                )}
              </div>
              {file && (
                <div className={line}>
                  颜色标签 / 目录标记{' '}
                  {['🔴', '🟠', '🟢', '🔵', '📚', '🎬', '🎵', ''].map((c) => (
                    <button
                      key={c}
                      className={btn}
                      onClick={() => {
                        void run(async () => {
                          for (const f of items) await save(key(f), c || ' ');
                          return '已保存至服务器';
                        });
                      }}
                    >
                      {c || '清除'}
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}
          {view === '正文检索' && (
            <div className={card}>
              <div className={line}>
                <input
                  className={field + ' flex-1'}
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="正文、字幕、Office 或压缩包内文件名"
                />
                <button
                  className={btn}
                  onClick={() =>
                    run(async () => {
                      const data = await call<Hit[]>('content', {
                        ...base,
                        Query: query,
                        Format: ext,
                        Min: +min * 1048576,
                        Max: +max * 1048576,
                        Since: since ? Date.parse(since) / 1000 : 0,
                      });
                      setHits(data);
                      return '命中 ' + data.length + ' 个文件';
                    })
                  }
                >
                  检索
                </button>
                <button
                  disabled={!query}
                  className={btn}
                  onClick={() => {
                    const a = [...new Set([query, ...saved])].slice(0, 10);
                    void run(async () => {
                      await save('hd:queries', JSON.stringify(a));
                      setSaved(a);
                    });
                  }}
                >
                  保存搜索
                </button>
              </div>
              <div className={line}>
                <input
                  className={field + ' w-24'}
                  placeholder="扩展名"
                  value={ext}
                  onChange={(e) => setExt(e.target.value)}
                />
                <input
                  type="date"
                  aria-label="修改日期起"
                  className={field}
                  value={since}
                  onChange={(e) => setSince(e.target.value)}
                />
                <input
                  className={field + ' w-28'}
                  type="number"
                  min="0"
                  placeholder="最小 MiB"
                  value={min}
                  onChange={(e) => setMin(e.target.value)}
                />
                <input
                  className={field + ' w-28'}
                  type="number"
                  min="0"
                  placeholder="最大 MiB"
                  value={max}
                  onChange={(e) => setMax(e.target.value)}
                />
              </div>
              <div className={line}>
                <button className={btn} onClick={() => smart(filters)}>
                  按名称与属性检索
                </button>
                <button
                  className={btn}
                  onClick={() => {
                    const name = prompt('保存为智能文件夹')?.trim();
                    if (name)
                      void run(() =>
                        save(smartKey, JSON.stringify({ ...folders, [name]: filters })),
                      );
                  }}
                >
                  保存智能文件夹
                </button>
                {Object.entries(folders).map(([name, v]) => (
                  <span key={name} className={line}>
                    <button className={btn} onClick={() => smart(v)}>
                      📁 {name}
                    </button>
                    <button
                      aria-label={'删除 ' + name}
                      onClick={() => {
                        const next = { ...folders };
                        delete next[name];
                        void run(() => save(smartKey, JSON.stringify(next)));
                      }}
                    >
                      ×
                    </button>
                  </span>
                ))}
                {saved.map((q) => (
                  <button key={q} className={btn} onClick={() => setQuery(q)}>
                    {q}
                  </button>
                ))}
              </div>
              <details>
                <summary>索引管理</summary>
                <div className="grid gap-2 mt-2">
                  <textarea
                    className={field}
                    value={exclude}
                    onChange={(e) => setExclude(e.target.value)}
                    placeholder="排除目录，每行一个相对路径"
                  />
                  <div className={line}>
                    <button className={btn} onClick={() => run(() => call('index', base))}>
                      索引下一批
                    </button>
                    {['on', 'off'].map((n) => (
                      <button
                        className={btn}
                        key={n}
                        onClick={() =>
                          run(async () => {
                            await call('index', {
                              ...base,
                              Format: 'settings',
                              Value: exclude,
                              Name: n,
                            });
                            setHits([]);
                            return '已保存并清空该卷旧正文索引';
                          })
                        }
                      >
                        {n === 'on' ? '保存排除并空闲索引此卷' : '关闭自动索引并清空此卷'}
                      </button>
                    ))}
                  </div>
                </div>
              </details>
              {hits.map((h) => (
                <div className="grid gap-1 break-all" key={h.Path}>
                  <button
                    className="text-left text-[var(--accent)]"
                    onClick={() => jump(mount.id, h.Path.split('/').slice(0, -1).join('/'))}
                  >
                    {h.Path} · {h.Page > 0 ? '第 ' + h.Page + ' 段 · ' : ''}
                    {formatBytes(h.Size)}
                  </button>
                  <div>
                    {(h.Snippet || '').split(query).map((s, i) => (
                      <span key={i}>
                        {i > 0 && <mark>{query}</mark>}
                        {s}
                      </span>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          )}
          {view === '双栏' && (
            <div className={card}>
              <div className="grid grid-cols-2 gap-3">
                <div {...dropZone('左')}>
                  <select
                    className={field}
                    value={left.mount}
                    onChange={(e) => setLeft({ mount: e.target.value, folder: '' })}
                  >
                    {mounts
                      .filter((m) => m.type === 'local')
                      .map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.name}
                        </option>
                      ))}
                  </select>
                  <p className="my-2">左侧 · {left.folder || '根目录'}</p>
                  <div className="mt-3 overflow-auto max-h-52">
                    {left.folder && (
                      <button
                        className={btn}
                        onClick={() =>
                          setLeft({
                            ...left,
                            folder: left.folder.split('/').slice(0, -1).join('/'),
                          })
                        }
                      >
                        上级目录
                      </button>
                    )}
                    {source.map((f) => (
                      <button
                        className="block text-left py-1"
                        key={f.id}
                        draggable={f.kind !== 'dir'}
                        onDragStart={() => setDrag({ side: '左', name: f.name })}
                        onDragEnd={() => setDrag(undefined)}
                        onClick={() => f.kind === 'dir' && setLeft({ ...left, folder: rel(f) })}
                      >
                        {f.kind === 'dir' ? '📁 ' : ''}
                        {f.name}
                      </button>
                    ))}
                  </div>
                </div>
                <div {...dropZone('右')}>
                  <select
                    className={field}
                    value={right.mount}
                    onChange={(e) => setRight({ mount: e.target.value, folder: '' })}
                  >
                    {mounts
                      .filter((m) => m.type === 'local')
                      .map((m) => (
                        <option value={m.id} key={m.id}>
                          {m.name}
                        </option>
                      ))}
                  </select>
                  <p className="my-2">右侧 · {right.folder || '根目录'}</p>
                  <div className="overflow-auto max-h-52 grid gap-2">
                    {right.folder && (
                      <button
                        className={btn}
                        onClick={() =>
                          setRight({
                            ...right,
                            folder: right.folder.split('/').slice(0, -1).join('/'),
                          })
                        }
                      >
                        上级目录
                      </button>
                    )}
                    {rightFiles.map((f) => (
                      <button
                        key={f.id}
                        draggable={f.kind !== 'dir'}
                        onDragStart={() => setDrag({ side: '右', name: f.name })}
                        onDragEnd={() => setDrag(undefined)}
                        className="text-left"
                        onClick={() => f.kind === 'dir' && setRight({ ...right, folder: rel(f) })}
                      >
                        {f.kind === 'dir' ? '📁 ' : ''}
                        {f.name}
                      </button>
                    ))}
                  </div>
                </div>
              </div>
              <div className={line}>
                <label>
                  <input
                    type="checkbox"
                    checked={recursive}
                    onChange={(e) => {
                      recurse(e.target.checked);
                      setSelected([]);
                      setDiff({});
                    }}
                  />{' '}
                  含子目录
                </label>
                <button className={btn} onClick={() => diffRun(false)}>
                  比较文件内容
                </button>
                <button className={btn} disabled={!selected.length} onClick={() => diffRun(true)}>
                  双向补缺 · {selected.length}
                </button>
              </div>
              {Object.entries(diff).map(([n, v]) => (
                <label key={n}>
                  {(v === '仅左侧' || v === '仅右侧') && (
                    <input
                      type="checkbox"
                      checked={selected.includes(n)}
                      onChange={(e) =>
                        setSelected(
                          e.target.checked ? [...selected, n] : selected.filter((x) => x !== n),
                        )
                      }
                    />
                  )}{' '}
                  {n} · {v}
                </label>
              ))}
            </div>
          )}
          {view === '批量改名' && (
            <div className={card}>
              <div className={line}>
                <input
                  className={field}
                  placeholder="前缀"
                  value={prefix}
                  onChange={(e) => setPrefix(e.target.value)}
                />
                <input
                  className={field}
                  placeholder="查找"
                  value={find}
                  onChange={(e) => setFind(e.target.value)}
                />
                <input
                  className={field}
                  placeholder="替换为"
                  value={replace}
                  onChange={(e) => setReplace(e.target.value)}
                />
                <label>
                  <input
                    type="checkbox"
                    checked={serial}
                    onChange={(e) => setSerial(e.target.checked)}
                  />{' '}
                  编号
                </label>
              </div>
              <div className={line}>
                <label>
                  <input
                    type="checkbox"
                    checked={date}
                    onChange={(e) => addDate(e.target.checked)}
                  />{' '}
                  日期
                </label>
                <label>
                  <input
                    type="checkbox"
                    checked={regex}
                    onChange={(e) => pattern(e.target.checked)}
                  />{' '}
                  正则替换
                </label>
                {regex && find && !re && '表达式无效'}
                <input
                  placeholder="新扩展名（可选）"
                  className={field}
                  value={extension}
                  onChange={(e) => setExtension(e.target.value)}
                />
              </div>
              <details>
                <summary>按扩展名整理当前目录</summary>
                <div className={line}>
                  <input
                    className={field}
                    value={format}
                    placeholder="扩展名，如 pdf"
                    onChange={(e) => {
                      setFormat(e.target.value);
                      project([]);
                    }}
                  />
                  <input
                    className={field}
                    value={category}
                    placeholder="目标子目录"
                    onChange={(e) => {
                      setCategory(e.target.value);
                      project([]);
                    }}
                  />
                  <button
                    className={btn}
                    onClick={() =>
                      run(async () => {
                        const v = await call<string[]>('organize', {
                          ...base,
                          Format: format,
                          Target: category,
                        });
                        project(v || []);
                        return '命中 ' + (v?.length || 0) + ' 项，跳过 15 分钟内写入的文件';
                      })
                    }
                  >
                    预演
                  </button>
                  <button
                    className={btn}
                    disabled={!preview.length}
                    onClick={() =>
                      run(async () => {
                        await call('organize', {
                          ...base,
                          Format: format,
                          Target: category,
                          Paths: preview,
                          Value: 'APPLY',
                        });
                        project([]);
                        refresh();
                        return '整理完成，可撤销';
                      })
                    }
                  >
                    移动 {preview.length} 项
                  </button>
                </div>
                {preview.map((n) => (
                  <p key={n}>
                    {n} → {category}/
                  </p>
                ))}
              </details>
              {paths.map((p, i) => (
                <p key={p}>
                  {p} → {names[i]}
                </p>
              ))}
              <div className={line}>
                <button
                  className={btn}
                  disabled={!items.length || undo || !!(regex && find && !re)}
                  onClick={() =>
                    run(async () => {
                      await call('rename', { ...base, Paths: paths, Names: names });
                      setUndo(true);
                      refresh();
                      return '已改名，支持跨会话撤销本卷最后一次操作';
                    })
                  }
                >
                  确认改名
                </button>
                {
                  <button
                    className={btn}
                    onClick={() =>
                      run(async () => {
                        if (!confirm('撤销本卷上一次批量改名或整理？')) return;
                        await call('undoMove', base);
                        setUndo(false);
                        refresh();
                        return '已撤销';
                      })
                    }
                  >
                    撤销本卷上一次操作
                  </button>
                }
              </div>
            </div>
          )}
          {view === '压缩包' && (
            <div className={card}>
              <div className={line}>
                <input
                  className={field}
                  value={archive}
                  onChange={(e) => setArchive(e.target.value)}
                  placeholder="文件名.zip 或 .7z"
                />
                <button
                  disabled={!items.length}
                  className={btn}
                  onClick={() =>
                    run(async () => {
                      await call('pack', {
                        ...base,
                        Paths: paths,
                        Path: [folder, archive].filter(Boolean).join('/'),
                      });
                      refresh();
                      return '压缩完成';
                    })
                  }
                >
                  打包选中项 · {items.length}
                </button>
              </div>
              {file && /\.(rar|7z|zip)$/i.test(file.name) && (
                <>
                  <b>{file.name}</b>
                  {/\.(rar|zip)$/i.test(file.name) && (
                    <div className={line}>
                      <button
                        className={btn}
                        onClick={() =>
                          run(async () => {
                            const v = await request<{
                              entries: { name: string; unsafePath?: boolean; isDir: boolean }[];
                              truncated: boolean;
                            }>(
                              '/api/files/archive/list?' +
                                new URLSearchParams({ mountId: mount.id, path: rel(file) }),
                            );
                            list(
                              (v.entries || [])
                                .filter((x) => !x.isDir && !x.unsafePath)
                                .map((x) => x.name),
                            );
                            pick([]);
                            short(v.truncated);
                          })
                        }
                      >
                        浏览成员
                      </button>
                      <button
                        className={btn}
                        disabled={!picked.length}
                        onClick={() =>
                          run(async () => {
                            const dest = await call<string>('extractSelected', {
                              ...base,
                              Path: rel(file),
                              Paths: picked,
                              Password: pw,
                            });
                            pick([]);
                            refresh();
                            return '已提取至 ' + dest;
                          })
                        }
                      >
                        按原目录提取 · {picked.length}
                      </button>
                      {truncated && '仅列出扫描限额内的成员'}
                    </div>
                  )}
                  {entries.length > 0 && (
                    <div className="max-h-48 grid gap-1 overflow-auto">
                      {entries.map((n, i) => (
                        <div
                          className={line}
                          key={i}
                          style={{ paddingLeft: Math.min(8, n.split('/').length - 1) * 10 }}
                        >
                          <input
                            type="checkbox"
                            aria-label={n}
                            checked={picked.includes(n)}
                            disabled={!picked.includes(n) && picked.length >= 50}
                            onChange={(e) =>
                              pick(
                                e.target.checked ? [...picked, n] : picked.filter((x) => x !== n),
                              )
                            }
                          />
                          <button className="text-left break-all" onClick={() => setMember(n)}>
                            {n}
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                  <div className={line}>
                    <input
                      className={field}
                      placeholder="压缩包内文件路径"
                      value={member}
                      onChange={(e) => setMember(e.target.value)}
                    />
                    <input
                      type="password"
                      autoComplete="off"
                      className={field}
                      placeholder="解压密码（可选）"
                      value={pw}
                      onChange={(e) => setPw(e.target.value)}
                    />
                  </div>
                  <div className={line}>
                    {['member', 'unpack'].map((action) => (
                      <button
                        className={btn}
                        key={action}
                        onClick={() =>
                          run(async () => {
                            const r = await fetch(
                              endpoint,
                              post({
                                ...base,
                                Action: action,
                                Password: pw,
                                Name: member,
                                Path: rel(file),
                              }),
                            );
                            if (!r.ok) throw Error((await r.json()).error);
                            setText(await r.text());
                            refresh();
                          })
                        }
                      >
                        {action === 'member' ? '预览文本' : '解压此文件'}
                      </button>
                    ))}
                  </div>
                  <pre className="whitespace-pre-wrap max-h-64 overflow-auto">{text}</pre>
                </>
              )}
            </div>
          )}
        </fieldset>
      </div>
    </Modal>
  );
}
