import type { DemoFile } from '../types';

export function fileTypeLabel(f: DemoFile): string {
  if (f.kind === 'dir') return '文件夹';
  if (f.kind === 'img') return '图片';
  if (f.kind === 'vid') return '视频';
  if (f.kind === 'audio') return '音频';
  if (f.kind === 'pdf') return 'PDF 文档';
  if (f.kind === 'archive') return '压缩包';
  if (f.kind === 'dxf') return 'CAD 图纸';
  if (f.kind === 'vsdx') return 'Visio 图表';
  if (f.kind === 'docx') return 'Word 文档';
  if (f.kind === 'xlsx') return 'Excel 表格';
  if (f.kind === 'pptx') return 'PowerPoint 演示文稿';
  if (f.kind === 'md') return 'Markdown 文档';
  if (f.kind === 'yaml') return 'YAML 文件';
  if (f.kind === 'json') return 'JSON 文件';
  if (f.kind === 'env') return '环境配置';
  const dot = f.name.lastIndexOf('.');
  if (dot > 0 && dot < f.name.length - 1) {
    return `${f.name.slice(dot + 1).toUpperCase().slice(0, 6)} 文件`;
  }
  return '文件';
}

export function formatFileTimestamp(raw?: string, fallback = ''): string {
  if (raw) {
    const d = new Date(raw);
    if (!Number.isNaN(d.getTime())) {
      const p = (n: number) => String(n).padStart(2, '0');
      return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
    }
  }
  return fallback && fallback !== '—' ? fallback : '';
}

export const MONO_META_KEYS = new Set([
  '大小',
  '修改时间',
  '创建日期',
  '最近访问时间',
  '权限',
]);

export function detectCodeLanguageLabel(name: string): string | null {
  const lower = name.toLowerCase();
  const base = lower.split('/').pop() ?? lower;
  if (/\.json$/.test(base)) return 'JSON';
  if (/\.ya?ml$/.test(base)) return 'YAML';
  if (/\.(sh|bash|zsh|ash|ksh)$/.test(base)) return 'Shell';
  if (base === 'dockerfile' || base.startsWith('dockerfile.')) return 'Dockerfile';
  if (base === 'caddyfile' || base === 'nginx.conf' || /\.nginx$/.test(base)) return 'Config';
  if (base === '.env' || base.endsWith('.env') || base.includes('.env.')) return 'Env';
  if (/\.toml$/.test(base)) return 'TOML';
  if (/\.(ini|cfg|conf|properties|service|timer|socket|mount)$/.test(base)) return 'INI';
  if (/\.(html?)$/.test(base)) return 'HTML';
  if (/\.(xml|svg|plist)$/.test(base)) return 'XML';
  if (/\.(md|markdown|mdx)$/.test(base)) return 'Markdown';
  if (/\.(css|scss|less)$/.test(base)) return 'CSS';
  if (/\.sql$/.test(base)) return 'SQL';
  if (/\.log$/.test(base)) return 'Log';
  if (/\.(ts|tsx)$/.test(base)) return 'TypeScript';
  if (/\.(js|jsx|mjs|cjs)$/.test(base)) return 'JavaScript';
  if (/\.pyw?$/.test(base)) return 'Python';
  if (/\.go$/.test(base)) return 'Go';
  if (/\.rs$/.test(base)) return 'Rust';
  if (/\.(c|h)$/.test(base)) return 'C';
  if (/\.(cc|cpp|hpp)$/.test(base)) return 'C++';
  if (/\.java$/.test(base)) return 'Java';
  if (/\.nix$/.test(base)) return 'Nix';
  return null;
}
