import { useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import { buttonClass } from './ManagementUI';

export function ContainerConsole({ id }: { id: string }) {
  const host = useRef<HTMLDivElement>(null);
  const socket = useRef<WebSocket | null>(null);
  const [shell, setShell] = useState('/bin/sh');
  const [revision, setRevision] = useState(0);
  const [status, setStatus] = useState('正在连接');
  useEffect(() => {
    if (!host.current) return;
    let disposed = false;
    const term = new Terminal({
      cursorBlink: true,
      convertEol: false,
      scrollback: 5000,
      fontSize: 13,
      theme: { background: '#0f172a' },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host.current);
    try {
      fit.fit();
    } catch {
      // Container may not have measured dimensions yet.
    }
    const ws = new WebSocket(
      `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/api/docker/containers/${encodeURIComponent(id)}/console`,
    );
    socket.current = ws;
    ws.binaryType = 'arraybuffer';
    let ready = false;
    setStatus('正在连接');
    const sendSize = () => {
      if (!host.current || host.current.clientWidth === 0 || host.current.clientHeight === 0) {
        return;
      }
      try {
        fit.fit();
      } catch {
        return;
      }
      if (ready && ws.readyState === WebSocket.OPEN)
        ws.send(
          JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }),
        );
    };
    const observer = new ResizeObserver(sendSize);
    observer.observe(host.current);
    ws.onopen = () =>
      ws.send(
        JSON.stringify({
          type: 'connect',
          command: shell,
          cols: term.cols,
          rows: term.rows,
        }),
      );
    ws.onmessage = (event) => {
      if (disposed) return;
      if (event.data instanceof ArrayBuffer) {
        term.write(new Uint8Array(event.data));
        return;
      }
      try {
        const message = JSON.parse(event.data);
        if (message.type === 'ready') {
          ready = true;
          setStatus('已连接');
          sendSize();
          term.focus();
        }
        if (message.type === 'output') term.write(message.data);
        if (message.type === 'error') {
          setStatus(message.message);
          term.writeln('\r\n' + message.message);
        }
        if (message.type === 'exit') {
          ready = false;
          setStatus('会话已结束');
        }
      } catch {
        setStatus('终端消息格式错误');
      }
    };
    ws.onerror = () => {
      if (!disposed) setStatus('连接失败，请检查登录状态与 Docker 连接');
    };
    ws.onclose = () => {
      ready = false;
      if (!disposed)
        setStatus((current) => (current === '已连接' ? '已断开' : current));
    };
    const input = term.onData((data) => {
      if (ready && ws.readyState === WebSocket.OPEN)
        ws.send(JSON.stringify({ type: 'input', data }));
    });
    return () => {
      disposed = true;
      observer.disconnect();
      input.dispose();
      ws.close();
      socket.current = null;
      term.dispose();
    };
  }, [id, shell, revision]);
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-3 text-xs">
        <select
          aria-label="Shell"
          value={shell}
          onChange={(e) => setShell(e.target.value)}
          className="rounded-lg border border-[var(--border)] bg-[var(--surface)] p-2"
        >
          <option>/bin/sh</option>
          <option>/bin/bash</option>
          <option>/bin/ash</option>
        </select>
        <span role="status">{status}</span>
        <button type="button" className={buttonClass} onClick={() => setRevision((n) => n + 1)}>重新连接</button>
        <button type="button" className={buttonClass} onClick={() => socket.current?.close()}>断开</button>
      </div>
      <div
        ref={host}
        className="h-[420px] min-w-0 rounded-[14px] bg-[var(--code-bg)] p-2"
      />
    </div>
  );
}
