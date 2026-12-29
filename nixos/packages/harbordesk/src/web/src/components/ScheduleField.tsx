import { useEffect, useState } from 'react';
import { request } from '../api';
import {
  CRON_FIELDS,
  CRON_PRESETS,
  describeCron,
  isPresetSchedule,
  parseCron,
} from '../cron';
import { Modal } from './Modal';
import { buttonClass, fieldClass } from './ManagementUI';

export function ScheduleField({
  value,
  onChange,
  ariaLabel = '执行计划',
}: {
  value: string;
  onChange: (value: string) => void;
  ariaLabel?: string;
}) {
  const [open, setOpen] = useState(false),
    [draft, setDraft] = useState(isPresetSchedule(value) ? '0 3 * * *' : value);
  const [runs, setRuns] = useState<string[]>([]),
    [error, setError] = useState(''),
    [loading, setLoading] = useState(false);
  const parsed = parseCron(draft);
  useEffect(() => {
    if (!open || !parseCron(draft).ok) return;
    const controller = new AbortController();
    setRuns([]);
    setError('');
    setLoading(true);
    const timer = window.setTimeout(() => {
      void request<{ runs: string[] }>(
        '/api/docker/schedules/preview?cron=' + encodeURIComponent(draft),
        { signal: controller.signal },
      )
        .then((d) => {
          if (!controller.signal.aborted) setRuns(d.runs ?? []);
        })
        .catch((e) => {
          if (!controller.signal.aborted) setError(e.message);
        })
        .finally(() => {
          if (!controller.signal.aborted) setLoading(false);
        });
    }, 200);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [draft, open]);
  function edit() {
    if (!isPresetSchedule(value)) setDraft(value);
    setOpen(true);
  }
  return (
    <>
      <div className="flex flex-wrap gap-2 items-center">
        <select
          aria-label={ariaLabel}
          value={isPresetSchedule(value) ? value : 'cron'}
          onChange={(e) => {
            if (e.target.value === 'cron') edit();
            else onChange(e.target.value);
          }}
          className={`${fieldClass} h-9 flex-1 min-w-[180px]`}
        >
          <option value="off">关闭</option>
          <option value="daily">每天一次（24 小时间隔）</option>
          <option value="weekly">每周一次（7 天间隔）</option>
          <option value="cron">自定义 Cron</option>
        </select>
        {!isPresetSchedule(value) && (
          <button
            type="button"
            className={`${buttonClass} h-9 inline-flex items-center font-mono-num whitespace-nowrap shrink-0`}
            onClick={edit}
          >
            {value} · 编辑
          </button>
        )}
      </div>
      {open && (
        <Modal
          title="自定义执行计划"
          onClose={() => setOpen(false)}
          footer={
            <button
              disabled={!parsed.ok}
              className={buttonClass}
              onClick={() => {
                onChange(draft.trim());
                setOpen(false);
              }}
            >
              使用此计划
            </button>
          }
        >
          <div className="space-y-4 text-xs">
            <div className="flex flex-wrap gap-2">
              {CRON_PRESETS.map((p) => (
                <button
                  key={p.expr}
                  className={buttonClass}
                  onClick={() => setDraft(p.expr)}
                >
                  {p.label}
                </button>
              ))}
            </div>
            <label className="flex flex-col gap-1.5">
              Cron 表达式
              <input
                aria-label="Cron 表达式"
                className={fieldClass}
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                spellCheck={false}
              />
            </label>
            <div className="grid grid-cols-2 sm:grid-cols-5 gap-2">
              {CRON_FIELDS.map((f, i) => (
                <label key={f.key} className="flex flex-col gap-1.5">
                  {f.label}（{f.min}–{f.max}）
                  <input
                    aria-label={'Cron ' + f.label}
                    className={fieldClass}
                    value={draft.trim().split(/\s+/)[i] ?? '*'}
                    onChange={(e) => {
                      const parts = draft.trim().split(/\s+/);
                      while (parts.length < 5) parts.push('*');
                      parts[i] = e.target.value;
                      setDraft(parts.join(' '));
                    }}
                  />
                </label>
              ))}
            </div>
            <p className="text-[var(--fg-2)]">
              支持 *、列表 1,3,5、范围 1-5、步长 */10。日与星期同时指定时按 Cron
              的“任一满足”语义执行。
            </p>
            {!parsed.ok ? (
              <p role="alert" className="text-[var(--danger)]">
                {parsed.error}
              </p>
            ) : (
              <p>{describeCron(draft)}</p>
            )}
            <div>
              <h3 className="font-semibold">接下来执行时间（服务器时区）</h3>
              {loading && <p>正在计算…</p>}
              {error && (
                <p role="alert" className="text-[var(--danger)]">
                  {error}
                </p>
              )}
              {runs.map((r) => (
                <p key={r}>{r}</p>
              ))}
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}
