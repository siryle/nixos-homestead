import { useCallback, useEffect, useRef, useState, type CSSProperties } from 'react';
import {
  BellRing,
  ChevronDown,
  ChevronRight,
  Mail,
  MessageSquare,
  RefreshCw,
  Save,
  Search,
  Send,
  Trash2,
  Webhook,
} from 'lucide-react';
import { request } from '../api';
import { formatTime } from '../lib/format';
import { buttonClass, fieldClass } from './ManagementUI';

export type NotificationChannelId = 'webhook' | 'wecom' | 'telegram' | 'smtp';

export interface NotificationEvents {
  smart: boolean;
  temp: boolean;
  media: boolean;
  diskSpace: boolean;
  container: boolean;
  backup: boolean;
  imageUpdate: boolean;
  shareExpiry: boolean;
  nixosUpgrade: boolean;
  ups: boolean;
}

export interface NotificationWebhookConfig {
  enabled: boolean;
  url: string;
  hasSecret?: boolean;
}

export interface NotificationWecomConfig {
  enabled: boolean;
  corpId: string;
  agentId: number;
  hasSecret?: boolean;
  toUser: string;
  msgType: 'text' | 'markdown';
  apiBaseUrl: string;
}

export interface NotificationTelegramConfig {
  enabled: boolean;
  hasBotToken?: boolean;
  chatId: string;
}

export interface NotificationSmtpConfig {
  enabled: boolean;
  host: string;
  port: number;
  tlsMode: 'starttls' | 'tls' | 'none';
  username: string;
  hasPassword?: boolean;
  from: string;
  to: string;
}

export interface NotificationSettings {
  enabled: boolean;
  cooldownMinutes: number;
  tempThresholdC: number;
  diskFreePctThreshold: number;
  events: NotificationEvents;
  webhook: NotificationWebhookConfig;
  wecom: NotificationWecomConfig;
  telegram: NotificationTelegramConfig;
  smtp: NotificationSmtpConfig;
}

export interface NotificationDeliveryResult {
  channel: string;
  ok: boolean;
  error?: string;
}

export interface NotificationHistoryEntry {
  id?: string | number;
  at: string;
  event: string;
  severity: 'info' | 'warning' | 'critical' | string;
  title: string;
  body?: string;
  dedupKey?: string;
  test?: boolean;
  resolved?: boolean;
  results?: NotificationDeliveryResult[];
}

interface NotificationHistoryRow {
  key: string;
  event: string;
  severity: string;
  title: string;
  channel: string;
  ok: boolean | null;
  resolved?: boolean;
  at: string;
  error?: string;
}

const VALID_CHANNELS: readonly NotificationChannelId[] = [
  'webhook',
  'wecom',
  'telegram',
  'smtp',
];

const CHANNEL_LABELS: Record<NotificationChannelId, string> = {
  webhook: 'Webhook',
  wecom: '企业微信',
  telegram: 'Telegram',
  smtp: 'SMTP',
};

function formatChannelLabel(ch: string): string {
  return isNotificationChannelId(ch) ? CHANNEL_LABELS[ch] : ch;
}

function isNotificationChannelId(ch: string): ch is NotificationChannelId {
  return (VALID_CHANNELS as readonly string[]).includes(ch);
}

interface SecretDrafts {
  webhookSecret: string;
  clearWebhookSecret: boolean;
  wecomSecret: string;
  clearWecomSecret: boolean;
  telegramBotToken: string;
  clearTelegramBotToken: boolean;
  smtpPassword: string;
  clearSmtpPassword: boolean;
}

const EMPTY_SECRETS: SecretDrafts = {
  webhookSecret: '',
  clearWebhookSecret: false,
  wecomSecret: '',
  clearWecomSecret: false,
  telegramBotToken: '',
  clearTelegramBotToken: false,
  smtpPassword: '',
  clearSmtpPassword: false,
};

const DEFAULT_SETTINGS: NotificationSettings = {
  enabled: false,
  cooldownMinutes: 30,
  tempThresholdC: 55,
  diskFreePctThreshold: 10,
  events: {
    smart: true,
    temp: true,
    media: true,
    diskSpace: true,
    container: true,
    backup: true,
    imageUpdate: true,
    shareExpiry: false,
    nixosUpgrade: true,
    ups: true,
  },
  webhook: { enabled: false, url: '', hasSecret: false },
  wecom: {
    enabled: false,
    corpId: '',
    agentId: 0,
    hasSecret: false,
    toUser: '@all',
    msgType: 'text',
    apiBaseUrl: 'https://qyapi.weixin.qq.com',
  },
  telegram: { enabled: false, hasBotToken: false, chatId: '' },
  smtp: {
    enabled: false,
    host: '',
    port: 587,
    tlsMode: 'starttls',
    username: '',
    hasPassword: false,
    from: '',
    to: '',
  },
};

const EVENT_ITEMS: readonly (readonly [keyof NotificationEvents, string])[] = [
  ['smart', 'SMART 异常'],
  ['temp', '温度过高'],
  ['diskSpace', '磁盘空间不足'],
  ['media', '磁盘接入、移除及挂载异常'],
  ['container', '容器崩溃/不健康'],
  ['backup', '备份失败'],
  ['imageUpdate', '镜像更新失败'],
  ['shareExpiry', '外链分享即将到期（24 小时内）'],
  ['nixosUpgrade', 'NixOS 升级/回滚完成'],
  ['ups', 'UPS 断电与电量告警'],
];

const compactFilterBaseClass =
  'h-8 rounded-[10px] border border-[var(--border)] bg-[var(--surface-2)]/70 px-2.5 py-0 text-xs leading-none outline-none transition-colors focus:border-[var(--accent)] focus:bg-[var(--surface-solid)]';

const EVENT_SHORT_LABELS: Record<keyof NotificationEvents, string> = {
  smart: 'SMART 异常',
  temp: '温度过高',
  diskSpace: '空间不足',
  media: '磁盘事件',
  container: '容器异常',
  backup: '备份失败',
  imageUpdate: '镜像更新',
  shareExpiry: '分享到期',
  nixosUpgrade: 'NixOS 升级',
  ups: 'UPS 告警',
};

function formatEventLabel(event: string): string {
  if (event === 'test') return '测试通知';
  if (event === 'nixos') return EVENT_SHORT_LABELS.nixosUpgrade;
  return (EVENT_SHORT_LABELS as Record<string, string>)[event] ?? event;
}

function normalizeWecomMsgType(raw?: string): NotificationWecomConfig['msgType'] {
  return raw === 'markdown' ? 'markdown' : 'text';
}

function normalizeTlsMode(raw?: string): NotificationSmtpConfig['tlsMode'] {
  if (raw === 'tls' || raw === 'none' || raw === 'starttls') return raw;
  return 'starttls';
}

function normalizeSettings(raw?: Partial<NotificationSettings> | null): NotificationSettings {
  return {
    enabled: Boolean(raw?.enabled),
    cooldownMinutes:
      typeof raw?.cooldownMinutes === 'number' && Number.isFinite(raw.cooldownMinutes)
        ? raw.cooldownMinutes
        : DEFAULT_SETTINGS.cooldownMinutes,
    tempThresholdC:
      typeof raw?.tempThresholdC === 'number' && Number.isFinite(raw.tempThresholdC)
        ? raw.tempThresholdC
        : DEFAULT_SETTINGS.tempThresholdC,
    diskFreePctThreshold:
      typeof raw?.diskFreePctThreshold === 'number' &&
      Number.isFinite(raw.diskFreePctThreshold)
        ? raw.diskFreePctThreshold
        : DEFAULT_SETTINGS.diskFreePctThreshold,
    events: {
      ...DEFAULT_SETTINGS.events,
      ...(raw?.events ?? {}),
    },
    webhook: { ...DEFAULT_SETTINGS.webhook, ...(raw?.webhook ?? {}) },
    wecom: {
      ...DEFAULT_SETTINGS.wecom,
      ...(raw?.wecom ?? {}),
      msgType: normalizeWecomMsgType(raw?.wecom?.msgType),
    },
    telegram: { ...DEFAULT_SETTINGS.telegram, ...(raw?.telegram ?? {}) },
    smtp: {
      ...DEFAULT_SETTINGS.smtp,
      ...(raw?.smtp ?? {}),
      tlsMode: normalizeTlsMode(raw?.smtp?.tlsMode),
    },
  };
}

function flattenHistory(
  raw: NotificationHistoryEntry[] | { items?: NotificationHistoryEntry[] } | null | undefined,
): NotificationHistoryRow[] {
  const entries = Array.isArray(raw) ? raw : raw && Array.isArray(raw.items) ? raw.items : [];
  const rows: NotificationHistoryRow[] = [];
  entries.forEach((entry, entryIdx) => {
    const baseKey = String(entry.id ?? `${entry.at}-${entry.event}-${entryIdx}`);
    const results = Array.isArray(entry.results) ? entry.results : [];
    if (results.length === 0) {
      rows.push({
        key: baseKey,
        event: entry.event,
        severity: entry.severity,
        title: entry.title,
        channel: '—',
        ok: null,
        resolved: Boolean(entry.resolved),
        at: entry.at,
      });
      return;
    }
    results.forEach((r, resIdx) => {
      rows.push({
        key: `${baseKey}:${r.channel}:${resIdx}`,
        event: entry.event,
        severity: entry.severity,
        title: entry.title,
        channel: r.channel,
        ok: Boolean(r.ok),
        resolved: Boolean(entry.resolved),
        at: entry.at,
        error: r.error,
      });
    });
  });
  return rows;
}

function severityBadge(severity: string) {
  const s = severity.toLowerCase();
  if (s === 'critical' || s === 'error') {
    return (
      <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--danger-soft)] text-[var(--danger)]">
        严重
      </span>
    );
  }
  if (s === 'warning' || s === 'warn') {
    return (
      <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
        警告
      </span>
    );
  }
  return (
    <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--accent-soft)] text-[var(--accent)]">
      通知
    </span>
  );
}

function statusBadge(ok: boolean | null) {
  if (ok === true) {
    return (
      <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--success-soft)] text-[var(--success)]">
        已发送
      </span>
    );
  }
  if (ok === false) {
    return (
      <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--danger-soft)] text-[var(--danger)]">
        失败
      </span>
    );
  }
  return (
    <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--surface-2)] border border-[var(--border)] text-[var(--fg-2)]">
      无通道
    </span>
  );
}

function SecretField({
  label,
  value,
  hasSaved,
  clearChecked,
  placeholder,
  ariaLabel,
  disabled,
  onChange,
  onToggleClear,
}: {
  label: string;
  value: string;
  hasSaved: boolean;
  clearChecked: boolean;
  placeholder: string;
  ariaLabel: string;
  disabled: boolean;
  onChange: (next: string) => void;
  onToggleClear: (checked: boolean) => void;
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="font-medium text-[var(--fg-2)]">{label}</span>
        {hasSaved && (
          <label className="inline-flex items-center gap-1.5 text-[11px] text-[var(--fg-3)] cursor-pointer select-none">
            <input
              type="checkbox"
              disabled={disabled}
              checked={clearChecked}
              onChange={(e) => {
                onToggleClear(e.target.checked);
                if (e.target.checked) onChange('');
              }}
            />
            清除
          </label>
        )}
      </div>
      <input
        type="password"
        autoComplete="new-password"
        aria-label={ariaLabel}
        disabled={disabled || clearChecked}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        placeholder={hasSaved ? '已保存（留空保持不变）' : placeholder}
        className={`${fieldClass} h-9 font-mono-num disabled:opacity-55`}
      />
      {hasSaved && (
        <span className="text-[11px] text-[var(--fg-3)]">
          {clearChecked ? '保存后将清除已保存密钥' : '已保存（留空保持不变）'}
        </span>
      )}
    </div>
  );
}

export function NotificationsPanel({
  onToast,
  onDirtyChange,
}: {
  onToast: (msg: string) => void;
  onDirtyChange?: (dirty: boolean) => void;
}) {
  const [draft, setDraft] = useState<NotificationSettings>(DEFAULT_SETTINGS);
  const [secrets, setSecrets] = useState<SecretDrafts>(EMPTY_SECRETS);
  const [history, setHistory] = useState<NotificationHistoryRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [historyError, setHistoryError] = useState('');
  const [saving, setSaving] = useState(false);
  const [testingChannel, setTestingChannel] = useState<NotificationChannelId | 'all' | null>(null);
  const [testBanner, setTestBanner] = useState<{ ok: boolean; text: string } | null>(null);
  const [openChannels, setOpenChannels] = useState<Record<NotificationChannelId, boolean>>({
    webhook: false,
    wecom: false,
    telegram: false,
    smtp: false,
  });
  const [filterEvent, setFilterEvent] = useState('');
  const [filterSeverity, setFilterSeverity] = useState('');
  const [filterChannel, setFilterChannel] = useState('');
  const [filterStatus, setFilterStatus] = useState('');
  const [filterQuery, setFilterQuery] = useState('');
  const [confirmClear, setConfirmClear] = useState(false);
  const [clearingHistory, setClearingHistory] = useState(false);

  const dirtyRef = useRef(false);
  const filterMountedRef = useRef(false);
  const [dirty, setDirty] = useState(false);
  const onDirtyChangeRef = useRef(onDirtyChange);
  onDirtyChangeRef.current = onDirtyChange;

  useEffect(() => {
    onDirtyChangeRef.current?.(dirty);
  }, [dirty]);

  useEffect(() => {
    return () => {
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

  const markDirty = useCallback(() => {
    dirtyRef.current = true;
    setDirty(true);
  }, []);

  const loadHistory = useCallback(
    async (
      signal?: AbortSignal,
      overrides?: {
        event?: string;
        severity?: string;
        channel?: string;
        status?: string;
        q?: string;
      },
    ) => {
      const ev = overrides?.event ?? filterEvent;
      const sev = overrides?.severity ?? filterSeverity;
      const ch = overrides?.channel ?? filterChannel;
      const st = overrides?.status ?? filterStatus;
      const q = (overrides?.q ?? filterQuery).trim();
      const params = new URLSearchParams();
      if (ev) params.set('event', ev);
      if (sev) params.set('severity', sev);
      if (ch) params.set('channel', ch);
      if (st) params.set('status', st);
      if (q) params.set('q', q);
      const qs = params.toString();
      const url = qs
        ? `/api/harbordesk/notifications/history?${qs}`
        : '/api/harbordesk/notifications/history';
      try {
        const res = await request<
          NotificationHistoryEntry[] | { items?: NotificationHistoryEntry[] }
        >(url, { signal });
        if (!signal?.aborted) {
          setHistory(flattenHistory(res));
          setHistoryError('');
        }
      } catch (e) {
        if (!signal?.aborted) {
          setHistoryError((e as Error).message);
        }
      }
    },
    [filterEvent, filterSeverity, filterChannel, filterStatus, filterQuery],
  );

  const loadHistoryRef = useRef(loadHistory);
  loadHistoryRef.current = loadHistory;

  const loadAll = useCallback(
    async (opts?: { force?: boolean; signal?: AbortSignal }) => {
      if (opts?.force) {
        setLoading(true);
      } else {
        setRefreshing(true);
      }
      try {
        const raw = await request<NotificationSettings>(
          '/api/harbordesk/notifications/settings',
          { signal: opts?.signal },
        );
        if (!opts?.signal?.aborted) {
          if (opts?.force || !dirtyRef.current) {
            const normalized = normalizeSettings(raw);
            setDraft(normalized);
            setSecrets(EMPTY_SECRETS);
            dirtyRef.current = false;
            setDirty(false);
          }
          setLoadError('');
        }
      } catch (e) {
        if (!opts?.signal?.aborted) {
          setLoadError((e as Error).message);
        }
      } finally {
        if (!opts?.signal?.aborted) {
          setLoading(false);
          setRefreshing(false);
        }
      }
      await loadHistoryRef.current(opts?.signal);
    },
    [],
  );

  useEffect(() => {
    const controller = new AbortController();
    void loadAll({ force: true, signal: controller.signal });
    return () => controller.abort();
  }, [loadAll]);

  useEffect(() => {
    if (!filterMountedRef.current) {
      filterMountedRef.current = true;
      return;
    }
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void loadHistory(controller.signal);
    }, filterQuery ? 200 : 0);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [filterEvent, filterSeverity, filterChannel, filterStatus, filterQuery, loadHistory]);

  async function handleClearHistory() {
    if (clearingHistory) return;
    setClearingHistory(true);
    setHistoryError('');
    try {
      await request('/api/harbordesk/notifications/history', {
        method: 'DELETE',
      });
      setConfirmClear(false);
      onToast('已清空告警记录');
      await loadHistory();
    } catch (e) {
      const msg = (e as Error).message;
      setHistoryError(msg);
      onToast(`清空失败：${msg}`);
    } finally {
      setClearingHistory(false);
    }
  }

  const busy = saving || testingChannel !== null;

  const toggleChannelOpen = (ch: NotificationChannelId) => {
    setOpenChannels((prev) => ({ ...prev, [ch]: !prev[ch] }));
  };

  async function handleSave() {
    if (busy) return;
    if (draft.webhook.enabled && !/^https?:\/\//i.test(draft.webhook.url.trim())) {
      setOpenChannels((prev) => ({ ...prev, webhook: true }));
      setTestBanner({ ok: false, text: 'Webhook 已启用，请填写有效的 http(s):// 回调 URL' });
      return;
    }
    if (draft.wecom.enabled) {
      const hasWecomSecret = (Boolean(draft.wecom.hasSecret) && !secrets.clearWecomSecret) || Boolean(secrets.wecomSecret.trim());
      if (!draft.wecom.corpId.trim() || !(Number(draft.wecom.agentId) > 0) || !hasWecomSecret) {
        setOpenChannels((prev) => ({ ...prev, wecom: true }));
        setTestBanner({ ok: false, text: '企业微信已启用，请填写 CorpID、AgentID 与应用 Secret' });
        return;
      }
    }
    if (draft.telegram.enabled) {
      const hasTgToken = (Boolean(draft.telegram.hasBotToken) && !secrets.clearTelegramBotToken) || Boolean(secrets.telegramBotToken.trim());
      if (!draft.telegram.chatId.trim() || !hasTgToken) {
        setOpenChannels((prev) => ({ ...prev, telegram: true }));
        setTestBanner({ ok: false, text: 'Telegram 已启用，请填写 Bot Token 与 Chat ID' });
        return;
      }
    }
    if (draft.smtp.enabled) {
      const portNum = Math.round(Number(draft.smtp.port) || 0);
      if (!draft.smtp.host.trim() || portNum < 1 || portNum > 65535 || !draft.smtp.from.trim() || !draft.smtp.to.trim()) {
        setOpenChannels((prev) => ({ ...prev, smtp: true }));
        setTestBanner({ ok: false, text: 'SMTP 已启用，请填写主机、有效端口、发件人与收件人' });
        return;
      }
    }
    setSaving(true);
    setTestBanner(null);
    try {
      const payload = {
        enabled: draft.enabled,
        cooldownMinutes: Math.min(10080, Math.max(0, Math.round(Number(draft.cooldownMinutes) || 0))),
        tempThresholdC: Math.min(95, Math.max(30, Math.round(Number(draft.tempThresholdC) || 55))),
        diskFreePctThreshold: Math.min(
          50,
          Math.max(1, Math.round(Number(draft.diskFreePctThreshold) || 10)),
        ),
        events: { ...draft.events },
        webhook: {
          enabled: draft.webhook.enabled,
          url: draft.webhook.url.trim(),
          ...(secrets.clearWebhookSecret
            ? { clearSecret: true }
            : secrets.webhookSecret.trim()
              ? { secret: secrets.webhookSecret.trim() }
              : {}),
        },
        wecom: {
          enabled: draft.wecom.enabled,
          corpId: draft.wecom.corpId.trim(),
          agentId: Math.max(0, Math.round(Number(draft.wecom.agentId) || 0)),
          toUser: draft.wecom.toUser.trim() || '@all',
          msgType: draft.wecom.msgType,
          apiBaseUrl: draft.wecom.apiBaseUrl.trim() || 'https://qyapi.weixin.qq.com',
          ...(secrets.clearWecomSecret
            ? { clearSecret: true }
            : secrets.wecomSecret.trim()
              ? { secret: secrets.wecomSecret.trim() }
              : {}),
        },
        telegram: {
          enabled: draft.telegram.enabled,
          chatId: draft.telegram.chatId.trim(),
          ...(secrets.clearTelegramBotToken
            ? { clearBotToken: true }
            : secrets.telegramBotToken.trim()
              ? { botToken: secrets.telegramBotToken.trim() }
              : {}),
        },
        smtp: {
          enabled: draft.smtp.enabled,
          host: draft.smtp.host.trim(),
          port: Math.max(1, Math.min(65535, Math.round(Number(draft.smtp.port) || 587))),
          tlsMode: draft.smtp.tlsMode,
          username: draft.smtp.username.trim(),
          from: draft.smtp.from.trim(),
          to: draft.smtp.to.trim(),
          ...(secrets.clearSmtpPassword
            ? { clearPassword: true }
            : secrets.smtpPassword
              ? { password: secrets.smtpPassword }
              : {}),
        },
      };
      const saved = await request<NotificationSettings>(
        '/api/harbordesk/notifications/settings',
        {
          method: 'PUT',
          body: JSON.stringify(payload),
        },
      );
      setDraft(normalizeSettings(saved));
      setSecrets(EMPTY_SECRETS);
      dirtyRef.current = false;
      setDirty(false);
      setLoadError('');
      onToast('已保存通知与告警设置');
      setTestBanner({ ok: true, text: '通知与告警设置已保存' });
    } catch (e) {
      const msg = (e as Error).message;
      setTestBanner({ ok: false, text: `保存失败：${msg}` });
      onToast(`保存失败：${msg}`);
    } finally {
      setSaving(false);
    }
  }

  async function handleTest(channel?: NotificationChannelId) {
    if (busy) return;
    const hadUnsaved = dirtyRef.current;
    setTestingChannel(channel ?? 'all');
    setTestBanner(null);
    try {
      const res = await request<{
        message?: string;
        ok?: boolean;
        results?: NotificationDeliveryResult[];
      }>('/api/harbordesk/notifications/test', {
        method: 'POST',
        body: JSON.stringify(channel ? { channel } : {}),
      });
      const label = channel ? CHANNEL_LABELS[channel] : '全部通道';
      const detail =
        res?.message ||
        (Array.isArray(res?.results) && res.results.length > 0
          ? res.results
              .map((r) => `${formatChannelLabel(r.channel)}: ${r.ok ? '成功' : r.error || '失败'}`)
              .join('；')
          : `${label} 测试通知已发送`);
      const failed =
        res?.ok === false ||
        (Array.isArray(res?.results) && res.results.some((r) => !r.ok));
      const fullText = hadUnsaved
        ? `${detail}（提示：测试使用已保存的配置，请先点击「保存设置」使新改动生效）`
        : detail;
      setTestBanner({ ok: !failed, text: fullText });
      onToast(fullText);
      await loadHistory();
    } catch (e) {
      const msg = (e as Error).message;
      const fullText = hadUnsaved
        ? `测试发送失败：${msg}（当前有未保存修改，请先保存后再测试）`
        : `测试发送失败：${msg}`;
      setTestBanner({ ok: false, text: fullText });
      onToast(fullText);
    } finally {
      setTestingChannel(null);
    }
  }

  const updateWebhook = (patch: Partial<NotificationWebhookConfig>) => {
    markDirty();
    if (patch.enabled === true) {
      setOpenChannels((prev) => ({ ...prev, webhook: true }));
    }
    setDraft((prev) => ({ ...prev, webhook: { ...prev.webhook, ...patch } }));
  };
  const updateWecom = (patch: Partial<NotificationWecomConfig>) => {
    markDirty();
    if (patch.enabled === true) {
      setOpenChannels((prev) => ({ ...prev, wecom: true }));
    }
    setDraft((prev) => ({ ...prev, wecom: { ...prev.wecom, ...patch } }));
  };
  const updateTelegram = (patch: Partial<NotificationTelegramConfig>) => {
    markDirty();
    if (patch.enabled === true) {
      setOpenChannels((prev) => ({ ...prev, telegram: true }));
    }
    setDraft((prev) => ({ ...prev, telegram: { ...prev.telegram, ...patch } }));
  };
  const updateSmtp = (patch: Partial<NotificationSmtpConfig>) => {
    markDirty();
    if (patch.enabled === true) {
      setOpenChannels((prev) => ({ ...prev, smtp: true }));
    }
    setDraft((prev) => ({ ...prev, smtp: { ...prev.smtp, ...patch } }));
  };

  return (
    <div className="space-y-5 text-xs">
      {loadError && (
        <div
          role="alert"
          className="rounded-xl border border-[var(--danger)]/35 bg-[var(--danger-soft)] p-3.5 text-[var(--danger)] flex flex-wrap items-center justify-between gap-2"
        >
          <span>读取通知配置失败：{loadError}</span>
          <button
            type="button"
            onClick={() => void loadAll({ force: true })}
            className="text-xs underline cursor-pointer"
          >
            重试
          </button>
        </div>
      )}

      {testBanner && (
        <div
          role="status"
          className={`rounded-xl border px-3.5 py-2.5 text-xs ${
            testBanner.ok
              ? 'border-[var(--success)]/35 bg-[var(--success-soft)] text-[var(--success)]'
              : 'border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)]'
          }`}
        >
          {testBanner.text}
        </div>
      )}

      {/* Master Switch & Thresholds */}
      <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 border-b border-[var(--border)]">
          <div className="flex items-center gap-2">
            <BellRing className="w-4 h-4 text-[var(--accent)]" />
            <h2 className="text-sm font-semibold m-0">告警总开关与阈值</h2>
            {dirty && (
              <span className="px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--warning-soft)] text-[var(--warning)]">
                有未保存修改
              </span>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={busy || loading || refreshing}
              onClick={() => {
                if (dirtyRef.current) {
                  onToast('当前有未保存修改，已仅刷新告警记录（保存后可同步最新配置）');
                  void loadHistory();
                  return;
                }
                void loadAll({ force: false });
              }}
              className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading || refreshing ? 'animate-spin' : ''}`} /> 刷新
            </button>
            <button
              type="button"
              disabled={busy || loading}
              onClick={() => void handleTest()}
              className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
            >
              <Send className="w-3.5 h-3.5" />
              {testingChannel === 'all' ? '测试中…' : '发送全部测试'}
            </button>
            <button
              type="button"
              disabled={busy || loading}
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
              <div className="text-xs font-semibold text-[var(--fg)]">启用系统告警通知</div>
              <div className="text-[11px] text-[var(--fg-3)] mt-0.5">
                开启后，下方勾选的事件将按冷却时间推送到已启用的通道
              </div>
            </div>
            <input
              type="checkbox"
              aria-label="启用告警通知"
              disabled={busy}
              checked={draft.enabled}
              onChange={(e) => {
                markDirty();
                setDraft((prev) => ({ ...prev, enabled: e.target.checked }));
              }}
              className="w-4 h-4 accent-[var(--accent)]"
            />
          </label>

          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">告警冷却时间（分钟）</span>
              <input
                type="number"
                min={0}
                max={10080}
                disabled={busy}
                aria-label="告警冷却时间"
                value={draft.cooldownMinutes}
                onChange={(e) => {
                  markDirty();
                  setDraft((prev) => ({ ...prev, cooldownMinutes: Number(e.target.value) }));
                }}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">磁盘温度阈值（°C）</span>
              <input
                type="number"
                min={30}
                max={95}
                disabled={busy}
                aria-label="磁盘温度阈值"
                value={draft.tempThresholdC}
                onChange={(e) => {
                  markDirty();
                  setDraft((prev) => ({ ...prev, tempThresholdC: Number(e.target.value) }));
                }}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
            <label className="flex flex-col gap-1.5">
              <span className="font-medium text-[var(--fg-2)]">磁盘剩余空间阈值（%）</span>
              <input
                type="number"
                min={1}
                max={50}
                disabled={busy}
                aria-label="磁盘剩余空间阈值"
                value={draft.diskFreePctThreshold}
                onChange={(e) => {
                  markDirty();
                  setDraft((prev) => ({
                    ...prev,
                    diskFreePctThreshold: Number(e.target.value),
                  }));
                }}
                className={`${fieldClass} h-9 font-mono-num`}
              />
            </label>
          </div>
        </div>
      </section>

      {/* Event Subscriptions */}
      <section className="rounded-[14px] hd-card p-5 flex flex-col gap-3">
        <h2 className="text-sm font-semibold m-0">订阅事件</h2>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2.5">
          {EVENT_ITEMS.map(([key, label]) => (
            <label
              key={key}
              className="flex items-center gap-2.5 rounded-xl border border-[var(--border)] bg-[var(--surface-2)]/35 px-3.5 py-2.5 hover:bg-[var(--hover)]/60 cursor-pointer transition-colors"
            >
              <input
                type="checkbox"
                disabled={busy}
                checked={draft.events[key]}
                onChange={(e) => {
                  markDirty();
                  setDraft((prev) => ({
                    ...prev,
                    events: { ...prev.events, [key]: e.target.checked },
                  }));
                }}
                className="shrink-0 accent-[var(--accent)]"
              />
              <span className="min-w-0 font-medium text-[var(--fg)] leading-snug">{label}</span>
            </label>
          ))}
        </div>
      </section>

      {/* 4 Channel Cards */}
      <div className="grid grid-cols-1 xl:grid-cols-2 gap-4">
        {/* Webhook */}
        <section className="rounded-[14px] hd-card overflow-hidden">
          <div className={`flex items-center justify-between gap-2 px-4 py-3 ${openChannels.webhook ? 'border-b border-[var(--border)]' : ''}`}>
            <button
              type="button"
              aria-expanded={openChannels.webhook}
              aria-controls="notif-panel-webhook"
              onClick={() => toggleChannelOpen('webhook')}
              className="flex items-center gap-2 font-semibold text-xs text-[var(--fg)] cursor-pointer min-w-0"
            >
              {openChannels.webhook ? (
                <ChevronDown className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              ) : (
                <ChevronRight className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              )}
              <Webhook className="w-4 h-4 text-[var(--accent)] shrink-0" />
              <span>Webhook</span>
              {!openChannels.webhook && draft.webhook.url && (
                <span className="text-[11px] font-normal text-[var(--fg-3)] font-mono-num truncate max-w-[180px]">
                  {draft.webhook.url.replace(/^https?:\/\//, '')}
                </span>
              )}
            </button>
            <div className="flex items-center gap-2 shrink-0">
              <label
                className={`inline-flex items-center gap-1.5 h-7 px-2.5 rounded-[10px] border text-xs font-medium leading-none select-none transition-colors cursor-pointer ${
                  draft.webhook.enabled
                    ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent)]'
                    : 'border-[var(--border)] bg-[var(--surface-2)]/60 text-[var(--fg-2)] hover:bg-[var(--hover)]'
                }`}
              >
                <input
                  type="checkbox"
                  aria-label="启用 Webhook"
                  disabled={busy}
                  checked={draft.webhook.enabled}
                  onChange={(e) => updateWebhook({ enabled: e.target.checked })}
                  className="w-3.5 h-3.5 m-0 accent-[var(--accent)]"
                />
                <span>启用</span>
              </label>
              <button
                type="button"
                disabled={busy}
                aria-label="测试 Webhook"
                onClick={() => void handleTest('webhook')}
                className={`${buttonClass} h-7 px-3`}
              >
                {testingChannel === 'webhook' ? '测试中…' : '测试'}
              </button>
            </div>
          </div>
          {openChannels.webhook && (
            <div id="notif-panel-webhook" className="p-4 space-y-3">
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">回调 URL</span>
                <input
                  type="url"
                  aria-label="Webhook URL"
                  disabled={busy}
                  value={draft.webhook.url}
                  onChange={(e) => updateWebhook({ url: e.target.value })}
                  placeholder="https://hooks.example.com/harbordesk"
                  className={`${fieldClass} h-9 font-mono-num`}
                />
              </label>
              <SecretField
                label="HMAC 签名密钥（可选）"
                ariaLabel="Webhook Secret"
                value={secrets.webhookSecret}
                hasSaved={Boolean(draft.webhook.hasSecret)}
                clearChecked={secrets.clearWebhookSecret}
                placeholder="留空则不签名"
                disabled={busy}
                onChange={(val) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, webhookSecret: val }));
                }}
                onToggleClear={(checked) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, clearWebhookSecret: checked }));
                }}
              />
            </div>
          )}
        </section>

        {/* WeCom / 企业微信 */}
        <section className="rounded-[14px] hd-card overflow-hidden">
          <div className={`flex items-center justify-between gap-2 px-4 py-3 ${openChannels.wecom ? 'border-b border-[var(--border)]' : ''}`}>
            <button
              type="button"
              aria-expanded={openChannels.wecom}
              aria-controls="notif-panel-wecom"
              onClick={() => toggleChannelOpen('wecom')}
              className="flex items-center gap-2 font-semibold text-xs text-[var(--fg)] cursor-pointer min-w-0"
            >
              {openChannels.wecom ? (
                <ChevronDown className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              ) : (
                <ChevronRight className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              )}
              <MessageSquare className="w-4 h-4 text-[var(--accent)] shrink-0" />
              <span>企业微信</span>
              {!openChannels.wecom && draft.wecom.corpId && (
                <span className="text-[11px] font-normal text-[var(--fg-3)] font-mono-num truncate max-w-[160px]">
                  {draft.wecom.corpId}{draft.wecom.agentId ? ` · ${draft.wecom.agentId}` : ''}
                </span>
              )}
            </button>
            <div className="flex items-center gap-2 shrink-0">
              <label
                className={`inline-flex items-center gap-1.5 h-7 px-2.5 rounded-[10px] border text-xs font-medium leading-none select-none transition-colors cursor-pointer ${
                  draft.wecom.enabled
                    ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent)]'
                    : 'border-[var(--border)] bg-[var(--surface-2)]/60 text-[var(--fg-2)] hover:bg-[var(--hover)]'
                }`}
              >
                <input
                  type="checkbox"
                  aria-label="启用企业微信"
                  disabled={busy}
                  checked={draft.wecom.enabled}
                  onChange={(e) => updateWecom({ enabled: e.target.checked })}
                  className="w-3.5 h-3.5 m-0 accent-[var(--accent)]"
                />
                <span>启用</span>
              </label>
              <button
                type="button"
                disabled={busy}
                aria-label="测试企业微信"
                onClick={() => void handleTest('wecom')}
                className={`${buttonClass} h-7 px-3`}
              >
                {testingChannel === 'wecom' ? '测试中…' : '测试'}
              </button>
            </div>
          </div>
          {openChannels.wecom && (
            <div id="notif-panel-wecom" className="p-4 space-y-3">
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">CorpID（企业 ID）</span>
                  <input
                    type="text"
                    aria-label="企业微信 CorpID"
                    disabled={busy}
                    value={draft.wecom.corpId}
                    onChange={(e) => updateWecom({ corpId: e.target.value })}
                    placeholder="ww..."
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">AgentID（应用 ID）</span>
                  <input
                    type="number"
                    min={1}
                    aria-label="企业微信 AgentID"
                    disabled={busy}
                    value={draft.wecom.agentId || ''}
                    onChange={(e) =>
                      updateWecom({ agentId: Math.max(0, Number(e.target.value) || 0) })
                    }
                    placeholder="1000002"
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
              </div>
              <SecretField
                label="应用 Secret"
                ariaLabel="企业微信 Secret"
                value={secrets.wecomSecret}
                hasSaved={Boolean(draft.wecom.hasSecret)}
                clearChecked={secrets.clearWecomSecret}
                placeholder="自建应用 Secret"
                disabled={busy}
                onChange={(val) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, wecomSecret: val }));
                }}
                onToggleClear={(checked) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, clearWecomSecret: checked }));
                }}
              />
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">接收成员 (ToUser)</span>
                  <input
                    type="text"
                    aria-label="企业微信接收成员"
                    disabled={busy}
                    value={draft.wecom.toUser}
                    onChange={(e) => updateWecom({ toUser: e.target.value })}
                    placeholder="@all 或 zhangsan|lisi"
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">消息格式</span>
                  <select
                    aria-label="企业微信消息格式"
                    disabled={busy}
                    value={draft.wecom.msgType}
                    onChange={(e) =>
                      updateWecom({ msgType: normalizeWecomMsgType(e.target.value) })
                    }
                    className={`${fieldClass} h-9 cursor-pointer`}
                  >
                    <option value="text">纯文本（兼容微信插件）</option>
                    <option value="markdown">Markdown（仅企业微信）</option>
                  </select>
                </label>
              </div>
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">API 地址（可选，用于固定 IP 代理）</span>
                <input
                  type="url"
                  aria-label="企业微信 API 地址"
                  disabled={busy}
                  value={draft.wecom.apiBaseUrl}
                  onChange={(e) => updateWecom({ apiBaseUrl: e.target.value })}
                  placeholder="https://qyapi.weixin.qq.com"
                  className={`${fieldClass} h-9 font-mono-num`}
                />
              </label>
            </div>
          )}
        </section>

        {/* Telegram */}
        <section className="rounded-[14px] hd-card overflow-hidden">
          <div className={`flex items-center justify-between gap-2 px-4 py-3 ${openChannels.telegram ? 'border-b border-[var(--border)]' : ''}`}>
            <button
              type="button"
              aria-expanded={openChannels.telegram}
              aria-controls="notif-panel-telegram"
              onClick={() => toggleChannelOpen('telegram')}
              className="flex items-center gap-2 font-semibold text-xs text-[var(--fg)] cursor-pointer min-w-0"
            >
              {openChannels.telegram ? (
                <ChevronDown className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              ) : (
                <ChevronRight className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              )}
              <Send className="w-4 h-4 text-[var(--accent)] shrink-0" />
              <span>Telegram</span>
              {!openChannels.telegram && draft.telegram.chatId && (
                <span className="text-[11px] font-normal text-[var(--fg-3)] font-mono-num truncate max-w-[160px]">
                  {draft.telegram.chatId}
                </span>
              )}
            </button>
            <div className="flex items-center gap-2 shrink-0">
              <label
                className={`inline-flex items-center gap-1.5 h-7 px-2.5 rounded-[10px] border text-xs font-medium leading-none select-none transition-colors cursor-pointer ${
                  draft.telegram.enabled
                    ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent)]'
                    : 'border-[var(--border)] bg-[var(--surface-2)]/60 text-[var(--fg-2)] hover:bg-[var(--hover)]'
                }`}
              >
                <input
                  type="checkbox"
                  aria-label="启用 Telegram"
                  disabled={busy}
                  checked={draft.telegram.enabled}
                  onChange={(e) => updateTelegram({ enabled: e.target.checked })}
                  className="w-3.5 h-3.5 m-0 accent-[var(--accent)]"
                />
                <span>启用</span>
              </label>
              <button
                type="button"
                disabled={busy}
                aria-label="测试 Telegram"
                onClick={() => void handleTest('telegram')}
                className={`${buttonClass} h-7 px-3`}
              >
                {testingChannel === 'telegram' ? '测试中…' : '测试'}
              </button>
            </div>
          </div>
          {openChannels.telegram && (
            <div id="notif-panel-telegram" className="p-4 space-y-3">
              <SecretField
                label="Bot Token"
                ariaLabel="Telegram Bot Token"
                value={secrets.telegramBotToken}
                hasSaved={Boolean(draft.telegram.hasBotToken)}
                clearChecked={secrets.clearTelegramBotToken}
                placeholder="123456:ABC-DEF..."
                disabled={busy}
                onChange={(val) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, telegramBotToken: val }));
                }}
                onToggleClear={(checked) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, clearTelegramBotToken: checked }));
                }}
              />
              <label className="flex flex-col gap-1.5">
                <span className="font-medium text-[var(--fg-2)]">Chat ID</span>
                <input
                  type="text"
                  aria-label="Telegram Chat ID"
                  disabled={busy}
                  value={draft.telegram.chatId}
                  onChange={(e) => updateTelegram({ chatId: e.target.value })}
                  placeholder="-1001234567890"
                  className={`${fieldClass} h-9 font-mono-num`}
                />
              </label>
            </div>
          )}
        </section>

        {/* SMTP */}
        <section className="rounded-[14px] hd-card overflow-hidden">
          <div className={`flex items-center justify-between gap-2 px-4 py-3 ${openChannels.smtp ? 'border-b border-[var(--border)]' : ''}`}>
            <button
              type="button"
              aria-expanded={openChannels.smtp}
              aria-controls="notif-panel-smtp"
              onClick={() => toggleChannelOpen('smtp')}
              className="flex items-center gap-2 font-semibold text-xs text-[var(--fg)] cursor-pointer min-w-0"
            >
              {openChannels.smtp ? (
                <ChevronDown className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              ) : (
                <ChevronRight className="w-3.5 h-3.5 text-[var(--fg-3)]" />
              )}
              <Mail className="w-4 h-4 text-[var(--accent)] shrink-0" />
              <span>SMTP 邮件</span>
              {!openChannels.smtp && draft.smtp.host && (
                <span className="text-[11px] font-normal text-[var(--fg-3)] font-mono-num truncate max-w-[160px]">
                  {draft.smtp.host}
                </span>
              )}
            </button>
            <div className="flex items-center gap-2 shrink-0">
              <label
                className={`inline-flex items-center gap-1.5 h-7 px-2.5 rounded-[10px] border text-xs font-medium leading-none select-none transition-colors cursor-pointer ${
                  draft.smtp.enabled
                    ? 'border-[var(--accent)]/40 bg-[var(--accent-soft)] text-[var(--accent)]'
                    : 'border-[var(--border)] bg-[var(--surface-2)]/60 text-[var(--fg-2)] hover:bg-[var(--hover)]'
                }`}
              >
                <input
                  type="checkbox"
                  aria-label="启用 SMTP"
                  disabled={busy}
                  checked={draft.smtp.enabled}
                  onChange={(e) => updateSmtp({ enabled: e.target.checked })}
                  className="w-3.5 h-3.5 m-0 accent-[var(--accent)]"
                />
                <span>启用</span>
              </label>
              <button
                type="button"
                disabled={busy}
                aria-label="测试 SMTP"
                onClick={() => void handleTest('smtp')}
                className={`${buttonClass} h-7 px-3`}
              >
                {testingChannel === 'smtp' ? '测试中…' : '测试'}
              </button>
            </div>
          </div>
          {openChannels.smtp && (
            <div id="notif-panel-smtp" className="p-4 space-y-3">
              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <label className="flex flex-col gap-1.5 sm:col-span-2">
                  <span className="font-medium text-[var(--fg-2)]">SMTP 主机</span>
                  <input
                    type="text"
                    aria-label="SMTP 主机"
                    disabled={busy}
                    value={draft.smtp.host}
                    onChange={(e) => updateSmtp({ host: e.target.value })}
                    placeholder="smtp.example.com"
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">端口</span>
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    aria-label="SMTP 端口"
                    disabled={busy}
                    value={draft.smtp.port}
                    onChange={(e) => updateSmtp({ port: Number(e.target.value) })}
                    className={`${fieldClass} h-9 font-mono-num`}
                  />
                </label>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">加密方式</span>
                  <select
                    aria-label="SMTP 加密方式"
                    disabled={busy}
                    value={draft.smtp.tlsMode}
                    onChange={(e) =>
                      updateSmtp({ tlsMode: e.target.value as NotificationSmtpConfig['tlsMode'] })
                    }
                    className={`${fieldClass} h-9`}
                  >
                    <option value="starttls">STARTTLS</option>
                    <option value="tls">TLS (SMTPS)</option>
                    <option value="none">不加密</option>
                  </select>
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">用户名</span>
                  <input
                    type="text"
                    aria-label="SMTP 用户名"
                    disabled={busy}
                    value={draft.smtp.username}
                    onChange={(e) => updateSmtp({ username: e.target.value })}
                    className={`${fieldClass} h-9`}
                  />
                </label>
              </div>
              <SecretField
                label="SMTP 密码 / 授权码"
                ariaLabel="SMTP 密码"
                value={secrets.smtpPassword}
                hasSaved={Boolean(draft.smtp.hasPassword)}
                clearChecked={secrets.clearSmtpPassword}
                placeholder="输入密码或应用授权码"
                disabled={busy}
                onChange={(val) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, smtpPassword: val }));
                }}
                onToggleClear={(checked) => {
                  markDirty();
                  setSecrets((s) => ({ ...s, clearSmtpPassword: checked }));
                }}
              />
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">发件人 (From)</span>
                  <input
                    type="email"
                    aria-label="SMTP 发件人"
                    disabled={busy}
                    value={draft.smtp.from}
                    onChange={(e) => updateSmtp({ from: e.target.value })}
                    placeholder="nas@example.com"
                    className={`${fieldClass} h-9`}
                  />
                </label>
                <label className="flex flex-col gap-1.5">
                  <span className="font-medium text-[var(--fg-2)]">收件人 (To)</span>
                  <input
                    type="text"
                    aria-label="SMTP 收件人"
                    disabled={busy}
                    value={draft.smtp.to}
                    onChange={(e) => updateSmtp({ to: e.target.value })}
                    placeholder="admin@example.com"
                    className={`${fieldClass} h-9`}
                  />
                </label>
              </div>
            </div>
          )}
        </section>
      </div>

      {/* History */}
      <section className="rounded-[14px] hd-card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--border)]">
          <h2 className="text-sm font-semibold m-0">最近告警记录</h2>
          <div className="flex flex-wrap items-center gap-2">
            {confirmClear ? (
              <div className="inline-flex items-center gap-1.5">
                <span className="text-[11px] text-[var(--danger)]">确认清空全部记录？</span>
                <button
                  type="button"
                  disabled={clearingHistory}
                  onClick={() => void handleClearHistory()}
                  className="inline-flex items-center gap-1 h-7 px-2.5 rounded-[10px] border border-[var(--danger)]/35 bg-[var(--danger-soft)] text-[var(--danger)] text-xs font-medium cursor-pointer disabled:opacity-40"
                >
                  {clearingHistory ? '清空中…' : '确认清空'}
                </button>
                <button
                  type="button"
                  disabled={clearingHistory}
                  onClick={() => setConfirmClear(false)}
                  className={`h-7 px-2.5 ${buttonClass}`}
                >
                  取消
                </button>
              </div>
            ) : (
              <button
                type="button"
                disabled={busy || clearingHistory || history.length === 0}
                onClick={() => setConfirmClear(true)}
                className={`inline-flex items-center gap-1.5 h-7 px-2.5 ${buttonClass}`}
              >
                <Trash2 className="w-3 h-3" /> 清空记录
              </button>
            )}
            <button
              type="button"
              disabled={busy}
              onClick={() => void loadHistory()}
              className={`inline-flex items-center gap-1.5 h-7 px-2.5 ${buttonClass}`}
            >
              <RefreshCw className="w-3 h-3" /> 刷新记录
            </button>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2 px-5 py-2.5 border-b border-[var(--border)] bg-[var(--surface-2)]/35">
          <select
            aria-label="按事件筛选"
            value={filterEvent}
            onChange={(e) => setFilterEvent(e.target.value)}
            style={{ fieldSizing: 'content' } as CSSProperties}
            className={`${compactFilterBaseClass} shrink-0 w-auto max-w-[126px] pr-6 cursor-pointer`}
          >
            <option value="">全部事件</option>
            {EVENT_ITEMS.map(([key]) => (
              <option key={key} value={key}>
                {EVENT_SHORT_LABELS[key]}
              </option>
            ))}
          </select>
          <select
            aria-label="按级别筛选"
            value={filterSeverity}
            onChange={(e) => setFilterSeverity(e.target.value)}
            style={{ fieldSizing: 'content' } as CSSProperties}
            className={`${compactFilterBaseClass} shrink-0 w-auto max-w-[102px] pr-6 cursor-pointer`}
          >
            <option value="">全部级别</option>
            <option value="info">通知</option>
            <option value="warning">警告</option>
            <option value="critical">严重</option>
          </select>
          <select
            aria-label="按通道筛选"
            value={filterChannel}
            onChange={(e) => setFilterChannel(e.target.value)}
            style={{ fieldSizing: 'content' } as CSSProperties}
            className={`${compactFilterBaseClass} shrink-0 w-auto max-w-[102px] pr-6 cursor-pointer`}
          >
            <option value="">全部通道</option>
            {VALID_CHANNELS.map((ch) => (
              <option key={ch} value={ch}>
                {CHANNEL_LABELS[ch]}
              </option>
            ))}
          </select>
          <select
            aria-label="按状态筛选"
            value={filterStatus}
            onChange={(e) => setFilterStatus(e.target.value)}
            style={{ fieldSizing: 'content' } as CSSProperties}
            className={`${compactFilterBaseClass} shrink-0 w-auto max-w-[102px] pr-6 cursor-pointer`}
          >
            <option value="">全部状态</option>
            <option value="ok">成功</option>
            <option value="fail">失败</option>
          </select>
          <div className="relative flex-1 min-w-[150px]">
            <Search className="w-3.5 h-3.5 text-[var(--fg-3)] pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2" />
            <input
              type="search"
              aria-label="搜索告警记录"
              value={filterQuery}
              onChange={(e) => setFilterQuery(e.target.value)}
              placeholder="搜索标题 / 错误…"
              className={`${compactFilterBaseClass} w-full pl-8 pr-2.5`}
            />
          </div>
        </div>
        {historyError && (
          <p role="alert" className="px-5 py-2.5 m-0 text-[var(--danger)]">
            加载记录失败：{historyError}
          </p>
        )}
        {history.length === 0 ? (
          <div className="px-4 py-8 text-center text-xs text-[var(--fg-3)]">
            暂无告警发送记录
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-xs border-collapse">
              <thead className="bg-[var(--surface-2)]/70 text-[var(--fg-3)]">
                <tr>
                  <th className="text-left px-4 py-2 font-medium whitespace-nowrap">事件</th>
                  <th className="text-left px-3 py-2 font-medium whitespace-nowrap">级别</th>
                  <th className="text-left px-3 py-2 font-medium whitespace-nowrap">标题</th>
                  <th className="text-left px-3 py-2 font-medium whitespace-nowrap">通道</th>
                  <th className="text-left px-3 py-2 font-medium whitespace-nowrap">状态</th>
                  <th className="text-left px-3 py-2 font-medium whitespace-nowrap">时间</th>
                  <th className="text-left px-3 py-2 font-medium whitespace-nowrap">错误详情</th>
                  <th className="text-right px-4 py-2 font-medium whitespace-nowrap">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border)]">
                {history.map((row) => {
                  const canRetry =
                    row.ok === false && isNotificationChannelId(row.channel);
                  return (
                    <tr key={row.key}>
                      <td className="px-4 py-2 whitespace-nowrap">{formatEventLabel(row.event)}</td>
                      <td className="px-3 py-2 whitespace-nowrap">{severityBadge(row.severity)}</td>
                      <td className="px-3 py-2 max-w-[220px] truncate" title={row.title}>
                        {row.title}
                      </td>
                      <td className="px-3 py-2 font-mono-num whitespace-nowrap">{formatChannelLabel(row.channel)}</td>
                      <td className="px-3 py-2 whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          {statusBadge(row.ok)}
                          {row.resolved && (
                            <span className="inline-flex items-center px-2 py-0.5 rounded-full text-[10.5px] font-medium bg-[var(--success-soft)] text-[var(--success)]">
                              已恢复
                            </span>
                          )}
                        </div>
                      </td>
                      <td className="px-3 py-2 font-mono-num whitespace-nowrap text-[var(--fg-2)]">
                        {formatTime(row.at)}
                      </td>
                      <td
                        className="px-3 py-2 text-[var(--danger)] max-w-[240px] truncate"
                        title={row.error || ''}
                      >
                        {row.error || '—'}
                      </td>
                      <td className="px-4 py-2 text-right whitespace-nowrap">
                        {canRetry ? (
                          <button
                            type="button"
                            disabled={busy}
                            onClick={() => void handleTest(row.channel as NotificationChannelId)}
                            className={`h-7 px-2.5 text-[11px] ${buttonClass}`}
                          >
                            {testingChannel === row.channel ? '重试中…' : '重试测试'}
                          </button>
                        ) : (
                          <span className="text-[var(--fg-3)]">—</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
