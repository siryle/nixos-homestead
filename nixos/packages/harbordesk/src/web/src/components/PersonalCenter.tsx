import { useState, useEffect } from 'react';
import { request } from '../api';
import { buttonClass as btn, fieldClass as field } from './ManagementUI';
import { formatBytes } from '../lib/format';
export const endpoint = '/api/host/nas/personal';
export const post = (payload: object) => ({
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(payload),
});
export const call = <T,>(Action: string, p: object = {}) =>
  request<T>(endpoint, post({ Action, ...p }));
type Rule = { Trigger: string; Action: string; Target: string; Minutes: number; Enabled: boolean };
type Source = { id: string; name: string; sources: string[] };
type Report = {
  coverage:
    | {
        Path: string;
        Kind: string;
        Job: string;
        Status: string;
        Last: string;
        Sample: string;
        Verified: string;
        Risks: string[] | null;
      }[]
    | null;
  health: string[] | null;
  warnings: string[] | null;
  space:
    | {
        Name: string;
        Used: number;
        Free: number;
        Days: number | null;
        Delta: Record<string, number>;
        Growth: Record<string, number>;
      }[]
    | null;
  events: { At: number; Kind: string; Detail: string }[] | null;
  smart: { used: number | null; written: number | null; temperature: number | null }[] | null;
  rules: Rule[] | null;
  hold: boolean;
  weekly: string;
  version: string;
  git: string;
  iso: string;
  system: string;
  usage: Record<string, number>;
  usageDelta: Record<string, Record<string, number>>;
  key: boolean;
  backup: number;
  backupKey: boolean;
  jobs: Source[] | null;
  usb: { name: string; id: string }[] | null;
};
const day = (v: string) => (v ? new Date(v).toLocaleDateString() : '—');
export const card =
  'grid gap-3 p-4 bg-[var(--surface)] border border-[var(--border)] rounded-xl text-xs min-w-0';
export const line = 'flex flex-wrap items-center gap-2';
const triggers: Record<string, string> = {
  activity: '文件异常活动',
  space: '剩余空间低于 10%',
  daily: '每日检查',
  weekly: '周一报告',
  failure: '备份连续失败',
  unprotected: '存在未保护目录',
  ups: 'UPS 低电量',
  container: '容器异常退出',
  usb: 'USB 挂载',
};
const actions: Record<string, string> = {
  notify: '发送通知',
  hold: '暂停镜像和清理',
  verify: '抽样恢复',
  backup: '执行 Restic',
  restart: '启动异常容器',
  stop: '依次停用指定容器',
  eject: '单向拷贝后弹出',
  index: '索引正文与 OCR',
  classify: '分类 Downloads',
};
function save(text: string, name: string) {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 30000);
}
export function Versions({ sources, initial = '' }: { sources: Source[]; initial?: string }) {
  const [file, setFile] = useState(initial),
    [id, setId] = useState(''),
    [target, setTarget] = useState('/srv/storage'),
    [result, setResult] = useState<{ ID: string; Time: string; Size: number }[]>(),
    [err, setErr] = useState(''),
    [busy, setBusy] = useState(false),
    [texts, setTexts] = useState<string[]>([]);
  const job =
    id ||
    sources.find((s) => s.sources.some((f) => file.startsWith(f + '/')))?.id ||
    sources[0]?.id;
  async function run(action: string, snapshot?: string) {
    setBusy(true);
    setErr('');
    try {
      const p = { Path: file, Job: job, Target: target, Snapshot: snapshot };
      if (action === 'versions') {
        setTexts([]);
        setResult(await call('versions', p));
      }
      if (action === 'recover') {
        setErr('已恢复到 ' + (await call('recover', p)));
      }
      if (action === 'compare') {
        const text = await call<string>('compare', p);
        setTexts((prev) => [...prev.slice(-1), text]);
      }
      if (action === 'download') {
        const r = await fetch(endpoint, post({ ...p, Action: 'download' }));
        if (!r.ok) throw Error((await r.json()).error);
        const a = document.createElement('a');
        a.href = URL.createObjectURL(await r.blob());
        a.download = file.split('/').pop() || '恢复文件';
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 30000);
      }
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  if (!sources.length) return <p>请先配置 Restic 备份任务。</p>;
  return (
    <fieldset disabled={busy} className={card}>
      <strong>文件历史 · 最近 30 个快照</strong>
      <div className={line}>
        <select
          aria-label="备份任务"
          className={field}
          value={job}
          onChange={(e) => {
            setId(e.target.value);
            setResult(undefined);
          }}
        >
          {sources.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
        <input
          className={field + ' flex-1 min-w-52'}
          value={file}
          placeholder="原文件绝对路径，也可查找已删除文件"
          onChange={(e) => {
            setFile(e.target.value);
            setResult(undefined);
          }}
        />
        <button className={btn} onClick={() => run('versions')}>
          {busy ? '处理中…' : '查找版本'}
        </button>
      </div>
      <label className="grid gap-2">
        恢复到新子目录
        <input className={field} value={target} onChange={(e) => setTarget(e.target.value)} />
      </label>
      {result?.map((v) => (
        <div className={line} key={v.ID}>
          <span className="flex-1">
            {new Date(v.Time).toLocaleString()} · {formatBytes(v.Size)}
          </span>
          <button className={btn} onClick={() => run('compare', v.ID)}>
            加入文本对比
          </button>
          <button className={btn} onClick={() => run('download', v.ID)}>
            下载
          </button>
          <button className={btn} onClick={() => run('recover', v.ID)}>
            恢复副本
          </button>
        </div>
      ))}
      {result?.length === 0 && '未找到对应版本'}
      {err && (
        <p role="status" className="break-all">
          {err}
        </p>
      )}
      <div className="grid grid-cols-2 gap-2">
        {texts.map((t, i) => (
          <pre key={i} className="overflow-auto max-h-64 whitespace-pre-wrap">
            {t}
          </pre>
        ))}
      </div>
    </fieldset>
  );
}
export function PersonalCenter({
  view,
  onToast,
}: {
  view: string;
  onToast: (msg: string) => void;
}) {
  const [report, set] = useState<Report>(),
    [rules, edit] = useState<Rule[]>([]),
    [rev, reload] = useState(0),
    [error, fail] = useState('');
  useEffect(() => {
    let active = true;
    call<Report>('overview')
      .then((r) => {
        if (active) {
          set(r);
          edit(r.rules || []);
          fail('');
        }
      })
      .catch((e) => active && fail(e.message));
    return () => {
      active = false;
    };
  }, [rev]);
  const r = report;
  const refresh = (
    <button className={btn} onClick={() => reload(rev + 1)}>
      刷新
    </button>
  );
  if (!r)
    return (
      <div className={line}>
        {error || '正在核对挂载、任务与磁盘…'}
        {error && refresh}
      </div>
    );
  const risk = (r.coverage || []).filter((c) => c.Risks?.length);
  const summary = [
    'HarborDesk ' + r.version + ' · ' + r.system,
    '源码 ' + (r.git || '未知'),
    '离线 ISO ' +
      (r.iso
        ? r.iso + (r.iso.replace(/^v/, '') === r.version ? ' · 版本相同' : ' · 版本不一致')
        : '未登记'),
    r.weekly,
    '工作台归档 ' + (r.backup ? day(new Date(r.backup * 1000).toISOString()) : '缺失'),
    '密钥文件 ' + (r.key ? '存在' : '缺失'),
    '归档包含密钥 ' + (r.backupKey ? '是' : '未确认'),
    '需复核项 ' + risk.length,
    '1. 在隔离 VMware 中安装并核实数据卷身份',
    '2. 导入工作台 ZIP，核对密钥和备份凭据',
    '3. 从独立介质恢复业务文件和数据库，校验后再启动应用',
    '4. 检查网络、共享、容器健康与访问权限',
  ];
  const update = (i: number, p: Partial<Rule>) =>
    edit(rules.map((v, k) => (k === i ? { ...v, ...p } : v)));
  return (
    <div className="grid gap-4 text-xs">
      {error && <p role="alert">{error}</p>}
      {r.hold && (
        <div className={card}>
          异常保护已启用。请隔离写入来源，检查独立副本并抽样恢复，再恢复同步。
          <button
            className={btn}
            onClick={() => {
              if (confirm('确认已排除异常写入？'))
                call('unlock')
                  .then(() => reload(rev + 1))
                  .catch((e) => onToast(e.message));
            }}
          >
            解除暂停
          </button>
        </div>
      )}
      {view === 'protect' && (
        <>
          <div className={card}>
            <div className={line}>
              <strong className="flex-1">保护范围 · {risk.length} 项需复核</strong>
              {refresh}
            </div>
            {r.warnings?.map((v) => (
              <p key={v}>{v}</p>
            ))}
            {r.coverage?.map((c, i) => (
              <div key={i} className="grid gap-2 border-t border-[var(--border)] pt-3">
                <div className={line}>
                  <b className="break-all">{c.Path}</b>
                  <span>
                    {c.Kind} · {c.Status}
                  </span>
                </div>
                <div className="text-[var(--fg-2)]">
                  {c.Job || '无任务'} · 成功 {day(c.Last)} · 校验 {day(c.Verified)} · 抽样{' '}
                  {day(c.Sample)}
                </div>
                {c.Risks && <p className="text-[var(--warning)]">{c.Risks.join(' · ')}</p>}
              </div>
            ))}
          </div>
          <div className={card}>
            <div className={line}>
              <strong className="flex-1">灾难恢复自检</strong>
              <button className={btn} onClick={() => save(summary.join('\n'), 'recovery.txt')}>
                导出脱敏清单
              </button>
            </div>
            {summary.slice(0, 8).map((v) => (
              <div key={v}>{v}</div>
            ))}
            <p>工作台归档不含业务数据卷。请另存离线副本，并用隔离环境验证恢复。</p>
          </div>
          <Versions sources={r.jobs || []} />
        </>
      )}
      {view === 'wellness' && (
        <>
          <div className={card}>
            <div className={line}>
              <b className="flex-1">健康周报</b>
              {refresh}
              <button
                className={btn}
                onClick={() =>
                  save(
                    JSON.stringify(
                      {
                        summary,
                        smart: r.smart,
                        events: r.events?.map(({ At, Kind }) => ({ At, Kind })),
                      },
                      null,
                      2,
                    ),
                    'diagnostics.json',
                  )
                }
              >
                脱敏诊断
              </button>
            </div>
            {r.weekly}
            {r.health?.map((v) => (
              <p className="text-[var(--danger)]" key={v}>
                {v}
              </p>
            ))}
            {r.smart?.map((v, i) => (
              <div key={i}>
                磁盘 {i + 1} · 温度 {v.temperature ?? '—'} °C · 寿命消耗 {v.used ?? '—'}% · 累计写入{' '}
                {v.written == null ? '—' : formatBytes(v.written)}
              </div>
            ))}
          </div>
          <div className={card}>
            <strong>工作台与备份占用</strong>
            {Object.entries(r.usage).map(([name, n]) => (
              <div key={name} className={line}>
                {(
                  {
                    cache: '缓存',
                    uploads: '临时上传',
                    backups: '工作台和容器备份',
                    logs: '运行日志',
                  } as Record<string, string>
                )[name] || name}{' '}
                · {formatBytes(n)}
                {Object.entries(r.usageDelta[name] || {}).map(([days, delta]) => (
                  <span key={days} className="text-[var(--fg-2)]">
                    {days} 天 {delta < 0 ? '−' : '+'}{formatBytes(Math.abs(delta))}
                  </span>
                ))}
              </div>
            ))}
          </div>
          {r.space?.map((v, i) => (
            <div key={i} className={card}>
              <b>
                {v.Name} · 可用 {formatBytes(v.Free)} ·{' '}
                {v.Days == null ? '暂无法预测' : v.Days + ' 天后可能写满'}
              </b>
              <div className={line}>
                {[7, 30, 90].map((d) => (
                  <span key={d}>
                    {d} 天{' '}
                    {v.Delta[d] == null
                      ? '采样不足'
                      : (v.Delta[d] < 0 ? '−' : '+') + formatBytes(Math.abs(v.Delta[d]))}
                  </span>
                ))}
              </div>
              {Object.entries(v.Growth)
                .sort((a, b) => b[1] - a[1])
                .slice(0, 5)
                .map(([name, n]) => (
                  <div key={name}>
                {name} · 近 7 天 +{formatBytes(n)}
                  </div>
                ))}
            </div>
          ))}
        </>
      )}
      {view === 'rules' && (
        <div className={card}>
          <div className={line}>
            <b className="flex-1">事件规则</b>
            <button
              className={btn}
              onClick={() =>
                edit([
                  ...rules,
                  {
                    Trigger: 'activity',
                    Action: 'notify',
                    Target: '',
                    Minutes: 60,
                    Enabled: false,
                  },
                ])
              }
            >
              添加规则
            </button>
            <button
              className={btn}
                onClick={() => {
                  if (rules.some((v) => v.Enabled && v.Action === 'stop') &&
                    !confirm('UPS 电池供电且电量低时，将依次停止指定容器。来电后需手动启动。确认保存？')) return;
                  call('rules', { Rules: rules })
                  .then(() => onToast('自动化规则已保存'))
                    .catch((e) => onToast(e.message));
                }}
            >
              保存规则
            </button>
          </div>
          {rules.map((v, i) => (
            <div key={i} className={line}>
              <label>
                <input
                  type="checkbox"
                  checked={v.Enabled}
                  onChange={(e) => update(i, { Enabled: e.target.checked })}
                />{' '}
                启用
              </label>
              <select
                className={field}
                value={v.Trigger}
                onChange={(e) =>
                  update(i, { Trigger: e.target.value, Action: 'notify', Target: '' })
                }
              >
                {Object.entries(triggers).map(([k, n]) => (
                  <option key={k} value={k}>
                    {n}
                  </option>
                ))}
              </select>
              →
              <select
                className={field}
                value={v.Action}
                onChange={(e) => update(i, { Action: e.target.value, Target: '' })}
              >
                {Object.entries(actions)
                  .filter(
                    ([k]) =>
                      ['notify', 'verify', 'backup'].includes(k) ||
                      (
                        {
                          hold: 'activity',
                          eject: 'usb',
                          restart: 'container',
                          stop: 'ups',
                          index: 'daily',
                          classify: 'daily',
                        } as Record<string, string>
                      )[k] === v.Trigger,
                  )
                  .map(([k, n]) => (
                    <option key={k} value={k}>
                      {n}
                    </option>
                  ))}
              </select>
              {['backup', 'verify', 'eject'].includes(v.Action) ? (
                <select
                  className={field}
                  value={v.Target}
                  onChange={(e) => update(i, { Target: e.target.value })}
                >
                  <option value="">选择任务</option>
                  {(v.Action === 'eject' ? r.usb : r.jobs)?.map((j) => (
                    <option key={j.id} value={j.id}>
                      {j.name}
                    </option>
                  ))}
                </select>
              ) : (
                !['hold', 'notify'].includes(v.Action) && (
                  <input
                    className={field}
                    value={v.Target}
                    placeholder={v.Action === 'stop' ? '按顺序输入容器名，用英文逗号分隔' : v.Action === 'restart' ? '指定容器名' : '挂载 ID'}
                    onChange={(e) => update(i, { Target: e.target.value })}
                  />
                )
              )}
              <label>
                冷却{' '}
                <input
                  type="number"
                  min={['stop', 'restart'].includes(v.Action) ? 60 : 5}
                  className={field + ' w-20'}
                  value={v.Minutes}
                  onChange={(e) => update(i, { Minutes: +e.target.value })}
                />{' '}
                分
              </label>
              <button
                className={btn}
                onClick={() =>
                  call<string>('trial', { Rules: [v] })
                    .then(onToast)
                    .catch((e) => onToast(e.message))
                }
              >
                试运行
              </button>
              <button className={btn} onClick={() => edit(rules.filter((_, k) => k !== i))}>
                移除
              </button>
            </div>
          ))}
        </div>
      )}
      {view !== 'protect' && (
        <div className={card}>
          <strong>事件记录</strong>
          {!r.events?.length && '暂无记录'}
          {r.events?.map((v, i) => (
            <p className="break-all" key={i}>
              {new Date(v.At * 1000).toLocaleString()} · {v.Kind} · {v.Detail}
            </p>
          ))}
        </div>
      )}
    </div>
  );
}
