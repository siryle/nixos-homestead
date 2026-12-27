import { useEffect, useRef, useState } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { Eraser, RefreshCw, Unplug } from 'lucide-react';
import { buttonClass } from './ManagementUI';
import {
  SHELL_TOKEN_KINDS,
  findShellPromptEnd,
  tokenizeShellLine,
  type ShellTokenKind,
} from '../shellHighlight';

type TermStatus = 'connecting' | 'connected' | 'disconnected' | 'error' | 'exited';

const TERM_THEME = {
  background: '#0c1220',
  foreground: '#d8dee9',
  cursor: '#60a5fa',
  cursorAccent: '#0c1220',
  selectionBackground: 'rgba(96, 165, 250, 0.30)',
  black: '#1e2636',
  red: '#e06c75',
  green: '#98c379',
  yellow: '#e5c07b',
  blue: '#61afef',
  magenta: '#c678dd',
  cyan: '#56b6c2',
  white: '#abb2bf',
  brightBlack: '#5c677d',
  brightRed: '#f07178',
  brightGreen: '#b5e890',
  brightYellow: '#f2cc8f',
  brightBlue: '#79b8ff',
  brightMagenta: '#d29bff',
  brightCyan: '#73daca',
  brightWhite: '#e6edf3',
};

function clearTerminalHighlights() {
  if (typeof CSS === 'undefined' || !('highlights' in CSS)) return;
  for (const kind of SHELL_TOKEN_KINDS) {
    CSS.highlights.delete(`hd-sh-${kind}`);
  }
}

function applyTerminalHighlights(term: Terminal, host: HTMLElement) {
  if (
    typeof CSS === 'undefined' ||
    !('highlights' in CSS) ||
    typeof Highlight === 'undefined'
  ) {
    return;
  }
  const buffer = term.buffer.active;
  if (buffer.type !== 'normal') {
    clearTerminalHighlights();
    return;
  }
  const rowsRoot = host.querySelector('.xterm-rows');
  if (!rowsRoot) return;

  const rangesByKind = new Map<ShellTokenKind, Range[]>();
  const reusableCell = buffer.getNullCell();
  const rowNodes = rowsRoot.children;

  for (let viewRow = 0; viewRow < rowNodes.length; viewRow += 1) {
    const rowEl = rowNodes[viewRow] as HTMLElement;
    const bufLine = buffer.getLine(buffer.viewportY + viewRow);
    if (!bufLine) continue;

    // Collect text node spans for this rendered row without mutating DOM
    const segments: Array<{ node: Text; start: number; end: number }> = [];
    let rawText = '';
    const walker = document.createTreeWalker(rowEl, NodeFilter.SHOW_TEXT);
    let current = walker.nextNode();
    while (current) {
      const node = current as Text;
      const len = node.data.length;
      if (len > 0) {
        segments.push({ node, start: rawText.length, end: rawText.length + len });
        rawText += node.data;
      }
      current = walker.nextNode();
    }
    if (segments.length === 0) continue;

    const normalized = rawText.replace(/\u00a0/g, ' ');
    const promptEnd = findShellPromptEnd(normalized);
    if (promptEnd === -1 || promptEnd >= normalized.length) continue;

    const cmdText = normalized.slice(promptEnd).replace(/\s+$/, '');
    if (!cmdText) continue;

    // Build UTF-16 offset -> default-fg map so explicit ANSI colors are preserved
    const defaultFg: boolean[] = [];
    for (let col = 0; col < bufLine.length; col += 1) {
      const cell = bufLine.getCell(col, reusableCell);
      if (!cell || cell.getWidth() === 0) continue;
      const charsLen = cell.getChars().length || 1;
      const isDef = cell.isFgDefault();
      for (let k = 0; k < charsLen; k += 1) defaultFg.push(isDef);
    }

    const tokens = tokenizeShellLine(cmdText);
    for (const tok of tokens) {
      const absStart = promptEnd + tok.start;
      const absEnd = promptEnd + tok.end;

      // Skip tokens that already carry explicit ANSI foreground colors
      let hasExplicitColor = false;
      for (let i = absStart; i < absEnd && i < defaultFg.length; i += 1) {
        if (!defaultFg[i]) {
          hasExplicitColor = true;
          break;
        }
      }
      if (hasExplicitColor) continue;

      let bucket = rangesByKind.get(tok.kind);
      if (!bucket) {
        bucket = [];
        rangesByKind.set(tok.kind, bucket);
      }
      for (const seg of segments) {
        if (seg.end <= absStart) continue;
        if (seg.start >= absEnd) break;
        const r = document.createRange();
        r.setStart(seg.node, Math.max(0, absStart - seg.start));
        r.setEnd(seg.node, Math.min(seg.end - seg.start, absEnd - seg.start));
        bucket.push(r);
      }
    }
  }

  for (const kind of SHELL_TOKEN_KINDS) {
    const key = `hd-sh-${kind}`;
    const ranges = rangesByKind.get(kind);
    if (ranges && ranges.length > 0) {
      CSS.highlights.set(key, new Highlight(...ranges));
    } else {
      CSS.highlights.delete(key);
    }
  }
}

const toolBtnClass = `inline-flex items-center justify-center gap-1.5 h-8 whitespace-nowrap shrink-0 ${buttonClass}`;

export function LocalTerminalView() {
  const hostRef = useRef<HTMLDivElement>(null);
  const socketRef = useRef<WebSocket | null>(null);
  const termRef = useRef<Terminal | null>(null);

  const [shellPref, setShellPref] = useState<'auto' | 'bash' | 'sh'>('auto');
  const [status, setStatus] = useState<TermStatus>('connecting');
  const [errorMsg, setErrorMsg] = useState('');
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (!hostRef.current) return;
    let disposed = false;

    const term = new Terminal({
      cursorBlink: true,
      convertEol: false,
      scrollback: 5000,
      fontSize: 15,
      lineHeight: 1.0,
      letterSpacing: 0,
      fontFamily:
        'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace',
      theme: TERM_THEME,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(hostRef.current);
    const hasVisibleSize = () =>
      Boolean(
        hostRef.current &&
          hostRef.current.clientWidth > 0 &&
          hostRef.current.clientHeight > 0,
      );
    if (hasVisibleSize()) {
      try {
        fit.fit();
      } catch {
        // Ignore initial fit failures before layout settles.
      }
    }
    termRef.current = term;

    const hostEl = hostRef.current;
    let highlightRaf = 0;
    const scheduleHighlight = () => {
      if (disposed || highlightRaf) return;
      highlightRaf = window.requestAnimationFrame(() => {
        highlightRaf = 0;
        if (!disposed) applyTerminalHighlights(term, hostEl);
      });
    };
    const renderDisposable = term.onRender(scheduleHighlight);
    const parsedDisposable = term.onWriteParsed(scheduleHighlight);
    const scrollDisposable = term.onScroll(scheduleHighlight);
    const resizeDisposable = term.onResize(scheduleHighlight);

    const wsUrl = `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/api/harbordesk/terminal/ws`;
    const ws = new WebSocket(wsUrl);
    socketRef.current = ws;
    ws.binaryType = 'arraybuffer';

    let ready = false;
    setStatus('connecting');
    setErrorMsg('');

    const sendSize = () => {
      if (disposed || !hasVisibleSize()) return;
      try {
        fit.fit();
      } catch {
        return;
      }
      if (ready && ws.readyState === WebSocket.OPEN) {
        ws.send(
          JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }),
        );
      }
    };

    const observer = new ResizeObserver(sendSize);
    observer.observe(hostRef.current);

    ws.onopen = () => {
      ws.send(
        JSON.stringify({
          type: 'connect',
          shell: shellPref,
          cols: term.cols || 80,
          rows: term.rows || 24,
        }),
      );
    };

    ws.onmessage = (event) => {
      if (disposed) return;
      if (event.data instanceof ArrayBuffer) {
        term.write(new Uint8Array(event.data));
        return;
      }
      try {
        const msg = JSON.parse(String(event.data)) as {
          type?: string;
          shell?: string;
          message?: string;
        };
        if (msg.type === 'ready') {
          ready = true;
          setStatus('connected');
          sendSize();
          term.focus();
        } else if (msg.type === 'error') {
          ready = false;
          setStatus('error');
          const text = msg.message || '终端连接失败';
          setErrorMsg(text);
          term.writeln(`\r\n\x1b[31m${text}\x1b[0m`);
        } else if (msg.type === 'exit') {
          ready = false;
          setStatus('exited');
          term.writeln('\r\n\x1b[90m[会话已结束]\x1b[0m');
        }
      } catch {
        setStatus('error');
      }
    };

    ws.onerror = () => {
      if (!disposed) {
        setStatus('error');
        setErrorMsg('连接失败，请确认管理员登录状态');
      }
    };

    ws.onclose = () => {
      ready = false;
      if (!disposed) {
        setStatus((cur) =>
          cur === 'connected' || cur === 'connecting' ? 'disconnected' : cur,
        );
      }
    };

    const inputDisposable = term.onData((data) => {
      if (ready && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'input', data }));
      }
    });

    return () => {
      disposed = true;
      if (highlightRaf) window.cancelAnimationFrame(highlightRaf);
      renderDisposable.dispose();
      parsedDisposable.dispose();
      scrollDisposable.dispose();
      resizeDisposable.dispose();
      clearTerminalHighlights();
      observer.disconnect();
      inputDisposable.dispose();
      ws.close();
      if (socketRef.current === ws) socketRef.current = null;
      if (termRef.current === term) termRef.current = null;
      term.dispose();
    };
  }, [shellPref, revision]);

  const badge =
    status === 'connected'
      ? {
          label: '已连接',
          cls: 'bg-[var(--success-soft)] text-[var(--success)]',
          dot: 'bg-[var(--success)]',
        }
      : status === 'connecting'
        ? {
            label: '连接中',
            cls: 'bg-[var(--accent-soft)] text-[var(--accent)]',
            dot: 'bg-[var(--accent)] animate-pulse',
          }
        : status === 'error'
          ? {
              label: errorMsg || '连接异常',
              cls: 'bg-[var(--danger-soft)] text-[var(--danger)]',
              dot: 'bg-[var(--danger)]',
            }
          : status === 'exited'
            ? {
                label: '会话已结束',
                cls: 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]',
                dot: 'bg-[var(--fg-3)]',
              }
            : {
                label: '已断开',
                cls: 'bg-[var(--surface-2)] text-[var(--fg-2)] border border-[var(--border)]',
                dot: 'bg-[var(--fg-3)]',
              };

  return (
    <div className="flex flex-col h-full min-h-0">
      <header className="hd-topbar hd-page-header">
        <div className="flex items-center gap-2.5 min-w-0 flex-1">
          <h1 className="hd-page-title">
            本地终端
          </h1>
          <span
            className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium max-w-[260px] shrink-0 ${badge.cls}`}
            title={badge.label}
          >
            <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${badge.dot}`} />
            <span className="truncate">{badge.label}</span>
          </span>
        </div>

        <div className="flex items-center gap-2 shrink-0">
          <select
            aria-label="Shell 解释器"
            value={shellPref}
            onChange={(e) =>
              setShellPref(e.target.value as 'auto' | 'bash' | 'sh')
            }
            className="h-8 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-xs font-medium text-[var(--fg)] shadow-[var(--shadow-sm)] outline-none transition-colors hover:bg-[var(--hover)] focus:border-[var(--accent)] shrink-0 cursor-pointer"
          >
            <option value="auto">自动</option>
            <option value="bash">bash</option>
            <option value="sh">sh</option>
          </select>
          <button
            type="button"
            onClick={() => termRef.current?.clear()}
            className={toolBtnClass}
          >
            <Eraser className="w-3.5 h-3.5 shrink-0" /> 清屏
          </button>
          <button
            type="button"
            onClick={() => setRevision((n) => n + 1)}
            className={toolBtnClass}
          >
            <RefreshCw className="w-3.5 h-3.5 shrink-0" /> 重连
          </button>
          {status === 'connected' && (
            <button
              type="button"
              onClick={() => socketRef.current?.close()}
              className={`${toolBtnClass} !text-[var(--danger)] hover:!bg-[var(--danger-soft)]`}
            >
              <Unplug className="w-3.5 h-3.5 shrink-0" /> 断开
            </button>
          )}
        </div>
      </header>

      <div className="flex-1 min-h-0 p-4 md:p-5 overflow-hidden">
        <div
          ref={hostRef}
          className="h-full w-full rounded-2xl border border-slate-800 bg-[#0c1220] p-3 overflow-hidden shadow-[0_12px_32px_-18px_rgba(15,23,42,0.55)]"
        />
      </div>
    </div>
  );
}
