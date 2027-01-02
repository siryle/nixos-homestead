import { request } from './api';
import { formatBytes, formatTime } from './lib/format';
import { resolveShareURL } from './lib/shareLinks';
import type {
  AuthUser,
  DemoAutomation,
  DemoFile,
  DemoImage,
  DemoMount,
  DemoNetwork,
  DemoRegistryAccount,
  DemoShare,
  DemoSnapshot,
  DemoStack,
  DemoTrashItem,
  DemoVolume,
  LiveContainer,
  LiveWorkspace,
} from './types';

async function apiReq<T>(url: string, init?: RequestInit): Promise<T> {
  const data = await request<T>(url, init);
  if (
    url.startsWith('/api/docker/') &&
    init?.method &&
    (data as { id?: string }).id
  ) {
    window.dispatchEvent(
      new CustomEvent('harbordesk:task', {
        detail: { ...(data as object), id: 'container:' + (data as { id: string }).id },
      }),
    );
  }
  return data;
}

// StackPier backend reports stack/container memory in MiB (bytes / 1024^2).
export function memoryBytes(valueMb: number | null | undefined): number | null {
  if (valueMb == null || !Number.isFinite(valueMb)) return null;
  return valueMb * 1024 ** 2;
}

export function formatMemory(
  valueMb: number | null | undefined,
  digits = 1,
): string {
  const bytes = memoryBytes(valueMb);
  if (bytes === null || bytes <= 0) return '—';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.max(
    0,
    Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1),
  );
  return `${(bytes / 1024 ** i).toFixed(i ? digits : 0)} ${units[i]}`;
}

function fileKind(
  name: string,
  isDir: boolean,
): { kind: DemoFile['kind']; cat: DemoFile['cat'] } {
  if (isDir) return { kind: 'dir', cat: 'dir' };
  const lower = name.toLowerCase();
  if (/\.(png|jpe?g|webp|gif|svg|bmp|avif|heic)$/.test(lower))
    return { kind: 'img', cat: 'img' };
  if (/\.(mp4|mkv|webm|mov|avi|flv|m4v|m2ts|wmv|rmvb|rm|vob|mpg|mpeg)$/.test(lower))
    return { kind: 'vid', cat: 'vid' };
  if (/\.(mp3|m4a|aac|flac|wav|ogg|opus|wma|ape|cue|wv|tta|dsf|dff)$/.test(lower))
    return { kind: 'audio', cat: 'audio' };
  if (lower.endsWith('.pdf')) return { kind: 'pdf', cat: 'pdf' };
  if (lower.endsWith('.dxf')) return { kind: 'dxf', cat: 'code' };
  if (/\.(vsdx|vsdm)$/.test(lower)) return { kind: 'vsdx', cat: 'code' };
  if (lower.endsWith('.docx')) return { kind: 'docx', cat: 'code' };
  if (lower.endsWith('.xlsx')) return { kind: 'xlsx', cat: 'code' };
  if (lower.endsWith('.pptx')) return { kind: 'pptx', cat: 'code' };
  if (/\.(zip|tar|tgz|gz|rar)$/i.test(lower))
    return { kind: 'archive', cat: 'archive' };
  if (/\.(ya?ml)$/.test(lower)) return { kind: 'yaml', cat: 'code' };
  if (lower.endsWith('.json')) return { kind: 'json', cat: 'code' };
  if (lower === '.env' || lower.endsWith('.env') || lower.includes('.env.'))
    return { kind: 'env', cat: 'code' };
  if (/\.(md|markdown|mdx)$/.test(lower)) return { kind: 'md', cat: 'code' };
  if (
    /\.(txt|log|csv|tsv|toml|ini|conf|cfg|properties|editorconfig|gitconfig|service|timer|socket|mount|xml|html?|css|scss|less|js|mjs|cjs|ts|tsx|jsx|go|rs|py|pyw|sh|bash|zsh|ash|sql|c|h|cc|cpp|hpp|java|kt|cs|php|nix|vue|dockerfile)$/.test(
      lower,
    ) ||
    /(^|\/)(dockerfile(\.[^/]+)?|caddyfile|makefile|readme|license)$/.test(
      lower,
    )
  )
    return { kind: 'text', cat: 'code' };
  return { kind: 'file', cat: 'code' };
}

function mountType(kind: string): DemoMount['type'] {
  if (kind === '115') return 'pan115';
  if (kind === 'smb') return 'smb';
  return 'local';
}

function emptyAutomation(): DemoAutomation {
  return {
    hostLabel: 'homeserver',
    backupSchedule: 'off',
    updateCheckSchedule: 'off',
    autoUpdateSchedule: 'off',
    blacklist: [],
  };
}

export async function loadLiveSnapshot(
  user: AuthUser,
  options?: { fresh?: boolean },
): Promise<{
  snapshot: DemoSnapshot;
  warnings: string[];
}> {
  const warnings: string[] = [];
  const isAdmin = user.role === 'admin';

  // Fetch FileShelf & StackPier endpoints in parallel to cut initial/refresh latency.
  let mounts: DemoMount[] = [];
  let files: DemoFile[] = [];
  let shares: DemoShare[] = [];
  let trash: DemoTrashItem[] = [];

  const [mountsRes, adminMountsRes, sharesRes, trashRes, spRes] =
    await Promise.allSettled([
      apiReq<{ mounts: Array<Record<string, unknown>> }>('/api/mounts'),
      isAdmin
        ? apiReq<{ mounts: Array<Record<string, unknown>> }>('/api/admin/mounts')
        : Promise.resolve({ mounts: [] as Array<Record<string, unknown>> }),
      apiReq<{ shares: Array<Record<string, unknown>> }>('/api/shares'),
      apiReq<{ items: Array<Record<string, unknown>> }>('/api/trash'),
      isAdmin
        ? apiReq<Record<string, unknown>>(
            options?.fresh ? '/api/docker/state?fresh=1' : '/api/docker/state',
          )
        : Promise.resolve(null),
    ]);

  if (mountsRes.status === 'fulfilled') {
    const adminList =
      adminMountsRes.status === 'fulfilled' ? adminMountsRes.value.mounts ?? [] : [];
    const rawMounts = (mountsRes.value.mounts ?? []).map((m) => ({
      ...m,
      ...adminList.find((a) => a.id === m.id),
    }));
    mounts = rawMounts.map((m) => {
      const id = String(m.id ?? '');
      const kind = String(m.kind ?? 'local');
      const access = m.access === 'rw' ? 'rw' : 'ro';
      const meta = (m.meta as Record<string, unknown>) ?? {};
      const rawDisk = m.disk as Record<string, unknown> | undefined;
      const disk =
        rawDisk && Number(rawDisk.total) > 0
          ? {
              id: typeof rawDisk.id === 'string' ? rawDisk.id : undefined,
              total: Number(rawDisk.total),
              used: Number(rawDisk.used ?? 0),
              free: Number(rawDisk.free ?? 0),
            }
          : undefined;
      return {
        id,
        name: String(m.name ?? `挂载 #${id}`),
        type: mountType(kind),
        path: String(m.path || meta.rootCid || meta.share || m.slug || ''),
        access,
        slug: String(m.slug ?? ''),
        disk,
        config115:
          kind === '115'
            ? {
                rootCid: String(meta.rootCid ?? '0'),
                redirect302: meta.redirect302 !== false,
              }
            : undefined,
        configSmb:
          kind === 'smb'
            ? {
                host: String(meta.host ?? ''),
                port: Number(meta.port ?? 445),
                share: String(meta.share ?? ''),
                username: String(meta.username ?? ''),
                domain: String(meta.domain ?? ''),
                basePath: String(meta.basePath ?? ''),
              }
            : undefined,
        note:
          m.online === false
            ? '离线'
            : String(meta.accountName ?? meta.host ?? ''),
      };
    });
  } else {
    const err = mountsRes.reason;
    warnings.push(`文件空间：${err instanceof Error ? err.message : String(err)}`);
  }

  if (sharesRes.status === 'fulfilled') {
    shares = (sharesRes.value.shares ?? []).map((s) => {
      const token = String(s.token ?? '');
      return {
        id: String(s.id ?? ''),
        name: String(s.name ?? s.relPath ?? ''),
        code: s.hasPassword ? '需提取码' : '公开',
        expiry: s.expiresAt ? formatTime(s.expiresAt) : '永久有效',
        paused: Boolean(s.paused), views: Number(s.views), downloads: Number(s.downloads), maxDownloads: Number(s.maxDownloads), expiresAt: String(s.expiresAt ?? ''),
        label: String(s.label || ''),
        mode: s.collect ? '仅收集' : s.allowDownload === false ? '仅预览' : '可下载',
        url: resolveShareURL({ token, url: typeof s.url === 'string' ? s.url : undefined }),
      };
    });
  } else {
    console.warn('Failed to load shares:', sharesRes.reason);
  }

  if (trashRes.status === 'fulfilled') {
    trash = (trashRes.value.items ?? []).map((t) => ({
      id: String(t.id ?? ''),
      name: String(t.name ?? t.origPath ?? ''),
      mount: String(t.mountName || t.mountId || ''),
      originalPath: String(t.originalPath ?? ''), bytes: Number(t.size ?? 0),
      size: formatBytes(Number(t.size ?? 0), { zero: '—' }),
      deleted: formatTime(t.deletedAt),
    }));
  } else {
    console.warn('Failed to load trash:', trashRes.reason);
  }

  // 2. StackPier (admin only)
  let workspace: LiveWorkspace | undefined;
  let containers: LiveContainer[] = [];
  let stacks: DemoStack[] = [];
  let images: DemoImage[] = [];
  let volumes: DemoVolume[] = [];
  let networks: DemoNetwork[] = [];
  let unusedVols: string[] = [];
  let registries: DemoRegistryAccount[] = [];
  let automation = emptyAutomation();

  if (isAdmin) {
    try {
      if (spRes.status === 'rejected') throw spRes.reason;
      const sp = spRes.value as Record<string, unknown>;
      workspace = {
        hostIp: String(sp.hostIp ?? ''),
        info: {
          ...(sp.info as LiveWorkspace['info']),
          error: (sp.freshness as { error?: string } | undefined)?.error ||
            (sp.info as LiveWorkspace['info'] | undefined)?.error,
        },
        backups: sp.backups ?? [],
        events: sp.events ?? [],
        updates: sp.updates ?? { checkedAt: null, updates: {}, errors: {} },
        settings: sp.settings,
      } as LiveWorkspace;
      containers = (sp.containers as LiveContainer[]) ?? [];
      const rawStacks = (sp.stacks as Array<Record<string, unknown>>) ?? [];
      const tints = [
        '#2563EB',
        '#7C3AED',
        '#059669',
        '#D97706',
        '#0891B2',
        '#4F46E5',
      ];
      stacks = rawStacks.map((st, idx) => {
        const ports = (st.ports as string[]) ?? [];
        const firstPort = ports[0]
          ? parseInt(ports[0].split(':')[0], 10) || 0
          : 0;
        const statusRaw = String(st.status ?? 'inactive');
        const status: DemoStack['status'] =
          statusRaw === 'partial'
            ? 'partial'
            : statusRaw === 'running'
              ? 'running'
              : statusRaw === 'stopped'
                ? 'stopped'
                : 'inactive';
        const cpu = st.cpu == null ? '—' : `${Number(st.cpu).toFixed(1)}%`;
        const mem =
          st.memory == null ? '—' : formatMemory(Number(st.memory), 0);
        return {
          name: String(st.name ?? ''),
          status,
          services: `${st.running ?? 0}/${st.services ?? 0}`,
          cpu,
          mem,
          port: firstPort,
          hasUpdate: Boolean(st.updateAvailable),
          blacklisted: false,
          desc: String(st.description ?? ''),
          tint: String(st.color ?? tints[idx % tints.length]),
          composeYaml: String(st.compose ?? ''),
          envText: String(st.env ?? ''),
        };
      });

      const rawImages = (sp.images as Array<Record<string, unknown>>) ?? [];
      images = rawImages.map((img) => ({
        id: String(img.id ?? ''),
        repository: String(img.repository ?? '<none>'),
        tag: String(img.tag ?? '<none>'),
        sizeMb: Math.round((Number(img.size ?? 0) / (1024 * 1024)) * 10) / 10,
        inUse: Boolean(img.inUse),
      }));

      const rawVols = (sp.volumes as Array<Record<string, unknown>>) ?? [];
      volumes = rawVols.map((v) => ({
        name: String(v.name ?? ''),
        driver: String(v.driver ?? 'local'),
        inUse: Boolean(v.inUse),
      }));
      unusedVols = volumes.filter((v) => !v.inUse).map((v) => v.name);

      const rawNets = (sp.networks as Array<Record<string, unknown>>) ?? [];
      networks = rawNets.map((n) => ({
        id: String(n.id ?? ''),
        name: String(n.name ?? ''),
        driver: String(n.driver ?? 'bridge'),
        subnet: String(n.subnet ?? '—'),
        gateway: n.gateway ? String(n.gateway) : undefined,
        ipRange: n.ipRange ? String(n.ipRange) : undefined,
        mode:
          n.mode === 'dynamic' || n.mode === 'range'
            ? n.mode
            : undefined,
        dynamicCidrs: Array.isArray(n.dynamicCidrs)
          ? n.dynamicCidrs.map((x) => String(x))
          : undefined,
        parent: n.parent ? String(n.parent) : undefined,
        hostAccess: Boolean(n.hostAccess),
        shimName: n.shimName ? String(n.shimName) : undefined,
        containers: Number(n.containers ?? 0),
      }));

      const rawSettings = (sp.settings as Record<string, unknown>) ?? {};
      const bl = Array.isArray(rawSettings.autoUpdateBlacklist)
        ? (rawSettings.autoUpdateBlacklist as string[])
        : [];
      automation = {
        hostLabel: String(rawSettings.hostLabel ?? 'homeserver'),
        backupSchedule: String(rawSettings.backupSchedule ?? 'off'),
        updateCheckSchedule: String(rawSettings.updateCheckSchedule ?? 'off'),
        autoUpdateSchedule: String(rawSettings.autoUpdateSchedule ?? 'off'),
        blacklist: bl,
      };
      stacks = stacks.map((s) => ({
        ...s,
        blacklisted: bl.includes(s.name),
      }));

      const rawRegs =
        (sp.registry as { accounts?: Array<Record<string, unknown>> })
          ?.accounts ?? [];
      registries = rawRegs.map((r) => ({
        server: String(r.server ?? ''),
        platform: String(r.platform ?? r.server ?? 'OCI'),
        username: String(r.username ?? ''),
      }));
    } catch (e) {
      const error = e instanceof Error ? e.message : String(e);
      warnings.push(`容器与栈：${error}`);
      workspace = {
        info: {
          connected: false, error, name: '', version: '', os: '', arch: '',
          cpus: 0, totalMemory: 0,
        },
        backups: [], events: [],
        updates: { checkedAt: null, updates: {}, errors: {} },
        settings: emptyAutomation(),
      };
    }
  }

  return {
    snapshot: {
      demo: false,
      files,
      containers,
      workspace,
      shares,
      trash,
      stacks,
      images,
      volumes,
      networks,
      unusedVols,
      registries,
      automation,
      mounts,
    },
    warnings,
  };
}

export async function runLiveAction(
  type: string,
  payload: Record<string, unknown>,
): Promise<string> {
  switch (type) {
    // FileShelf
    case 'file.rename':
      await apiReq('/api/files/rename', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      return '已重命名文件';
    case 'file.extract':
      await apiReq('/api/files/extract', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      return '已提交解压任务';
    case 'trash.purge':
      await apiReq('/api/trash/' + encodeURIComponent(String(payload.id)), {
        method: 'DELETE',
      });
      return '已彻底删除';
    case 'search.reindex':
      await apiReq('/api/search/reindex', { method: 'POST' });
      return '已提交全量索引任务';
    case 'updates.auto':
      await apiReq('/api/docker/updates/auto', {
        method: 'POST',
        body: '{}',
      });
      return '已提交自动更新任务';
    case 'docker.cli':
      await apiReq('/api/docker/terminal', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      return '已提交 Docker CLI 任务';
    case 'backup.restore':
      await apiReq(
        '/api/docker/backups/' +
          encodeURIComponent(String(payload.id)) +
          '/restore',
        {
          method: 'POST',
          body: JSON.stringify({
            confirm: 'RESTORE',
            ...(payload.passphrase ? { passphrase: String(payload.passphrase) } : {}),
          }),
        },
      );
      return '已提交恢复任务';
    case 'backup.delete': {
      const result = await apiReq<{
        deleted: string[];
        failed: { id: string; error: string }[];
      }>('/api/docker/backups', {
        method: 'DELETE',
        body: JSON.stringify({ confirm: 'DELETE_BACKUPS', ids: payload.ids }),
      });
      return result.failed?.length
        ? '部分备份未删除：' + result.failed.map((f) => f.error).join('；')
        : '已删除所选备份';
    }
    case 'file.star': {
      const [mountId, ...rest] = String(payload.id).split('::');
      await apiReq('/api/favorites/toggle', {
        method: 'POST',
        body: JSON.stringify({
          mountId: Number(mountId),
          path: rest.join('::'),
        }),
      });
      return '已更新收藏';
    }
    case 'stack.scan':
      await apiReq('/api/docker/scan', { method: 'POST', body: '{}' });
      return '已重新扫描应用栈目录';
    case 'stack.restart':
      await apiReq(
        '/api/docker/stacks/' +
          encodeURIComponent(String(payload.name)) +
          '/restart',
        { method: 'POST', body: '{}' },
      );
      return '已提交操作任务';
    case 'container.action':
      await apiReq(
        '/api/docker/containers/' +
          encodeURIComponent(String(payload.id)) +
          '/' +
          payload.action,
        { method: 'POST', body: JSON.stringify({ confirm: payload.id }) },
      );
      return '已提交操作任务';
    case 'updates.check':
      await apiReq('/api/docker/updates/check', {
        method: 'POST',
        body: '{}',
      });
      return '已提交镜像更新检查';
    case 'backup.create':
      await apiReq('/api/docker/backups', { method: 'POST', body: '{}' });
      return '已提交应用栈配置备份';
    case 'volume.backup':
      await apiReq('/api/docker/backups', {
        method: 'POST',
        body: JSON.stringify({ volume: payload.name }),
      });
      return '已提交数据卷备份';
    case 'file.save': {
      const id = String(payload.id ?? '');
      const [mountId, ...rest] = id.split('::');
      const relPath = rest.join('::');
      const encoding =
        typeof payload.encoding === 'string' && payload.encoding
          ? payload.encoding
          : undefined;
      await apiReq('/api/files/content', {
        method: 'PUT',
        body: JSON.stringify({
          mountId: Number(mountId),
          path: relPath,
          content: String(payload.content ?? ''),
          ...(encoding ? { encoding } : {}),
        }),
      });
      return '文件已保存到挂载卷';
    }
    case 'file.trash': {
      const ids = (payload.ids as string[]) ?? [];
      const permanentIds = (payload.permanentIds as string[]) ?? [];
      const failures: string[] = [];
      for (const id of ids) {
        const [mountId, ...rest] = id.split('::');
        const relPath = rest.join('::');
        try {
          await apiReq('/api/files/delete', {
            method: 'POST',
            body: JSON.stringify({
              mountId: Number(mountId),
              paths: [relPath],
              permanent: permanentIds.includes(id),
            }),
          });
        } catch (e) {
          failures.push(`${relPath || id}：${e instanceof Error ? e.message : String(e)}`);
        }
      }
      if (failures.length > 0) {
        const okCount = ids.length - failures.length;
        throw new Error(
          `部分删除失败（成功 ${okCount}/${ids.length}）：${failures.join('；')}`,
        );
      }
      return permanentIds.length ? `已删除 ${ids.length} 项（远程文件永久删除，本地文件移入回收站）` : `已将 ${ids.length} 项移入回收站`;
    }
    case 'share.policy':
      await apiReq('/api/shares/'+encodeURIComponent(String(payload.id))+'/pause',{method:'POST',body:JSON.stringify(payload.policy)});
      return '分享策略已更新';
    case 'share.pause':
      await apiReq('/api/shares/' + encodeURIComponent(String(payload.id)) + '/pause', {method:'POST',body: JSON.stringify({paused:payload.paused})});
      return payload.paused ? '分享已暂停' : '分享已恢复';
    case 'share.delete':
      await apiReq(
        `/api/shares/${encodeURIComponent(String(payload.id ?? ''))}`,
        { method: 'DELETE' },
      );
      return '已取消分享';
    case 'trash.restore':
      await apiReq(
        `/api/trash/${encodeURIComponent(String(payload.id ?? ''))}/restore` + (payload.dir ? '?dir=' + encodeURIComponent(String(payload.dir)) : ''),
        { method: 'POST' },
      );
      return '已还原文件';
    case 'trash.empty':
      await apiReq('/api/trash', { method: 'DELETE' });
      return '已清空回收站';
    case 'mount.save': {
      const id = String(payload.id ?? '');
      const kind =
        payload.type === 'pan115'
          ? '115'
          : payload.type === 'smb'
            ? 'smb'
            : 'local';
      const body = {
        name: String(payload.name ?? ''),
        kind,
        path: String(payload.path ?? ''),
        readOnly: payload.access === 'ro',
        config115: payload.config115,
        configSmb: payload.configSmb,
      };
      if (id) {
        await apiReq(`/api/admin/mounts/${encodeURIComponent(id)}`, {
          method: 'PUT',
          body: JSON.stringify(body),
        });
        return `已更新挂载卷：${body.name}`;
      }
      await apiReq('/api/admin/mounts', {
        method: 'POST',
        body: JSON.stringify(body),
      });
      return `已添加挂载卷：${body.name}`;
    }
    case 'mount.delete':
      await apiReq(
        `/api/admin/mounts/${encodeURIComponent(String(payload.id ?? ''))}`,
        { method: 'DELETE' },
      );
      return '已删除挂载卷';

    // StackPier
    case 'stack.state': {
      const name = String(payload.name ?? '');
      const status = String(payload.status ?? '');
      const action =
        status === 'running'
          ? 'start'
          : status === 'stopped'
            ? 'stop'
            : 'deactivate';
      await apiReq(
        `/api/docker/stacks/${encodeURIComponent(name)}/${action}`,
        {
          method: 'POST',
          body: JSON.stringify({ confirm: name }),
        },
      );
      return `已提交应用栈 ${name} 的 ${action} 任务`;
    }
    case 'stack.portable':
    case 'stack.export': {
      const name = String(payload.name ?? '');
      const body: Record<string, unknown> = { confirm: name };
      if (typeof payload.hot === 'boolean') body.hot = payload.hot;
      if (typeof payload.sqlDump === 'boolean') body.sqlDump = payload.sqlDump;
      if (typeof payload.images === 'boolean') body.images = payload.images;
      if (Array.isArray(payload.excludePaths)) body.excludePaths = payload.excludePaths;
      if (typeof payload.maxMountMiB === 'number') body.maxMountMiB = payload.maxMountMiB;
      if (typeof payload.passphrase === 'string' && payload.passphrase) body.passphrase = payload.passphrase;
      await apiReq(
        '/api/docker/stacks/' +
          encodeURIComponent(name) +
          (type === 'stack.portable' ? '/portable' : '/export'),
        { method: 'POST', body: JSON.stringify(body) },
      );
      return '已提交应用迁移包任务';
    }
    case 'stack.update': {
      const name = String(payload.name ?? '');
      await apiReq(`/api/docker/stacks/${encodeURIComponent(name)}/update`, {
        method: 'POST',
        body: JSON.stringify({}),
      });
      return `已提交应用栈 ${name} 的拉取/更新任务`;
    }
    case 'stack.delete': {
      const name = String(payload.name ?? '');
      await apiReq(`/api/docker/stacks/${encodeURIComponent(name)}/delete`, {
        method: 'POST',
        body: JSON.stringify({ confirm: name }),
      });
      return `已删除应用栈 ${name}`;
    }
    case 'stack.save': {
      const name = String(payload.name ?? '');
      await apiReq(
        payload.create
          ? '/api/docker/stacks'
          : `/api/docker/stacks/${encodeURIComponent(name)}`,
        {
          method: payload.create ? 'POST' : 'PUT',
          body: JSON.stringify({
            name,
            compose: String(
              payload.yaml ?? payload.composeYaml ?? payload.compose ?? '',
            ),
            description: String(payload.description ?? ''),
            env: String(payload.envText ?? payload.env ?? ''),
          }),
        },
      );
      return `已保存应用栈 ${name} 配置`;
    }
    case 'stack.blacklist': {
      const name = String(payload.name ?? '');
      let add: boolean;
      if (payload.add !== undefined) {
        add = Boolean(payload.add);
      } else {
        const current = await apiReq<{
          settings: { autoUpdateBlacklist: string[] };
        }>('/api/docker/state');
        add = !current.settings.autoUpdateBlacklist.includes(name);
      }
      await apiReq('/api/docker/settings/blacklist', {
        method: 'PATCH',
        body: JSON.stringify({ name, add }),
      });
      return `已更新 ${name} 黑名单状态`;
    }
    case 'image.pull':
      await apiReq('/api/docker/images/pull', {
        method: 'POST',
        body: JSON.stringify({ image: String(payload.image ?? '') }),
      });
      return `已提交拉取任务：${payload.image}`;
    case 'image.push':
      await apiReq('/api/docker/images/push', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      return `已提交推送任务：${payload.targetRef}`;
    case 'image.prune':
      await apiReq('/api/docker/images/prune', {
        method: 'POST',
        body: JSON.stringify({ all: Boolean(payload.all), confirm: 'PRUNE' }),
      });
      return '已提交镜像清理任务';
    case 'image.remove':
      await apiReq('/api/docker/images/remove', {
        method: 'POST',
        body: JSON.stringify({ ...payload, confirm: String(payload.id ?? '') }),
      });
      return '已提交移除镜像任务';
    case 'volume.create':
      await apiReq('/api/docker/resources/volume', {
        method: 'POST',
        body: JSON.stringify({ name: String(payload.name ?? '') }),
      });
      return `已创建数据卷：${payload.name}`;
    case 'volume.remove':
      await apiReq('/api/docker/resources/volume/remove', {
        method: 'POST',
        body: JSON.stringify({
          name: String(payload.name ?? ''),
          confirm: String(payload.name ?? ''),
        }),
      });
      return `已删除数据卷：${payload.name}`;
    case 'volumes.cleanup':
      await apiReq('/api/docker/volumes/prune', {
        method: 'POST',
        body: JSON.stringify({
          confirm: 'PRUNE_VOLUMES',
          names: payload.names,
        }),
      });
      return '已提交未使用数据卷清理任务';
    case 'network.create':
      await apiReq('/api/docker/resources/network', {
        method: 'POST',
        body: JSON.stringify({
          name: String(payload.name ?? ''),
          driver: payload.driver ? String(payload.driver) : 'bridge',
          mode: payload.mode ? String(payload.mode) : undefined,
          parent: payload.parent ? String(payload.parent) : undefined,
          subnet: payload.subnet ? String(payload.subnet) : undefined,
          gateway: payload.gateway ? String(payload.gateway) : undefined,
          ipRange: payload.ipRange ? String(payload.ipRange) : undefined,
          hostAccess: Boolean(payload.hostAccess),
        }),
      });
      return `已创建网络：${payload.name}`;
    case 'network.remove':
      await apiReq('/api/docker/resources/network/remove', {
        method: 'POST',
        body: JSON.stringify({
          name: String(payload.name ?? ''),
          confirm: String(payload.name ?? ''),
        }),
      });
      return `已删除网络：${payload.name}`;
    case 'registry.test': {
      const result = await apiReq<{ ok?: boolean; message?: string }>(
        '/api/docker/registry/test',
        { method: 'POST', body: JSON.stringify(payload) },
      );
      return result.message || '仓库连接测试完成';
    }
    case 'registry.login':
      await apiReq('/api/docker/registry/login', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      return `已登录镜像仓库：${payload.server}`;
    case 'registry.logout':
      await apiReq('/api/docker/registry/logout', {
        method: 'POST',
        body: JSON.stringify({ server: String(payload.server ?? '') }),
      });
      return `已退出镜像仓库：${payload.server}`;
    case 'settings.automation':
      await apiReq('/api/harbordesk/settings/automation', {
        method: 'PUT',
        body: JSON.stringify({
          hostLabel: payload.hostLabel,
          backupSchedule: payload.backupSchedule,
          updateCheckSchedule: payload.updateCheckSchedule,
          autoUpdateSchedule: payload.autoUpdateSchedule,
          autoUpdateBlacklist: payload.blacklist,
        }),
      });
      return '已保存定时任务设置';

    default:
      throw new Error(`暂不支持该实时操作：${type}`);
  }
}

export function liveFileQuery(item: DemoFile): string {
  if (!item.mount || item.mount === 'share') return '';
  const sep = item.id.indexOf('::');
  const path = item.relPath ?? (sep >= 0 ? item.id.slice(sep + 2) : '');
  if (!path && sep < 0 && item.relPath === undefined) return '';
  return new URLSearchParams({ mountId: item.mount, path }).toString();
}
export function mapLiveFile(
  it: Record<string, unknown>,
  mount: DemoMount,
  access = mount.access,
): DemoFile {
  const name = String(it.name ?? '');
  const rel = String(it.relPath ?? name);
  let { kind, cat } = fileKind(name, Boolean(it.isDir));
  if (kind === 'file' && it.kind === 'code') {
    kind = 'text';
    cat = 'code';
  }
  const query = new URLSearchParams({
    mountId: mount.id,
    path: rel,
  }).toString();
  return {
    id: mount.id + '::' + rel,
    mount: mount.id,
    folder: rel.includes('/') ? rel.slice(0, rel.lastIndexOf('/')) : '',
    name,
    kind,
    cat,
    sizeBytes: Number(it.size ?? 0),
    modifiedAt: String(it.modTime ?? ''),
    createdAt: it.createdAt ? String(it.createdAt) : undefined,
    accessAt: it.accessAt ? String(it.accessAt) : undefined,
    thumbUrl: it.hasThumb ? '/api/files/thumb?' + query : undefined,
    size: it.isDir ? '—' : formatBytes(Number(it.size ?? 0), { zero: '—' }),
    mtime: formatTime(it.modTime),
    perm: access === 'rw' && mount.type !== 'pan115' ? 'RW' : 'RO',
    mode: it.perm ? String(it.perm) : undefined,
    owner: it.owner ? String(it.owner) : undefined,
    group: it.group ? String(it.group) : undefined,
    starred: Boolean(it.starred),
    relPath: rel,
    webdavUrl:
      '/dav/' +
      encodeURIComponent(mount.slug || mount.id) +
      '/' +
      rel.split('/').map(encodeURIComponent).join('/'),
    rawUrl: '/api/files/raw?' + query,
    downloadUrl: '/api/files/raw?' + query + '&download=1',
  };
}
export async function loadLiveFiles(
  mounts: DemoMount[],
  mountId: string,
  path: string,
  page: string,
  signal: AbortSignal,
  showHidden = false,
): Promise<DemoFile[]> {
  if (page === 'recent' || page === 'starred') {
    const data = await apiReq<{ items: Record<string, unknown>[] }>(
      page === 'recent' ? '/api/recent' : '/api/favorites',
      { signal },
    );
    return (data.items ?? []).flatMap((it) => {
      const mount = mounts.find((m) => m.id === String(it.mountId));
      return mount ? [mapLiveFile(it, mount)] : [];
    });
  }
  const mount = mounts.find((m) => m.id === mountId);
  if (!mount) return [];
  const files: DemoFile[] = [];
  let offset = 0;
  for (;;) {
    const query = new URLSearchParams({
      mountId,
      path,
      offset: String(offset),
      limit: '200',
      ...(showHidden ? { hidden: '1' } : {}),
    });
    const data = await apiReq<{
      items: Record<string, unknown>[];
      access: DemoMount['access'];
      hasMore: boolean;
      nextOffset: number;
    }>('/api/files?' + query, { signal });
    files.push(
      ...(data.items ?? []).map((it) => mapLiveFile(it, mount, data.access)),
    );
    if (!data.hasMore) break;
    if (data.nextOffset <= offset)
      throw new Error('文件列表分页无进展，请重试');
    offset = data.nextOffset;
  }
  return files;
}
