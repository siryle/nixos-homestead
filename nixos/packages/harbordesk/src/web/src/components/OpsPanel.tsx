import { useEffect, useState } from 'react';
import { call, card, line } from './PersonalCenter';
import { buttonClass as btn, fieldClass as field } from './ManagementUI';
import { formatBytes } from '../lib/format';
import { Modal } from './Modal';
export function BundleTarget({ id }: { id: string }) {
  const [open, set] = useState(false);
  return (
    <>
      <button className={btn} onClick={() => set(true)}>
        隔离还原
      </button>
      {open && (
        <Modal title="隔离还原" onClose={() => set(false)}>
          <OpsPanel view="restore" id={id} />
        </Modal>
      )}
    </>
  );
}
type RestorePlan = {
  Name: string;
  Confirmation: string;
  Architecture: string;
  Network: string;
  Services: string[] | null;
  Mounts: string[] | null;
  Extras: string[] | null;
  Warnings: string[] | null;
  Bytes: number;
  Ports:
    | {
        Service: string;
        Original: string;
        Container: string;
        Protocol: string;
        Owner: string;
        Local: number;
      }[]
    | null;
};
type Scope = { Mount: number; Path: string };
type Link = { Name: string; Host: string; Mode: string; Port: number };
type Plan = {
  Start: number;
  End: number;
  Rate: number;
  OfflineDays: number;
  QuietStart: number;
  QuietEnd: number;
  Paused: boolean;
  Idle: boolean;
  Append: string[];
  Rotation: string[];
  Checks: Scope[];
  Archives: string[];
  ArchiveImages: boolean;
  ArchiveSQL: boolean;
  Links: Link[];
  Unmount: boolean;
  Weekly: boolean;
  Keep: number;
  KeepDays: number;
  KeepGiB: number;
  BeforeUpdate: boolean;
};
type Source = { id: string; name: string; lastSuccessAt?: string };
type Ops = {
  plan: Plan;
  mounts: { id: number; name: string }[];
  usb: Source[];
  jobs: Source[];
  last: string;
  reason: string;
  links: string[];
  checkedAt?: string;
  incidents: {
    Name: string;
    Detail: string;
    Opened: number;
    Last: number;
    Closed: number;
    Muted: number;
    Count: number;
  }[];
};
type Report = {
  At: string;
  Files: number;
  Bytes: number;
  Changes: Record<string, string>;
  Scope: string;
};
function download(data: unknown, name: string) {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(
    new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }),
  );
  a.download = name + '.json';
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
const read = () => call<Ops>('operations');
const when = (n: number) => new Date(n * 1000).toLocaleString();
function Location({ data, scope, set }: { data: Ops; scope: Scope; set: (s: Scope) => void }) {
  return (
    <div className={line}>
      <select
        aria-label="本地存储"
        className={field}
        value={scope.Mount}
        onChange={(e) => set({ Mount: Number(e.target.value), Path: '' })}
      >
        <option value={0}>选择本地存储</option>
        {data.mounts.map((m) => (
          <option key={m.id} value={m.id}>
            {m.name}
          </option>
        ))}
      </select>
      <input
        className={field}
        placeholder="卷内相对目录"
        value={scope.Path}
        onChange={(e) => set({ ...scope, Path: e.target.value })}
      />
    </div>
  );
}
export function OpsPanel({
  view = 'protection',
  id,
}: {
  view?: 'protection' | 'links' | 'schedule' | 'restore';
  id?: string;
}) {
  const [data, setData] = useState<Ops>(),
    [edits, edit] = useState<Partial<Plan>>({}),
    [scope, set] = useState<Scope>({ Mount: 0, Path: '' }),
    [report, show] = useState<Report>(),
    [plan, preview] = useState<RestorePlan>(),
    [net, network] = useState('none'),
    [ports, assign] = useState<string[]>([]),
    [verified, verify] = useState(false),
    [job, selectJob] = useState(''),
    [target, setTarget] = useState(''),
    [message, msg] = useState(''),
    [busy, working] = useState(false);
  async function run(fn: () => Promise<string | void>) {
    working(true);
    msg('');
    try {
      msg((await fn()) || '');
    } catch (e) {
      msg((e as Error).message);
    } finally {
      working(false);
    }
  }
  const reload = async () => setData(await read());
  useEffect(() => {
    void run(reload);
  }, []);
  if (!data) return <div className={card}>{message || '加载中…'}</div>;
  const p = { ...data.plan, ...edits },
    update = (delta: Partial<Plan>) => edit((old) => ({ ...old, ...delta }));
  const flags = (
    k: 'Unmount' | 'Paused' | 'Idle' | 'ArchiveImages' | 'ArchiveSQL' | 'Weekly' | 'BeforeUpdate',
    label: string,
  ) => (
    <label className={line}>
      <input type="checkbox" checked={!!p[k]} onChange={(e) => update({ [k]: e.target.checked })} />
      {label}
    </label>
  );
  const number = (
    k: 'Start' | 'End' | 'QuietStart' | 'QuietEnd' | 'OfflineDays' | 'Rate' | 'Keep' | 'KeepDays' | 'KeepGiB',
    label: string,
    max = 23,
  ) => (
    <label className={line}>
      {label}
      <input
        type="number"
        min={0}
        max={max}
        className={field + ' !w-20'}
        value={p[k] || 0}
        onChange={(e) => update({ [k]: Number(e.target.value) })}
      />
    </label>
  );
  const choose = (k: 'Rotation' | 'Append', items: Source[]) =>
    (items || []).map((t) => (
      <label key={t.id} className={line}>
        <input
          type="checkbox"
          checked={p[k]?.includes(t.id) || false}
          onChange={(e) =>
            update({
              [k]: e.target.checked ? [...(p[k] || []), t.id] : p[k].filter((x) => x !== t.id),
            })
          }
        />
        {t.name} {t.lastSuccessAt}
      </label>
    ));
  const inspect = (action: string) =>
    run(async () => {
      if (action === 'baseline' && !confirm('将以当前文件替换此目录的校验基准，请确认文件完好。'))
        return;
      const r = await call<Report>(action, {
        ...scope,
        Value: action === 'baseline' ? 'REPLACE' : '',
      });
      show(r);
      await reload();
      return '报告已更新';
    });
  const links = p.Links || [],
    checks = p.Checks || [];
  const save = () =>
    run(async () => {
      const current = await read();
      for (const k of Object.keys(edits) as (keyof Plan)[])
        if (JSON.stringify(current.plan[k]) !== JSON.stringify(data.plan[k]))
          throw Error('计划已在其他窗口修改，请重新打开');
      if (
        view === 'protection' &&
        p.Archives?.length &&
        !confirm('归档时会短暂停止所列应用，包内可能包含明文凭据。超出保留策略的旧自动包会被删除。确认已安排停机并核对策略？')
      )
        return;
      if (
        data.plan.Append?.some((x) => !p.Append?.includes(x)) &&
        !confirm('解除仅追加限制后，该计划将恢复按策略删除旧快照。继续？')
      )
        return;
      await call('plan', { Plan: { ...current.plan, ...edits } });
      edit({});
      await reload();
      return '计划已保存';
    });
  return (
    <fieldset disabled={busy} className="grid gap-3 min-w-0 text-xs">
      {view === 'restore' && (
        <section className={card}>
          <b>解包至专用空目录</b>
          <Location
            data={data}
            scope={scope}
            set={(s) => {
              set(s);
              preview(undefined);
              verify(false);
              assign([]);
            }}
          />
          <label className={line}>
            演练网络方案
            <select
              className={field}
              value={net}
              onChange={(e) => {
                network(e.target.value);
                assign([]);
                verify(false);
              }}
            >
              <option value="none">断网，不映射端口</option>
              <option value="private">独立内部网络</option>
            </select>
          </label>
          <button
            className={btn}
            disabled={!scope.Mount || !scope.Path}
            onClick={() =>
              run(async () => {
                verify(false);
                const v = await call<RestorePlan>('restorePlan', {
                  ...scope,
                  Job: id,
                  Format: net,
                  Names: ports,
                });
                preview(v);
                verify(true);
              })
            }
          >
            检查恢复方案
          </button>
          {plan && (
            <div className="grid gap-2 max-h-72 overflow-auto break-all">
              <b>
                {plan.Name} · {plan.Architecture || '架构未知'} · 解包约 {formatBytes(plan.Bytes)}
              </b>
              {plan.Warnings?.map((v, i) => (
                <p className="text-[var(--warning)]" key={i}>
                  {v}
                </p>
              ))}
              {plan.Services?.map((v, i) => (
                <p key={i}>{v}</p>
              ))}
              {plan.Mounts?.map((v, i) => (
                <p key={i}>{v}</p>
              ))}
              {plan.Extras?.length ? <p>附件 · {plan.Extras.join('、')}</p> : null}
              {plan.Ports?.map((p, i) => (
                <label key={i} className={line}>
                  {p.Service} · 原端口 {p.Original} → {p.Container}/{p.Protocol}
                  {p.Owner ? ' · 占用 ' + p.Owner : ''}
                  {net === 'private' && !p.Container.includes('-') && (
                    <input
                      className={field}
                      type="number"
                      min="1024"
                      max="65535"
                      placeholder="新端口，留空不映射"
                      value={ports[i] || ''}
                      onChange={(e) => {
                        const next = plan.Ports!.map((_, n) => ports[n] || '');
                        next[i] = e.target.value;
                        assign(next);
                        verify(false);
                      }}
                    />
                  )}
                </label>
              ))}
              <p>
                方案随解包结果保存，检查容器映射及宿主机 TCP、UDP 端口，启动前需复核。原 Compose 保持不变，应用不会自动启动。
              </p>
            </div>
          )}
          <button
            className={btn}
            disabled={!scope.Mount || !scope.Path || !plan || !verified}
            onClick={() =>
              run(async () => {
                if (
                  !confirm('迁移包可能包含明文凭据，请确认此目录未共享。解包后不会自动启动容器。')
                )
                  return;
                await call('appRestore', {
                  ...scope,
                  Job: id,
                  Value: 'RESTORE',
                  Query: plan?.Confirmation,
                  Format: net,
                  Names: ports,
                });
                verify(false);
                return '已提交，请在操作中心查看';
              })
            }
          >
            校验并解包
          </button>
        </section>
      )}
      {view === 'links' && (
        <section className={card}>
          <b>容器连通性 · 每 5 分钟，检测到变更时提前复测</b>
          {links.map((v, i) => {
            const change = (d: Partial<Link>) =>
              update({ Links: links.map((x, j) => (i === j ? { ...x, ...d } : x)) });
            return (
              <div className={line} key={i}>
                <input
                  className={field}
                  placeholder="来源容器名"
                  value={v.Name}
                  onChange={(e) => change({ Name: e.target.value })}
                />
                <select
                  className={field}
                  value={v.Mode}
                  onChange={(e) => change({ Mode: e.target.value })}
                >
                  {['http', 'https', 'tcp', 'dns'].map((n) => (
                    <option key={n}>{n}</option>
                  ))}
                </select>
                <input
                  placeholder="目标域名或 IP"
                  className={field}
                  value={v.Host}
                  onChange={(e) => change({ Host: e.target.value })}
                />
                {v.Mode !== 'dns' && (
                  <input
                    className={field + ' !w-24'}
                    aria-label="端口"
                    type="number"
                    value={v.Port}
                    onChange={(e) => change({ Port: +e.target.value })}
                  />
                )}
                <button
                  className={btn}
                  onClick={() => update({ Links: links.filter((_, j) => i !== j) })}
                >
                  移除
                </button>
              </div>
            );
          })}
          <div className={line}>
            <button
              className={btn}
              onClick={() =>
                update({
                  Links: [...links, { Name: '', Host: location.hostname, Mode: 'http', Port: 80 }],
                })
              }
            >
              添加检查
            </button>
            <button
              className={btn}
              disabled={!!edits.Links || !links.length}
              onClick={() =>
                run(async () => setData({ ...data, checkedAt: new Date().toLocaleString(), links: await call<string[]>('checkLinks') }))
              }
            >
              立即检查
            </button>
          </div>
          {data.checkedAt && <p>上次检查 · {data.checkedAt}</p>}
          {data.links?.map((v, i) => (
            <p key={i}>{v}</p>
          ))}
        </section>
      )}
      {(view === 'schedule' || view === 'protection') && (
        <section className={card}>
          <b>{data.reason || '当前允许自动维护'}</b>
          <div className={line}>
            {number('Start', '开始时')}
            {number('End', '结束时')}
            {flags('Idle', '仅空闲时')}
            {flags('Paused', '暂停自动维护')}
          </div>
          <p>适用于每日巡检、自动索引和计划归档。起止相同表示全天，暂停不会中断已开始的归档。</p>
          <div className={line}>
            {number('Rate', '备份上传 MiB/s · 0 不限', 10240)}
            {number('QuietStart', '告警静默开始时')}
            {number('QuietEnd', '结束时')}
          </div>
        </section>
      )}
      {view === 'protection' && (
        <>
          <section className={card}>
            <b>目录完整性 · SHA-256</b>
            <Location
              data={data}
              scope={scope}
              set={(s) => {
                set(s);
                show(undefined);
              }}
            />
            <fieldset disabled={!scope.Mount} className={line}>
              <button className={btn} onClick={() => inspect('baseline')}>
                建立基准
              </button>
              <button className={btn} onClick={() => inspect('patrol')}>
                立即巡检
              </button>
              <button className={btn} onClick={() => inspect('results')}>
                上次报告
              </button>
              <button
                className={btn}
                onClick={() => run(async () => download(await call('manifest', scope), 'SHA256'))}
              >
                导出基准
              </button>
              <button
                className={btn}
                disabled={checks.some((s) => s.Mount === scope.Mount && s.Path === scope.Path)}
                onClick={() =>
                  run(async () => {
                    if (!Object.keys(await call<object>('manifest', scope)).length)
                      throw Error('请先建立基准');
                    update({ Checks: [...checks, scope] });
                    return '请保存计划';
                  })
                }
              >
                加入每日巡检
              </button>
            </fieldset>
            {checks.map((s, i) => (
              <div className={line} key={i}>
                <button
                  className={btn}
                  onClick={() => {
                    set(s);
                    show(undefined);
                  }}
                >
                  {data.mounts.find((m) => m.id === s.Mount)?.name} / {s.Path}
                </button>
                <button
                  className={btn}
                  onClick={() => update({ Checks: checks.filter((_, j) => i !== j) })}
                >
                  移除
                </button>
              </div>
            ))}
            {report && (
              <div className="max-h-60 overflow-auto break-all">
                {report.At} · {report.Files} 个文件 · {formatBytes(report.Bytes)} ·{' '}
                {Object.keys(report.Changes).length} 项变化{' '}
                <button className={btn} onClick={() => download(report, '巡检报告')}>
                  导出报告
                </button>
                {!!data.jobs?.length && (
                  <div className={line}>
                    <select
                      className={field}
                      value={job}
                      onChange={(e) => selectJob(e.target.value)}
                    >
                      <option value="">选择 Restic 任务</option>
                      {data.jobs.map((j) => (
                        <option key={j.id} value={j.id}>
                          {j.name}
                        </option>
                      ))}
                    </select>
                    <input
                      className={field}
                      placeholder="恢复到已有目录 · 绝对路径"
                      value={target}
                      onChange={(e) => setTarget(e.target.value)}
                    />
                  </div>
                )}
                {Object.entries(report.Changes)
                  .slice(0, 500)
                  .map(([k, v]) => (
                    <p key={k}>
                      {v} · {k}{' '}
                      {v !== '新增' && target && job && (
                        <button
                          className={btn}
                          onClick={() =>
                            run(async () => {
                              if (!confirm('查找最近 30 个快照并在新目录中恢复与基准相符的副本？'))
                                return;
                              return (
                                '已校验并恢复至 ' +
                                (await call<string>('verifiedRestore', {
                                  ...scope,
                                  Job: job,
                                  Target: target,
                                  Name: k,
                                }))
                              );
                            })
                          }
                        >
                          校验恢复
                        </button>
                      )}
                    </p>
                  ))}
              </div>
            )}
          </section>
          <section className={card}>
            <b>应用迁移包 · 默认每日归档</b>
            <input
              className={field}
              placeholder="应用栈名，多个用英文逗号分隔"
              value={(p.Archives || []).join(',')}
              onChange={(e) =>
                update({
                  Archives: e.target.value ? e.target.value.split(',').map((x) => x.trim()) : [],
                })
              }
            />
            <div className={line}>
              {flags('ArchiveSQL', '原生数据库导出')}
              {flags('ArchiveImages', '保存镜像')}
              {flags('Weekly', '仅周日')}
              {flags('BeforeUpdate', '升级前归档')}
              </div>
            <b>每栈自动归档保留策略</b>
            <div className={line}>
              {number('Keep', '份数', 365)}
              {number('KeepDays', '天数', 3650)}
              {number('KeepGiB', '容量 GiB', 1048576)}
            </div>
            <p>0 表示不限。超过任一限制时清理旧自动包，始终保留最新一份和手动导出的包。</p>
            {data.last}
          </section>
          <section className={card}>
            <b>仅追加保护</b>
            <p>
              勾选后跳过自动清理。防止管理员直接删除还需独立的仅追加仓库，清理凭据留在另一台设备。
            </p>
            {choose('Append', data.jobs)}
            <b>USB 轮换</b>
            {choose('Rotation', data.usb)}
            {flags('Unmount', '单向复制成功后自动卸载轮换目标分区')}
            {number('OfflineDays', '超过天数提醒 · 0 关闭', 365)}
          </section>
        </>
      )}
      {view !== 'restore' && (
        <div className={line}>
          <button className={btn} onClick={save} disabled={!Object.keys(edits).length}>
            保存计划
          </button>
          <button className={btn} onClick={() => run(reload)}>
            刷新状态
          </button>
        </div>
      )}
      {(busy || message) && (
        <p role="status" className="break-all">
          {busy ? '处理中…' : message}
        </p>
      )}
      {view === 'schedule' && (
        <section className={card}>
          <b>维护告警</b>
          {!data.incidents?.length && '暂无告警'}
          {data.incidents?.map((i) => (
            <div className="border-t border-[var(--border)] pt-2 grid gap-2" key={i.Name}>
              <b>
                {i.Closed ? '已恢复' : i.Muted > Date.now() / 1000 ? '静默中' : '异常'} · {i.Name}
              </b>
              <p>
                {i.Detail} · {i.Count} 次 · {when(i.Opened)} 至 {when(i.Closed || i.Last)} ·{' '}
                {Math.floor(((i.Closed || Date.now() / 1000) - i.Opened) / 60)} 分钟
              </p>
              {!i.Closed && (
                <div className={line}>
                  {[1, 24, 0].map((n) => (
                    <button
                      className={btn}
                      key={n}
                      onClick={() =>
                        run(async () => {
                          await call('ack', { Name: i.Name, Since: n });
                          await reload();
                        })
                      }
                    >
                      {n ? '静默 ' + n + ' 小时' : '恢复通知'}
                    </button>
                  ))}
                </div>
              )}
            </div>
          ))}
        </section>
      )}
    </fieldset>
  );
}
type System = {
  current: string;
  booted: string;
  kernel: string;
  drift: string[];
  failed: string;
  version: string;
  git: string;
  iso: string;
  release?: { commit: string; version: string; sha256: string };
  units: string[];
  packages: string[];
  store: string;
};
export function SystemPlan() {
  const [state, show] = useState<System>(),
    [message, msg] = useState(''),
    [digest, set] = useState('');
  async function load(f?: File) {
    try {
      msg('读取中…');
      if (f && f.size > 4096) throw Error('请选择小于 4 KiB 的 .release 清单');
      show(
        await call<System>(
          f ? 'checkRelease' : 'systemPlan',
          f ? { Value: await f.text(), Query: digest.trim().toLowerCase() } : {},
        ),
      );
      msg(f && digest ? '所填摘要与清单相符' : '');
    } catch (e) {
      msg((e as Error).message);
    }
  }
  return (
    <details
      className={card + ' break-all'}
      onToggle={(e) => {
        if (e.currentTarget.open) void load();
      }}
    >
      <summary className="cursor-pointer font-semibold">运行配置与离线恢复介质</summary>
      {state && (
        <div className="grid gap-2 mt-3">
          <p>
            HarborDesk {state.version} · Git {state.git || '未知'} · 内核 {state.kernel} · ISO{' '}
            {state.iso || '未登记'}
          </p>
          <p>当前 {state.current}</p>
          <p>启动时 {state.booted}</p>
          <p>
            变更 {state.drift?.join('、') || '无已知差异'} · 失败单元 {state.failed || '未发现'}
          </p>
          <p>{state.store}</p>
          {[state.units, state.packages].map((v, i) =>
            v?.length ? (
              <details key={i}>
                <summary>
                  {i ? '命令' : '服务'}变化 · {v.length}
                </summary>
                <p className="max-h-40 overflow-auto">{v.join('、')}</p>
              </details>
            ) : null,
          )}
          {state.release && (
            <p>
              清单 {state.release.version} · {state.release.commit} ·{' '}
              {state.git
                ? state.git.startsWith(state.release.commit) ||
                  state.release.commit.startsWith(state.git)
                  ? '源码一致'
                  : '源码不同'
                : '源码未知'}{' '}
              ·{' '}
              {state.version.replace(/^v/, '') === state.release.version.replace(/^v/, '')
                ? '版本一致'
                : '版本不同'}
              <br />
              SHA-256 {state.release.sha256}
            </p>
          )}
          <div className={line}>
            <input
              className={field}
              placeholder="可选，独立计算的 ISO SHA-256"
              value={digest}
              onChange={(e) => set(e.target.value)}
            />
            <label>
              导入 .release{' '}
              <input
                type="file"
                accept=".release"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  if (file) void load(file);
                  e.target.value = '';
                }}
              />
            </label>
            <button className={btn} onClick={() => download(state, '恢复环境')}>
              导出环境
            </button>
            <button
              className={btn}
              onClick={() =>
                void call('drillManifest')
                  .then((v) => download(v, '恢复手册'))
                  .catch((e) => msg(e.message))
              }
            >
              导出磁盘布局与恢复手册
            </button>
          </div>
          清单仅记录版本与预期摘要，未读取 ISO 本体。
        </div>
      )}
      {message}
    </details>
  );
}
