import { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  Download,
  FileSpreadsheet,
  Loader2,
  Search,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { fetchOfficeArrayBuffer } from '../lib/officeFetch';
import {
  colIndexToLetter,
  parseXlsxBuffer,
  sheetToCsv,
  type XlsxWorkbook,
} from '../lib/xlsx';

interface XlsxPreviewProps {
  url: string;
  name: string;
}

export function XlsxPreview({ url, name }: XlsxPreviewProps) {
  const [workbook, setWorkbook] = useState<XlsxWorkbook | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [sheetIdx, setSheetIdx] = useState(0);
  const [zoom, setZoom] = useState(100);
  const [search, setSearch] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    setWorkbook(null);
    setSheetIdx(0);
    setSearch('');
    setZoom(100);
    void fetchOfficeArrayBuffer(url, controller.signal)
      .then((buf) => {
        if (controller.signal.aborted) return;
        return parseXlsxBuffer(buf);
      })
      .then((wb) => {
        if (controller.signal.aborted || !wb) return;
        if (wb.sheets.length === 0) {
          throw new Error('未在工作簿中找到可读取的工作表');
        }
        setWorkbook(wb);
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          setError(
            e instanceof Error
              ? e.message
              : 'Excel 表格解析失败',
          );
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [url]);

  const activeSheet = workbook?.sheets[sheetIdx] ?? workbook?.sheets[0] ?? null;
  const query = search.trim().toLowerCase();

  const matchCount = useMemo(() => {
    if (!activeSheet || !query) return 0;
    let count = 0;
    for (const cell of activeSheet.cells.values()) {
      if (cell.text && cell.text.toLowerCase().includes(query)) count++;
    }
    return count;
  }, [activeSheet, query]);

  const handleExportCsv = () => {
    if (!activeSheet) return;
    const csv = sheetToCsv(activeSheet);
    const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' });
    const dlUrl = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = dlUrl;
    const base = name.replace(/\.xlsx$/i, '');
    a.download = `${base}-${activeSheet.name}.csv`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(dlUrl), 1000);
  };

  if (loading) {
    return (
      <div
        role="status"
        className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]"
      >
        <span className="inline-flex items-center gap-2">
          <Loader2 className="w-4 h-4 animate-spin text-[var(--accent)]" />
          正在解析 Excel 表格…
        </span>
      </div>
    );
  }

  if (error || !workbook || !activeSheet) {
    return (
      <div
        role="alert"
        className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] p-6 text-center text-xs text-[var(--danger)]"
      >
        {error || `无法预览 ${name}`}
      </div>
    );
  }

  const colIndices = Array.from({ length: activeSheet.colCount }, (_, i) => i);
  const rowIndices = Array.from({ length: activeSheet.rowCount }, (_, i) => i);

  return (
    <div className="flex-1 min-h-0 flex flex-col rounded-[14px] border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs shrink-0">
        <div className="flex items-center gap-2 min-w-0">
          <FileSpreadsheet className="w-4 h-4 text-[#16A34A] shrink-0" />
          <span className="font-medium text-[var(--fg)]">Excel 预览</span>
          <span className="px-2 py-0.5 rounded-full text-[10.5px] font-mono-num bg-[var(--surface)] border border-[var(--border)] text-[var(--fg-2)]">
            {activeSheet.totalRows} 行 × {activeSheet.totalCols} 列
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-1.5 shrink-0">
          <label className="relative flex items-center">
            <Search className="w-3.5 h-3.5 text-[var(--fg-3)] absolute left-2 pointer-events-none" />
            <input
              type="text"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="查找单元格…"
              aria-label="查找单元格"
              className="h-7 w-36 sm:w-44 pl-7 pr-6 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg)] outline-none focus:border-[var(--accent)]"
            />
            {search && (
              <button
                type="button"
                aria-label="清除搜索"
                onClick={() => setSearch('')}
                className="absolute right-1.5 text-[var(--fg-3)] hover:text-[var(--fg)] cursor-pointer"
              >
                <X className="w-3 h-3" />
              </button>
            )}
          </label>
          {query && (
            <span className="text-[11px] font-mono-num text-[var(--fg-2)]">
              {matchCount} 处匹配
            </span>
          )}
          <button
            type="button"
            onClick={handleExportCsv}
            title="导出当前工作表为 CSV"
            className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg-2)] hover:bg-[var(--hover)] cursor-pointer"
          >
            <Download className="w-3.5 h-3.5" /> CSV
          </button>
          <button
            type="button"
            aria-label="缩小表格"
            disabled={zoom <= 75}
            onClick={() => setZoom((z) => Math.max(75, z - 15))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
          >
            <ZoomOut className="w-3.5 h-3.5" />
          </button>
          <span className="text-[11px] font-mono-num text-[var(--fg-2)] w-10 text-center">
            {zoom}%
          </span>
          <button
            type="button"
            aria-label="放大表格"
            disabled={zoom >= 150}
            onClick={() => setZoom((z) => Math.min(150, z + 15))}
            className="w-7 h-7 rounded-lg grid place-items-center text-[var(--fg-2)] hover:bg-[var(--hover)] disabled:opacity-35 cursor-pointer"
          >
            <ZoomIn className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>

      {/* Truncation warnings */}
      {workbook.warnings.length > 0 && (
        <div
          role="status"
          className="flex items-center gap-2 px-3 py-1.5 border-b border-[var(--warning)]/30 bg-[var(--warning-soft)] text-[var(--warning)] text-[11px] shrink-0"
        >
          <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
          <span>{workbook.warnings.join(' · ')}</span>
        </div>
      )}

      {/* Spreadsheet Grid */}
      <div className="flex-1 min-h-0 overflow-auto bg-white text-slate-900">
        <table
          className="border-collapse table-fixed"
          style={{ fontSize: `${Math.round(12 * (zoom / 100))}px` }}
        >
          <colgroup>
            <col style={{ width: `${Math.max(40, Math.round(46 * (zoom / 100)))}px` }} />
            {colIndices.map((c) => {
              const w = activeSheet.colWidths[c] ?? 96;
              return (
                <col
                  key={c}
                  style={{ width: `${Math.round(w * (zoom / 100))}px` }}
                />
              );
            })}
          </colgroup>
          <thead className="sticky top-0 z-20">
            <tr>
              <th className="sticky left-0 z-30 h-7 bg-slate-100 border-b border-r border-slate-300 text-[10.5px] font-medium text-slate-500" />
              {colIndices.map((c) => (
                <th
                  key={c}
                  className="h-7 px-1 bg-slate-100 border-b border-r border-slate-300 text-[10.5px] font-medium text-slate-600 text-center select-none font-mono"
                >
                  {colIndexToLetter(c)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rowIndices.map((r) => {
              const rowH = activeSheet.rowHeights[r];
              return (
                <tr
                  key={r}
                  style={
                    rowH
                      ? { height: `${Math.round(rowH * (zoom / 100))}px` }
                      : undefined
                  }
                >
                  <th className="sticky left-0 z-10 px-1 bg-slate-100 border-b border-r border-slate-300 text-[10.5px] font-normal text-slate-500 text-center select-none font-mono">
                    {r + 1}
                  </th>
                  {colIndices.map((c) => {
                    const key = `${r}:${c}`;
                    if (activeSheet.mergedSkip.has(key)) return null;
                    const cell = activeSheet.cells.get(key);
                    const st = cell?.style;
                    const text = cell?.text ?? '';
                    const isMatch = Boolean(
                      query && text && text.toLowerCase().includes(query),
                    );
                    const defaultAlign =
                      cell?.type === 'number' || cell?.type === 'date'
                        ? 'right'
                        : cell?.type === 'boolean'
                          ? 'center'
                          : 'left';
                    const textDecoration = [
                      st?.underline ? 'underline' : '',
                      st?.strike ? 'line-through' : '',
                    ]
                      .filter(Boolean)
                      .join(' ');
                    return (
                      <td
                        key={c}
                        rowSpan={cell?.rowSpan}
                        colSpan={cell?.colSpan}
                        title={
                          cell?.formula
                            ? `=${cell.formula}${text ? ` → ${text}` : ''}`
                            : text || undefined
                        }
                        className={`px-1.5 py-0.5 align-middle overflow-hidden text-ellipsis ${
                          st?.wrapText ? 'whitespace-pre-wrap break-words' : 'whitespace-nowrap'
                        }`}
                        style={{
                          backgroundColor: isMatch
                            ? '#fef08a'
                            : st?.bgColor || '#ffffff',
                          color:
                            cell?.type === 'error'
                              ? '#dc2626'
                              : st?.fontColor || '#0f172a',
                          fontWeight: st?.bold ? 700 : 400,
                          fontStyle: st?.italic ? 'italic' : 'normal',
                          textDecoration: textDecoration || undefined,
                          textAlign: st?.alignH || defaultAlign,
                          verticalAlign: st?.alignV || 'middle',
                          borderTop: st?.borderTop || '1px solid #e2e8f0',
                          borderBottom: st?.borderBottom || '1px solid #e2e8f0',
                          borderLeft: st?.borderLeft || '1px solid #e2e8f0',
                          borderRight: st?.borderRight || '1px solid #e2e8f0',
                          fontSize: st?.fontSize
                            ? `${Math.round(st.fontSize * 1.15 * (zoom / 100))}px`
                            : undefined,
                        }}
                      >
                        {text}
                      </td>
                    );
                  })}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>

      {/* Bottom Sheet Tabs */}
      <div className="flex items-center gap-1 px-2 py-1.5 border-t border-[var(--border)] bg-[var(--surface-2)] overflow-x-auto shrink-0">
        {workbook.sheets.map((s, i) => (
          <button
            key={`${s.name}-${i}`}
            type="button"
            onClick={() => setSheetIdx(i)}
            className={`px-3 py-1 rounded-lg text-xs whitespace-nowrap cursor-pointer transition-colors ${
              i === sheetIdx
                ? 'bg-[var(--surface)] border border-[var(--border)] text-[#16A34A] font-semibold shadow-2xs'
                : 'text-[var(--fg-2)] hover:bg-[var(--hover)]'
            }`}
          >
            {s.name}
          </button>
        ))}
      </div>
    </div>
  );
}
