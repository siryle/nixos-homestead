import { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  BatteryCharging,
  BatteryWarning,
  PlugZap,
  RefreshCw,
  Save,
  ShieldAlert,
  Zap,
} from 'lucide-react';
import { request } from '../api';
import { formatTime } from '../lib/format';
import { buttonClass, fieldClass } from './ManagementUI';
import { useWindowVisible } from './desktop/WindowVisibilityContext';

interface UPSSettings {
  enabled: boolean;
  upsName: string;
  host: string;
  port: number;
  pollSeconds: number;
  lowBatteryPct: number;
  criticalBatteryPct: number;
  autoShutdown: boolean;
  shutdownDelaySec: number;
}

interface UPSReading {
  state: 'online' | 'on_battery' | 'low_battery' | 'unreachable' | 'disabled' | string;
  statusRaw?: string;
  batteryCharge?: number | null;
  batteryRuntimeSec?: number | null;
  loadPct?: number | null;
  inputVoltage?: number | null;
  outputVoltage?: number | null;
  batteryVoltage?: number | null;
  temperatureC?: number | null;
  manufacturer?: string;
  model?: string;
  target?: string;
  checkedAt?: string;
  error?: string;
}

interface UPSStatusView {
  settings: UPSSettings;
  reading: UPSReading;
  upscReady: boolean;
  autoShutdownArmed: boolean;
  shutdownCountdownSec?: number;
}

const DEFAULT_UPS: UPSSettings = {
  enabled: false,
  upsName: 'ups',
  host: '127.0.0.1',
  port: 3493,
  pollSeconds: 15,
  lowBatteryPct: 25,
  criticalBatteryPct: 15,
  autoShutdown: false,
  shutdownDelaySec: 60,
};

function formatRuntime(sec?: number | null): string {
  if (sec == null || !Number.isFinite(sec) || sec < 0) return '—';
  const mins = Math.round(sec / 60);
  if (mins < 60) return `${mins} 分钟`;
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  return `${h} 小时 ${m} 分`;
}

function stateBadge(state: string) {
  switch (state) {
    case 'online':
      return (
        <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--success-soft)] text-[var(--success)] text-[11px] font-medium">
          <span className="w-1.5 h-1.5 rounded-full bg-[var(--success)]" />
          市电在线
        </span>
      );
    case 'on_battery':
      return (
        <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--warning-soft)] text-[var(--warning)] text-[11px] font-medium">
          <BatteryWarning className="w-3 h-3" />
          电池供电中
        </span>
      );
    case 'low_battery':
      return (
        <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--danger-soft)] text-[var(--danger)] text-[11px] font-medium">
          <AlertTriangle className="w-3 h-3" />
          电量告急
        </span>
      );
    case 'unreachable':
      return (
        <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--danger-soft)] text-[var(--danger)] text-[11px] font-medium">
          通信中断
        </span>
      );
    case 'unknown':
      return (
        <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--warning-soft)] text-[var(--warning)] text-[11px] font-medium">
          <AlertTriangle className="w-3 h-3" />
          状态未知
        </span>
      );
    default:
      return (
        <span className="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-[var(--surface-2)] border border-[var(--border)] text-[var(--fg-2)] text-[11px] font-medium">
          未启用
        </span>
      );
  }
}

export function UpsPanel({
  onToast,
  onDirtyChange,
  section = 'all',
}: {
  onToast: (msg: string) => void;
  onDirtyChange?: (dirty: boolean) => void;
  section?: 'all' | 'status' | 'policy';
}) {
  const visible = useWindowVisible();
  const [view, setView] = useState<UPSStatusView | null>(null);
  const [draft, setDraft] = useState<UPSSettings>(DEFAULT_UPS);
  const [numText, setNumText] = useState<Partial<Record<'port' | 'pollSeconds' | 'lowBatteryPct' | 'criticalBatteryPct' | 'shutdownDelaySec', string>>>({});
  const [dirty, setDirty] = useState(false);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [error, setError] = useState('');
  const [saveError, setSaveError] = useState('');
  const [testResult, setTestResult] = useState<{ ok: boolean; text: string } | null>(null);
  const dirtyRef = useRef(false);
  const abortRef = useRef<AbortController | null>(null);
  const onDirtyChangeRef = useRef(onDirtyChange);
  onDirtyChangeRef.current = onDirtyChange;

  useEffect(() => {
    onDirtyChangeRef.current?.(dirty);
  }, [dirty]);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
      onDirtyChangeRef.current?.(false);
    };
  }, []);

  useEffect(() => {
    if (!dirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [dirty]);

  const load = useCallback(async (force = false, manual = false) => {
    abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    if (force) setLoading(true);
    if (manual) setRefreshing(true);
    try {
      const res = await request<UPSStatusView>('/api/harbordesk/ups/status', { signal: ac.signal });
      if (ac.signal.aborted) return;
      setView(res);
      if (force || !dirtyRef.current) {
        setDraft(res.settings);
        setNumText({});
        dirtyRef.current = false;
        setDirty(false);
      }
      setError('');
    } catch (e) {
      if (ac.signal.aborted || (e as Error)?.name === 'AbortError') return;
      setError((e as Error).message);
    } finally {
      if (!ac.signal.aborted) {
        if (force) setLoading(false);
        if (manual) setRefreshing(false);
      }
    }
  }, []);

  useEffect(() => {
    void load(true);
  }, [load]);

  useEffect(() => {
    if (!visible || !view?.settings.enabled) return;
    const intervalMs = view.autoShutdownArmed
      ? 2000
      : Math.max(5, Math.min(300, view.settings.pollSeconds || 15)) * 1000;
    const timer = window.setInterval(() => {
      if (!document.hidden) void load(false);
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [visible, view?.settings.enabled, view?.settings.pollSeconds, view?.autoShutdownArmed, load]);

  function update(patch: Partial<UPSSettings>) {
    dirtyRef.current = true;
    setDirty(true);
    setSaveError('');
    setTestResult(null);
    setDraft((prev) => ({ ...prev, ...patch }));
  }

  function updateNumber(
    key: 'port' | 'pollSeconds' | 'lowBatteryPct' | 'criticalBatteryPct' | 'shutdownDelaySec',
    raw: string,
  ) {
    setNumText((prev) => ({ ...prev, [key]: raw }));
    update({ [key]: raw.trim() === '' ? NaN : Number(raw) } as Partial<UPSSettings>);
  }

  async function handleSave() {
    if (saving || !view || loading) return;
    if (!draft.upsName.trim() || !draft.host.trim()) {
      setSaveError('UPS 名称与主机地址不能为空');
      return;
    }
    if (!Number.isFinite(draft.port) || draft.port < 1 || draft.port > 65535) {
      setSaveError('端口必须在 1–65535 之间');
      return;
    }
    if (!Number.isFinite(draft.pollSeconds) || draft.pollSeconds < 5 || draft.pollSeconds > 300) {
      setSaveError('轮询间隔必须在 5–300 秒之间');
      return;
    }
    if (!Number.isFinite(draft.lowBatteryPct) || draft.lowBatteryPct < 5 || draft.lowBatteryPct > 90) {
      setSaveError('低电量告警阈值必须在 5%–90% 之间');
      return;
    }
    if (!Number.isFinite(draft.criticalBatteryPct) || draft.criticalBatteryPct < 3 || draft.criticalBatteryPct > 80) {
      setSaveError('自动关机电量阈值必须在 3%–80% 之间');
      return;
    }
    if (draft.criticalBatteryPct >= draft.lowBatteryPct) {
      setSaveError('自动关机电量阈值必须低于低电量告警阈值');
      return;
    }
    if (!Number.isFinite(draft.shutdownDelaySec) || draft.shutdownDelaySec < 10 || draft.shutdownDelaySec > 600) {
      setSaveError('关机缓冲时间必须在 10–600 秒之间');
      return;
    }
    setSaving(true);
    setSaveError('');
    setTestResult(null);
    try {
      const saved = await request<UPSStatusView>('/api/harbordesk/ups/settings', {
        method: 'PUT',
        body: JSON.stringify(draft),
      });
      setView(saved);
      setDraft(saved.settings);
      setNumText({});
      dirtyRef.current = false;
      setDirty(false);
      onToast('已保存 UPS 断电保护设置');
    } catch (e) {
      const msg = (e as Error).message;
      setSaveError(`保存失败：${msg}`);
      onToast(`保存失败：${msg}`);
    } finally {
      setSaving(false);
    }
  }

  async function handleTest() {
    if (testing) return;
    setTesting(true);
    setSaveError('');
    setTestResult(null);
    try {
      const res = await request<{ ok: boolean; reading: UPSReading }>(
        '/api/harbordesk/ups/test',
        {
          method: 'POST',
          body: JSON.stringify(draft),
        },
      );
      if (res.ok) {
        const charge =
          res.reading.batteryCharge != null ? `电量 ${res.reading.batteryCharge}%` : '';
        const model = [res.reading.manufacturer, res.reading.model].filter(Boolean).join(' ');
        const msg = `连接成功（${res.reading.statusRaw || res.reading.state}${charge ? ' · ' + charge : ''}${model ? ' · ' + model : ''}）`;
        setTestResult({ ok: true, text: msg });
        onToast(msg);
      } else {
        const msg = `连接失败：${res.reading.error || '无法读取 NUT 状态'}`;
        setTestResult({ ok: false, text: msg });
        onToast(msg);
      }
    } catch (e) {
      const msg = `测试失败：${(e as Error).message}`;
      setTestResult({ ok: false, text: msg });
      onToast(msg);
    } finally {
      setTesting(false);
    }
  }

  const reading = view?.reading;

  return (
    <div className="space-y-5 text-xs">
      {error && (
        <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3.5 text-[var(--danger)] flex flex-wrap items-center justify-between gap-2">
          <span>读取 UPS 状态失败：{error}</span>
          <button
            type="button"
            disabled={loading || refreshing}
            onClick={() => void load(true, true)}
            className="inline-flex items-center gap-1 text-xs font-medium underline cursor-pointer disabled:opacity-50"
          >
            <RefreshCw className={`w-3 h-3 ${loading || refreshing ? 'animate-spin' : ''}`} /> 重试
          </button>
        </div>
      )}

      {view?.autoShutdownArmed && (
        <div role="alert" className="rounded-xl border border-[var(--danger)]/50 bg-[var(--danger-soft)] p-4 text-[var(--danger)] flex items-center gap-3">
          <ShieldAlert className="w-5 h-5 shrink-0" />
          <div>
            <div className="font-semibold">市电中断且电量达到临界阈值，自动安全关机已倒计时！</div>
            <div className="mt-0.5">
              剩余缓冲约 {view.shutdownCountdownSec ?? 0} 秒。如市电恢复将自动取消。
            </div>
          </div>
        </div>
      )}

      {saveError && (
        <div role="alert" className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3.5 text-[var(--danger)]">
          {saveError}
        </div>
      )}

      {testResult && (
        <div
          role="status"
          className={`rounded-xl border px-3.5 py-2.5 ${
            testResult.ok
              ? 'border-[var(--success)]/35 bg-[var(--success-soft)] text-[var(--success)]'
              : 'border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)]'
          }`}
        >
          {testResult.text}
        </div>
      )}

      {/* Live Status Card */}
      {(section === 'all' || section === 'status') && <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 border-b border-[var(--border)]">
          <div className="flex flex-wrap items-center gap-2">
            <Zap className="w-4 h-4 text-[var(--accent)]" />
            <h2 className="text-sm font-semibold m-0">UPS 实时状态（NUT）</h2>
            {stateBadge(reading?.state ?? 'disabled')}
            {view && (
              <span className="px-2 py-0.5 rounded-full text-[10.5px] border border-[var(--border)] bg-[var(--surface-2)] text-[var(--fg-2)]">
                {view.upscReady ? 'NUT 客户端已就绪' : 'upsc 未安装'}
              </span>
            )}
          </div>
          <button
            type="button"
            disabled={loading || refreshing}
            onClick={() => void load(false, true)}
            className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading || refreshing ? 'animate-spin' : ''}`} /> 刷新
          </button>
        </div>

        <div className="p-5 space-y-4">
          <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-3">
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">电池电量</div>
              <div className="text-sm font-semibold font-mono-num mt-0.5">
                {reading?.batteryCharge != null ? `${reading.batteryCharge}%` : '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">预计续航</div>
              <div className="text-sm font-semibold font-mono-num mt-0.5">
                {formatRuntime(reading?.batteryRuntimeSec)}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">当前负载</div>
              <div className="text-sm font-semibold font-mono-num mt-0.5">
                {reading?.loadPct != null ? `${reading.loadPct}%` : '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">输入电压</div>
              <div className="text-sm font-semibold font-mono-num mt-0.5">
                {reading?.inputVoltage != null ? `${reading.inputVoltage} V` : '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">输出电压</div>
              <div className="text-sm font-semibold font-mono-num mt-0.5">
                {reading?.outputVoltage != null ? `${reading.outputVoltage} V` : '—'}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
              <div className="text-[11px] text-[var(--fg-3)]">设备型号</div>
              <div
                className="text-xs font-medium mt-1 truncate"
                title={[reading?.manufacturer, reading?.model].filter(Boolean).join(' ')}
              >
                {[reading?.manufacturer, reading?.model].filter(Boolean).join(' ') || '—'}
              </div>
            </div>
            {(reading?.batteryVoltage != null || reading?.temperatureC != null) && (
              <>
                {reading?.batteryVoltage != null && (
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
                    <div className="text-[11px] text-[var(--fg-3)]">电池电压</div>
                    <div className="text-sm font-semibold font-mono-num mt-0.5">{reading.batteryVoltage} V</div>
                  </div>
                )}
                {reading?.temperatureC != null && (
                  <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/55 px-3.5 py-2.5">
                    <div className="text-[11px] text-[var(--fg-3)]">UPS 温度</div>
                    <div className="text-sm font-semibold font-mono-num mt-0.5">{reading.temperatureC} °C</div>
                  </div>
                )}
              </>
            )}
          </div>

          {reading?.error && reading.state === 'unreachable' && (
            <div className="rounded-xl border border-[var(--warning)]/35 bg-[var(--warning-soft)] px-3.5 py-2.5 text-[var(--warning)]">
              最近一次检测失败（{reading.target}）：{reading.error}
            </div>
          )}
          {reading?.checkedAt && (
            <div className="text-[11px] text-[var(--fg-3)] font-mono-num">
              目标：{reading.target || `${draft.upsName}@${draft.host}:${draft.port}`} · 最近采样：{formatTime(reading.checkedAt)}
            </div>
          )}
        </div>
      </section>}

      {/* Settings Card */}
      {(section === 'all' || section === 'policy') && <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
          <div className="flex items-center gap-2">
            <BatteryCharging className="w-4 h-4 text-[var(--accent)]" />
            <h2 className="text-sm font-semibold m-0">断电保护与自动关机策略</h2>
            {dirty && (
              <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
                有未保存修改
              </span>
            )}
          </div>
          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={testing || saving}
              onClick={() => void handleTest()}
              className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            >
              <PlugZap className="w-3.5 h-3.5" /> {testing ? '检测中…' : '测试连接'}
            </button>
            <button
              type="button"
              disabled={saving || testing || !view || loading}
              onClick={() => void handleSave()}
              className="inline-flex items-center gap-1.5 h-8 px-3 rounded-[10px] bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold cursor-pointer disabled:opacity-40 transition-colors"
            >
              <Save className="w-3.5 h-3.5" /> {saving ? '保存中…' : '保存设置'}
            </button>
          </div>
        </div>

        <div className="p-5 space-y-4">
          <label className="flex items-center justify-between gap-4 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 px-4 py-3 cursor-pointer">
            <div>
              <div className="font-semibold text-[var(--fg)]">启用 UPS 实时监控与断电告警</div>
              <div className="text-[11px] text-[var(--fg-3)] mt-0.5">
                定时通过 NUT（upsc）监控市电、电池电量与续航，异常时联动通知通道发送告警
              </div>
            </div>
            <input
              type="checkbox"
              aria-label="启用 UPS 监控"
              checked={draft.enabled}
              onChange={(e) => update({ enabled: e.target.checked })}
              className="w-4 h-4 accent-[var(--accent)]"
            />
          </label>

          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">UPS 名称</span>
              <input
                type="text"
                aria-label="UPS 名称"
                value={draft.upsName}
                onChange={(e) => update({ upsName: e.target.value })}
                placeholder="ups"
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">NUT 服务器地址</span>
              <input
                type="text"
                aria-label="NUT 服务器地址"
                value={draft.host}
                onChange={(e) => update({ host: e.target.value })}
                placeholder="127.0.0.1"
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">NUT 端口</span>
              <input
                type="number"
                min={1}
                max={65535}
                aria-label="NUT 端口"
                value={numText.port ?? (Number.isFinite(draft.port) ? String(draft.port) : '')}
                onChange={(e) => updateNumber('port', e.target.value)}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">轮询间隔（秒）</span>
              <input
                type="number"
                min={5}
                max={300}
                aria-label="UPS 轮询间隔"
                value={numText.pollSeconds ?? (Number.isFinite(draft.pollSeconds) ? String(draft.pollSeconds) : '')}
                onChange={(e) => updateNumber('pollSeconds', e.target.value)}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">低电量告警阈值（%）</span>
              <input
                type="number"
                min={5}
                max={90}
                aria-label="低电量告警阈值"
                value={numText.lowBatteryPct ?? (Number.isFinite(draft.lowBatteryPct) ? String(draft.lowBatteryPct) : '')}
                onChange={(e) => updateNumber('lowBatteryPct', e.target.value)}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">自动关机电量阈值（%）</span>
              <input
                type="number"
                min={3}
                max={80}
                aria-label="自动关机电量阈值"
                value={numText.criticalBatteryPct ?? (Number.isFinite(draft.criticalBatteryPct) ? String(draft.criticalBatteryPct) : '')}
                onChange={(e) => updateNumber('criticalBatteryPct', e.target.value)}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">关机缓冲时间（秒）</span>
              <input
                type="number"
                min={10}
                max={600}
                aria-label="关机缓冲时间"
                value={numText.shutdownDelaySec ?? (Number.isFinite(draft.shutdownDelaySec) ? String(draft.shutdownDelaySec) : '')}
                onChange={(e) => updateNumber('shutdownDelaySec', e.target.value)}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
          </div>

          <label className="flex items-center justify-between gap-4 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/40 px-4 py-3 cursor-pointer">
            <div>
              <div className="font-semibold text-[var(--fg)]">电量达到临界阈值时自动安全关机</div>
              <div className="text-[11px] text-[var(--fg-3)] mt-0.5">
                市电中断且电量持续低于自动关机阈值（或 UPS 上报 LB）超过缓冲时间后，通过宿主机助手执行安全关机，防止数据盘异常断电损坏
              </div>
            </div>
            <input
              type="checkbox"
              aria-label="启用低电量自动关机"
              checked={draft.autoShutdown}
              onChange={(e) => update({ autoShutdown: e.target.checked })}
              className="w-4 h-4 accent-[var(--accent)]"
            />
          </label>

          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/45 p-3.5 text-[11px] text-[var(--fg-2)] space-y-1">
            <div className="font-semibold text-[var(--fg)]">NixOS 本地 USB UPS 接入提示</div>
            <div>
              若 UPS 通过 USB 直连本机，可在主机配置 <span className="font-mono-num">settings.nix</span> 中设置{' '}
              <span className="font-mono-num">ups = &#123; enable = true; driver = &quot;usbhid-ups&quot;; &#125;</span>
              （或网络 NUT 服务器 <span className="font-mono-num">mode = &quot;netclient&quot;; host = &quot;10.10.10.x&quot;;</span>）。
              若仅监听局域网中其他主机（如路由器/群晖）的 NUT 服务，直接在此填写服务器 IP 与名称即可。
            </div>
          </div>
        </div>
      </section>}
    </div>
  );
}
