import { ExternalLink } from 'lucide-react';
import type { LiveContainer } from '../types';

function portLink(container: LiveContainer, port: LiveContainer['portMappings'][number], hostIp: string) {
  if (container.state !== 'running') return { reason: '容器未运行' };
  if (port.protocol !== 'tcp') return { reason: '不支持浏览器访问' };
  const binding = (port.hostIp || '').replace(/^\[|\]$/g, '');
  if (port.localOnly || /^127\./.test(binding) || binding === '::1') return { reason: '仅绑定宿主机回环地址' };
  if (port.ambiguous) return { reason: '绑定了多个地址' };
  if (port.hostPort.includes('-')) return { reason: '端口范围' };
  if (!/^\d+$/.test(port.hostPort) || Number(port.hostPort) < 1 || Number(port.hostPort) > 65535) return { reason: '无有效发布端口' };
  const target = (binding && binding !== '0.0.0.0' && binding !== '::' ? binding : hostIp).replace(/^\[|\]$/g, '');
  if (!target || target === '0.0.0.0' || target === '::') return { reason: '尚未配置宿主机 IP' };
  if (/[\s/\\?#@]/.test(target)) return { reason: '宿主机地址无效' };
  const scheme = port.hostPort === '443' || port.containerPort === '443' ? 'https' : 'http';
  try {
    const url = new URL(`${scheme}://${target.includes(':') ? `[${target}]` : target}:${port.hostPort}/`);
    return { href: url.href };
  } catch {
    return { reason: '宿主机地址无效' };
  }
}

export function ContainerPortMappings({ container, hostIp = '' }: { container: LiveContainer; hostIp?: string }) {
  const macvlanNets = (container.networks ?? []).filter(
    (n) => n.driver === 'macvlan' && n.ipAddress,
  );
  if (!container.portMappings?.length) {
    if (macvlanNets.length > 0) {
      return (
        <div className="flex flex-col items-start gap-1">
          {macvlanNets.map((n) => (
            <span
              key={n.name}
              title={`macvlan 网络 ${n.name}${n.gateway ? ` · 网关 ${n.gateway}` : ''}`}
              className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--accent-soft)] text-[var(--accent)] text-[11px] font-mono-num"
            >
              {n.ipAddress}
              <span className="text-[10px] opacity-75">· {n.name}</span>
            </span>
          ))}
        </div>
      );
    }
    return <>{container.ports || '—'}</>;
  }
  return <div className="flex flex-col items-start gap-1">
    {container.portMappings.map((port, index) => {
      const label = `${port.hostPort} → ${port.containerPort}/${port.protocol}`;
      const { href, reason } = portLink(container, port, hostIp);
      return href ? <a key={index} href={href} target="_blank" rel="noopener noreferrer" title={href}
        aria-label={`打开 ${container.name} 端口 ${port.hostPort}，新标签页`}
        className="inline-flex items-center gap-1 text-[var(--accent)] hover:underline focus-visible:outline-2 focus-visible:outline-offset-2">
        {label}<ExternalLink className="w-3 h-3 shrink-0" aria-hidden="true" />
      </a> : <span key={index} title={reason}>{label}</span>;
    })}
    {macvlanNets.map((n) => (
      <span
        key={n.name}
        title={`macvlan 网络 ${n.name}${n.gateway ? ` · 网关 ${n.gateway}` : ''}`}
        className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--accent-soft)] text-[var(--accent)] text-[11px] font-mono-num"
      >
        {n.ipAddress}
        <span className="text-[10px] opacity-75">· {n.name}</span>
      </span>
    ))}
  </div>;
}
