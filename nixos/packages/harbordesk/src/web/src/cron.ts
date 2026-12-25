export type CronFieldKey = 'minute' | 'hour' | 'dom' | 'month' | 'dow';

export type CronParsed = {
  ok: true;
  fields: [string, string, string, string, string];
  minute: Set<number>;
  hour: Set<number>;
  dom: Set<number>;
  month: Set<number>;
  dow: Set<number>;
  domStar: boolean;
  dowStar: boolean;
};

export type CronParseResult = CronParsed | { ok: false; error: string };

export const CRON_FIELDS: {
  key: CronFieldKey;
  label: string;
  unit: string;
  min: number;
  max: number;
  everyLabel: string;
}[] = [
  {
    key: 'minute',
    label: '分钟',
    unit: '分钟',
    min: 0,
    max: 59,
    everyLabel: '每分钟',
  },
  {
    key: 'hour',
    label: '小时',
    unit: '小时',
    min: 0,
    max: 23,
    everyLabel: '每小时',
  },
  {
    key: 'dom',
    label: '日期',
    unit: '天',
    min: 1,
    max: 31,
    everyLabel: '每天',
  },
  {
    key: 'month',
    label: '月份',
    unit: '个月',
    min: 1,
    max: 12,
    everyLabel: '每月',
  },
  {
    key: 'dow',
    label: '星期',
    unit: '天',
    min: 0,
    max: 6,
    everyLabel: '每天（不限星期）',
  },
];

export const CRON_PRESETS: { label: string; expr: string }[] = [
  { label: '每天 03:00', expr: '0 3 * * *' },
  { label: '每天 04:30', expr: '30 4 * * *' },
  { label: '每 6 小时', expr: '0 */6 * * *' },
  { label: '每 30 分钟', expr: '*/30 * * * *' },
  { label: '每周日 02:00', expr: '0 2 * * 0' },
  { label: '每月 1 日 03:00', expr: '0 3 1 * *' },
];

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'];

function parseIntStrict(value: string): number | null {
  if (!/^\d+$/.test(value)) return null;
  return Number(value);
}

function parseField(
  field: string,
  minVal: number,
  maxVal: number,
  mapSevenToZero: boolean,
): { values: Set<number>; isStar: boolean } | { error: string } {
  const values = new Set<number>();
  if (field === '*') {
    for (let v = minVal; v <= maxVal; v++)
      values.add(mapSevenToZero && v === 7 ? 0 : v);
    return { values, isStar: true };
  }
  for (const part of field.split(',')) {
    if (!part) return { error: '包含空项' };
    const stepParts = part.split('/');
    if (stepParts.length > 2) return { error: `无效步长 ${part}` };
    let step = 1;
    if (stepParts.length === 2) {
      const parsed = parseIntStrict(stepParts[1]);
      if (parsed === null || parsed < 1) return { error: `无效步长 ${part}` };
      step = parsed;
    }
    const rangeExpr = stepParts[0];
    let start: number, end: number;
    if (rangeExpr === '*') {
      start = minVal;
      end = maxVal;
    } else if (rangeExpr.includes('-')) {
      const bounds = rangeExpr.split('-');
      if (bounds.length !== 2) return { error: `无效范围 ${part}` };
      const a = parseIntStrict(bounds[0]),
        b = parseIntStrict(bounds[1]);
      if (a === null || b === null || a < minVal || b > maxVal || a > b)
        return { error: `范围超出 [${minVal}, ${maxVal}]：${part}` };
      start = a;
      end = b;
    } else {
      const v = parseIntStrict(rangeExpr);
      if (v === null || v < minVal || v > maxVal)
        return { error: `数值超出 [${minVal}, ${maxVal}]：${part}` };
      start = v;
      end = stepParts.length === 2 ? maxVal : v;
    }
    for (let v = start; v <= end; v += step) {
      values.add(mapSevenToZero && v === 7 ? 0 : v);
    }
  }
  return { values, isStar: field.startsWith('*') };
}

export function parseCron(expr: string): CronParseResult {
  const parts = expr.trim().split(/\s+/).filter(Boolean);
  if (parts.length !== 5)
    return {
      ok: false,
      error: 'Cron 表达式必须包含 5 个字段（分 时 日 月 周）',
    };
  const minute = parseField(parts[0], 0, 59, false);
  if ('error' in minute)
    return { ok: false, error: `分钟字段不合法：${minute.error}` };
  const hour = parseField(parts[1], 0, 23, false);
  if ('error' in hour)
    return { ok: false, error: `小时字段不合法：${hour.error}` };
  const dom = parseField(parts[2], 1, 31, false);
  if ('error' in dom)
    return { ok: false, error: `日期字段不合法：${dom.error}` };
  const month = parseField(parts[3], 1, 12, false);
  if ('error' in month)
    return { ok: false, error: `月份字段不合法：${month.error}` };
  const dow = parseField(parts[4], 0, 7, true);
  if ('error' in dow)
    return { ok: false, error: `星期字段不合法：${dow.error}` };
  return {
    ok: true,
    fields: [parts[0], parts[1], parts[2], parts[3], parts[4]],
    minute: minute.values,
    hour: hour.values,
    dom: dom.values,
    month: month.values,
    dow: dow.values,
    domStar: dom.isStar,
    dowStar: dow.isStar,
  };
}

const pad2 = (n: number) => String(n).padStart(2, '0');

export function describeCron(expr: string): string {
  const parsed = parseCron(expr);
  if (!parsed.ok) return expr;
  const [m, h, dom, mon, dow] = parsed.fields.map((field) =>
    field === '*/1' ? '*' : field,
  );
  if (m === '*' && h === '*' && dom === '*' && mon === '*' && dow === '*')
    return '每分钟';
  if (
    /^\*\/(\d+)$/.test(m) &&
    h === '*' &&
    dom === '*' &&
    mon === '*' &&
    dow === '*'
  ) {
    if (60 % Number(m.slice(2)) !== 0)
      return `每小时第 ${[...parsed.minute].map(pad2).join('、')} 分`;
    return `每 ${m.slice(2)} 分钟`;
  }
  if (
    /^\d+$/.test(m) &&
    /^\*\/(\d+)$/.test(h) &&
    dom === '*' &&
    mon === '*' &&
    dow === '*'
  ) {
    if (24 % Number(h.slice(2)) !== 0)
      return `每天 ${[...parsed.hour].map((hour) => `${pad2(hour)}:${pad2(Number(m))}`).join('、')}`;
    return m === '0'
      ? `每 ${h.slice(2)} 小时整点`
      : `每 ${h.slice(2)} 小时的第 ${pad2(Number(m))} 分`;
  }
  if (
    /^\d+$/.test(m) &&
    h === '*' &&
    dom === '*' &&
    mon === '*' &&
    dow === '*'
  ) {
    return m === '0' ? '每小时整点' : `每小时第 ${pad2(Number(m))} 分`;
  }
  const timePart =
    /^\d+$/.test(m) && /^\d+$/.test(h)
      ? `${pad2(Number(h))}:${pad2(Number(m))}`
      : `${h === '*' ? '每小时' : `${h}时`} ${m === '*' ? '每分' : `${m}分`}`;
  const monthPart = mon === '*' ? '' : `${mon}月 `;
  if (dom === '*' && dow === '*')
    return `${monthPart ? `${monthPart}` : '每天 '}${timePart}`;
  if (dom === '*' && !parsed.dowStar) {
    const days = [...parsed.dow]
      .sort((a, b) => a - b)
      .map((d) => WEEKDAYS[d])
      .join('、');
    return `${monthPart}每${days} ${timePart}`;
  }
  if (!parsed.domStar && dow === '*') {
    return `${mon === '*' ? '每月' : `${mon}月`} ${dom} 日 ${timePart}`;
  }
  return `${monthPart}${dom}日${parsed.domStar || parsed.dowStar ? '且' : '或'}星期(${dow}) ${timePart}`;
}

export function formatScheduleLabel(value: string | undefined): string {
  if (!value || value === 'off') return '尚未开启';
  if (value === 'daily') return '每天';
  if (value === 'weekly') return '每周';
  const parsed = parseCron(value);
  return parsed.ok ? describeCron(value) : value;
}

export function isPresetSchedule(value: string): boolean {
  return value === 'off' || value === 'daily' || value === 'weekly';
}
