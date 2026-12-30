import { useMemo, useState } from 'react';
import { Copy, Download, Plus } from 'lucide-react';
import { dockerRunToCompose } from '../dockerRun';
import { copyText } from '../lib/clipboard';
import { buttonClass } from './ManagementUI';

export function ComposeConverterPanel({
  onCreate,
}: {
  onCreate: (compose: string) => void;
}) {
  const [command, setCommand] = useState(
    'docker run -d --name uptime-kuma -p 3001:3001 -v kuma:/app/data --restart unless-stopped louislam/uptime-kuma:1',
  );
  const [message, setMessage] = useState('');
  const result = useMemo(() => {
    try {
      return { ...dockerRunToCompose(command), error: '' };
    } catch (e) {
      return { yaml: '', warnings: [], error: (e as Error).message };
    }
  }, [command]);
  return (
    <div className="space-y-3 text-xs">
      <p className="text-[var(--fg-2)]">
        在浏览器本地转换 docker run →
        compose.yaml。支持引号、多端口、多挂载与环境变量。
      </p>
      <textarea
        aria-label="docker run 命令"
        maxLength={32768}
        value={command}
        onChange={(e) => setCommand(e.target.value)}
        className="w-full min-h-28 rounded-xl border border-[var(--border)] bg-[var(--surface-2)] p-3 font-mono-num outline-none"
      />
      {result.error && (
        <p role="alert" className="text-[var(--danger)]">
          {result.error}
        </p>
      )}
      <pre className="rounded-[14px] bg-[var(--code-bg)] text-slate-200 p-4 whitespace-pre-wrap overflow-auto">
        {result.yaml || '等待有效命令'}
      </pre>
      {result.warnings.map((w) => (
        <p key={w} className="text-[var(--warning)]">
          {w}
        </p>
      ))}
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          disabled={!result.yaml}
          className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          onClick={() =>
            void copyText(result.yaml)
              .then(() => setMessage('已复制配置'))
              .catch(() => setMessage('复制失败，请手动复制'))
          }
        >
          <Copy className="w-3.5 h-3.5" /> 复制配置
        </button>
        <button
          type="button"
          disabled={!result.yaml}
          className={`inline-flex items-center gap-1.5 h-8 ${buttonClass}`}
          onClick={() => {
            const url = URL.createObjectURL(
              new Blob([result.yaml], { type: 'text/yaml' }),
            );
            const a = document.createElement('a');
            a.href = url;
            a.download = 'compose.yaml';
            a.click();
            window.setTimeout(() => URL.revokeObjectURL(url), 1000);
          }}
        >
          <Download className="w-3.5 h-3.5" /> 下载 YAML
        </button>
        <button
          type="button"
          disabled={!result.yaml}
          className="inline-flex items-center gap-1 h-8 px-3 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white text-xs font-semibold whitespace-nowrap shrink-0 cursor-pointer disabled:opacity-40 transition-colors"
          onClick={() => onCreate(result.yaml)}
        >
          <Plus className="w-3.5 h-3.5" /> 新建应用栈
        </button>
        <span role="status" className="text-[var(--fg-2)]">{message}</span>
      </div>
    </div>
  );
}
