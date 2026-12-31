import type { ReactNode } from 'react';
import type { Chart } from 'pptxtojson';

const palette = ['#4472c4', '#ed7d31', '#a5a5a5', '#ffc000', '#5b9bd5', '#70ad47'];

export function SlideChart({ chart, fallback = null }: { chart: Chart; fallback?: ReactNode }) {
  if (
    chart.chartType === 'comboChart' ||
    chart.chartType === 'bubbleChart' ||
    chart.chartType === 'scatterChart'
  )
    return <>{fallback}</>;
  const series = Array.isArray(chart.data)
    ? chart.data.filter((s) => s && Array.isArray(s.values))
    : [];
  const color = (i: number) => {
    const raw = chart.colors?.[i];
    return raw && /^#?[a-f\d]{6}$/i.test(raw)
      ? '#' + raw.replace(/^#/, '')
      : palette[i % palette.length];
  };
  const pie = /^(pie|doughnut)/.test(chart.chartType);
  const bar = chart.chartType.startsWith('bar');
  const horizontal = bar && chart.barDir === 'bar';
  if (!series.length || series.length > 100) return <>{fallback}</>;
  const values = series.flatMap((s) => s.values.map((v) => v?.y));
  const count = Math.max(0, ...series.map((s) => s.values.length));
  if (!count || values.length > 3000 || !values.every((v) => typeof v === 'number' && Number.isFinite(v)))
    return <>{fallback}</>;
  const label = (i: number) =>
    series[0].xlabels?.[series[0].values[i]?.x] ??
    series[0].xlabels?.[i] ??
    series[0].values[i]?.x ??
    String(i + 1);
  const min = Math.min(0, ...values);
  const max = Math.max(0, ...values);
  const scale = (v: number) => (v - min) / (max - min || 1);
  const y = (v: number) => 245 - scale(v) * 218;
  const x = (v: number) => 82 + scale(v) * 386;
  const sum = series[0].values.reduce((n, v) => n + Math.abs(v.y), 0);
  let offset = 0;
  return (
    <svg
      role="img"
      aria-label={series.map((s) => s.key).join('、') || '图表'}
      viewBox="0 0 480 300"
      style={{
        position: 'absolute',
        left: chart.left + 'pt',
        top: chart.top + 'pt',
        width: chart.width + 'pt',
        height: chart.height + 'pt',
        fontSize: 12,
        color: '#344054',
      }}
    >
      {pie ? (
        <>
          {sum > 0 &&
            series[0].values.map((v, i) => {
              const pct = (Math.abs(v.y) * 100) / sum;
              const start = offset;
              offset += pct;
              const ring = chart.chartType === 'doughnutChart';
              return (
                <circle
                  key={i}
                  cx="165"
                  cy="150"
                  r={ring ? 83 : 60}
                  fill="none"
                  stroke={color(i)}
                  strokeWidth={ring ? 70 : 120}
                  pathLength={100}
                  strokeDasharray={pct + ' ' + (100 - pct)}
                  strokeDashoffset={-start}
                  transform="rotate(-90 165 150)"
                >
                  <title>{`${label(i)} · ${v.y}`}</title>
                </circle>
              );
            })}
          {series[0].values.slice(0, 12).map((v, i) => (
            <g key={i} transform={'translate(310 ' + (36 + i * 21) + ')'}>
              <rect width="10" height="10" fill={color(i)} />
              <text x="16" y="10" fill="currentColor">
                {label(i)} · {v.y}
              </text>
            </g>
          ))}
        </>
      ) : (
        <>
          {Array.from({ length: 5 }, (_, i) => {
            const v = min + ((max - min || 1) * i) / 4;
            return (
              <g key={i}>
                <line
                  x1={horizontal ? x(v) : 50}
                  x2={horizontal ? x(v) : 470}
                  y1={horizontal ? 27 : y(v)}
                  y2={horizontal ? 245 : y(v)}
                  stroke="#d9dee6"
                />
                <text
                  x={horizontal ? x(v) : 44}
                  y={horizontal ? 263 : y(v) + 4}
                  textAnchor={horizontal ? 'middle' : 'end'}
                  fill="currentColor"
                >
                  {Number(v.toPrecision(3))}
                </text>
              </g>
            );
          })}
          {Array.from(
            { length: count },
            (_, i) =>
              i % Math.ceil(count / 8) === 0 && (
                <text
                  key={i}
                  x={horizontal ? 77 : 50 + ((i + 0.5) * 420) / count}
                  y={horizontal ? 31 + ((i + 0.5) * 218) / count : 263}
                  textAnchor={horizontal ? 'end' : 'middle'}
                  fill="currentColor"
                >
                  {String(label(i)).slice(0, 10)}
                </text>
              ),
          )}
          {series.map((s, j) => {
            const gap = (horizontal ? 218 : 420) / count;
            const width = (gap * 0.76) / series.length;
            const points = s.values.map((v, i) => 50 + (i + 0.5) * gap + ',' + y(v.y));
            return (
              <g key={j}>
                {!bar && chart.chartType.startsWith('area') && points.length > 0 && (
                  <polygon
                    fill={color(j)}
                    opacity=".28"
                    points={[
                      50 + gap * 0.5 + ',' + y(0),
                      ...points,
                      50 + (points.length - 0.5) * gap + ',' + y(0),
                    ].join(' ')}
                  />
                )}
                {!bar && points.length > 0 && (
                  <polyline
                    points={points.join(' ')}
                    fill="none"
                    stroke={color(j)}
                    strokeWidth="2.5"
                  />
                )}
                {s.values.map((v, i) => {
                  const pos = (horizontal ? 27 : 50) + (i + 0.12) * gap + j * width;
                  const title = <title>{`${s.key} · ${label(i)} · ${v.y}`}</title>;
                  return bar ? (
                    <rect
                      key={i}
                      x={horizontal ? Math.min(x(0), x(v.y)) : pos}
                      y={horizontal ? pos : Math.min(y(0), y(v.y))}
                      width={horizontal ? Math.abs(x(v.y) - x(0)) : width}
                      height={horizontal ? width : Math.abs(y(v.y) - y(0))}
                      fill={color(j)}
                    >
                      {title}
                    </rect>
                  ) : (
                    <circle key={i} cx={50 + (i + 0.5) * gap} cy={y(v.y)} r="2.8" fill={color(j)}>
                      {title}
                    </circle>
                  );
                })}
                {j < 5 && (
                  <g transform={'translate(' + (26 + j * 91) + ' 281)'}>
                    <rect width="10" height="10" fill={color(j)} />
                    <text x="14" y="10" fill="currentColor">
                      {s.key?.slice(0, 9)}
                    </text>
                  </g>
                )}
              </g>
            );
          })}
        </>
      )}
    </svg>
  );
}
