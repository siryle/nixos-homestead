import { useState, useEffect, useRef } from 'react';
import { request } from '../api';
import { buttonClass } from './ManagementUI';
import { formatBytes } from '../lib/format';
import { Grid } from './NasPanels';
type Check = { Path: string; Status: string; Group: number };
function useJob<T>() {
  const [data, show] = useState<T>(),
    [busy, setBusy] = useState(false),
    [error, warn] = useState('');
  const current = useRef<AbortController | null>(null);
  useEffect(() => () => current.current?.abort(), []);
  async function run(path: string, payload?: unknown) {
    if (current.current) {
      current.current.abort();
      return;
    }
    const c = new AbortController();
    current.current = c;
    warn('');
    setBusy(true);
    show(undefined);
    try {
      show(
        await request<T>('/api/host/nas/' + path, {
          signal: c.signal,
          ...(payload ? { method: 'POST', body: JSON.stringify(payload) } : {}),
        }),
      );
    } catch (e) {
      if (!c.signal.aborted) warn((e as Error).message);
    } finally {
      if (current.current === c) {
        current.current = null;
        setBusy(false);
      }
    }
  }
  return { data, busy, run, error };
}
export function VerifyFiles({ files }: { files: { mountId: number; relPath: string }[] }) {
  const j = useJob<Check[]>();
  return (
    <div className="text-xs space-y-2">
      <button
        className={buttonClass}
        disabled={files.length < 2}
        onClick={() => void j.run('verify', files)}
      >
        {j.busy ? '停止校验' : '校验所列文件内容'}
      </button>{' '}
      {j.error}
      {j.data && (
        <Grid
          heads={['文件', 'SHA-256 校验']}
          rows={j.data.map((f) => [
            f.Path,
            f.Group && j.data!.filter((x) => x.Group === f.Group).length === 1
              ? '无相同内容'
              : f.Status,
          ])}
        />
      )}
    </div>
  );
}
type Report = {
  Unique: number;
  Links: number;
  Trash: number;
  Days?: number;
  Free: number;
  Empty?: string[];
  Old?: string[];
  Elapsed: number;
  Changes: Record<string, number>;
};
type Usage = { Type: string; Size: string; Reclaimable: string };
export function CapacityPanel({
  mount,
  navigate,
}: {
  mount: string;
  navigate: (id: number, path: string) => void;
}) {
  const j = useJob<Report>(),
    docker = useJob<Usage[]>(),
    d = j.data;
  return (
    <div className="space-y-3 text-xs">
      <div className="flex flex-wrap gap-2 items-center">
        <button
          className={buttonClass}
          disabled={mount === '0'}
          onClick={() => void j.run('insights?mountId=' + mount)}
        >
          {j.busy ? '停止扫描' : '深度扫描本地卷'}
        </button>
        <button className={buttonClass} onClick={() => void docker.run('docker-space')}>
          {docker.busy ? '停止读取' : 'Docker 占用'}
        </button>
        <span className="text-[var(--fg-2)]">
          {j.error ||
            docker.error ||
            (mount === '0' ? '选择单个本地卷后可扫描' : '扫描会访问磁盘，并记录每日容量')}
        </span>
      </div>
      {docker.data && (
        <Grid
          heads={['类型', '占用', '可回收']}
          rows={docker.data.map((t) => [t.Type, t.Size, t.Reclaimable])}
        />
      )}
      {d && (
        <section className="hd-card p-4 space-y-3 rounded-xl">
          <p>
            去重后文件大小 {formatBytes(d.Unique)} · 跳过 {d.Links} 个硬链接 · 回收站{' '}
            {formatBytes(d.Trash)} · 可用 {formatBytes(d.Free)}
          </p>
          <p>
            {d.Days != null
              ? '按近 ' + d.Elapsed + ' 天变化，预计 ' + d.Days + ' 天用尽'
              : '至少需要跨 3 天且用量增长的扫描记录才能预测'}
          </p>
          {d.Elapsed > 0 && (
            <details>
              <summary>一级目录容量变化 · 近 {d.Elapsed} 天</summary>
              <Grid
                heads={['目录', '变化']}
                rows={Object.entries(d.Changes)
                  .sort((a, b) => Math.abs(b[1]) - Math.abs(a[1]))
                  .slice(0, 100)
                  .map(([p, v]) => [p, (v < 0 ? '-' : '+') + formatBytes(Math.abs(v))])}
              />
            </details>
          )}
          {[d.Old, d.Empty].map((arr, i) => (
            <details key={i}>
              <summary className="cursor-pointer">
                {i ? '空目录' : '180 天未访问且未修改（参考访问时间）'} · 最多 100 项
              </summary>
              {arr?.length
                ? arr.map((p) => (
                    <button
                      key={p}
                      className="block break-all text-[var(--accent)] py-1"
                      onClick={() => navigate(+mount, i ? p : p.split('/').slice(0, -1).join('/'))}
                    >
                      {p}
                    </button>
                  ))
                : '未发现'}
            </details>
          ))}
        </section>
      )}
    </div>
  );
}
