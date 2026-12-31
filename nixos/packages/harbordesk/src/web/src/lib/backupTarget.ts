export type BackupTargetType = 'local' | 's3' | 'sftp' | 'rest' | 'rclone';
export type RcloneBackendType = 's3' | 'sftp' | 'webdav' | 'custom';

export interface BackupTargetConfigView {
  type: BackupTargetType;
  s3Provider?: string;
  s3Endpoint?: string;
  s3Region?: string;
  s3Bucket?: string;
  s3Prefix?: string;
  s3AccessKey?: string;
  hasS3SecretKey?: boolean;
  sftpHost?: string;
  sftpPort?: number;
  sftpUser?: string;
  sftpPath?: string;
  sftpKeyPath?: string;
  hasSftpPassword?: boolean;
  restUrl?: string;
  restUsername?: string;
  hasRestPassword?: boolean;
  rcloneRemote?: string;
  rclonePath?: string;
  rcloneBackend?: RcloneBackendType;
  webdavUrl?: string;
  webdavVendor?: string;
  webdavUser?: string;
  hasWebdavPassword?: boolean;
}

export interface BackupTargetFormFields {
  kind: 'restic' | 'rclone';
  target: string;
  targetType: BackupTargetType;
  s3Provider: string;
  s3Endpoint: string;
  s3Region: string;
  s3Bucket: string;
  s3Prefix: string;
  s3AccessKey: string;
  s3SecretKey: string;
  hasS3SecretKey: boolean;
  sftpHost: string;
  sftpPort: number;
  sftpUser: string;
  sftpPath: string;
  sftpKeyPath: string;
  sftpPassword: string;
  hasSftpPassword: boolean;
  restUrl: string;
  restUsername: string;
  restPassword: string;
  hasRestPassword: boolean;
  rcloneRemote: string;
  rclonePath: string;
  rcloneBackend: RcloneBackendType;
  webdavUrl: string;
  webdavVendor: string;
  webdavUser: string;
  webdavPassword: string;
  hasWebdavPassword: boolean;
  clearTargetSecret: boolean;
}

export function inferTargetType(kind: 'restic' | 'rclone', target: string): BackupTargetType {
  const t = target.trim();
  if (t.startsWith('s3:')) return 's3';
  if (t.startsWith('sftp:') || t.startsWith('sftp://')) return 'sftp';
  if (t.startsWith('rest:')) return 'rest';
  if (t.startsWith('rclone:')) return 'rclone';
  if (kind === 'rclone' && t && !t.startsWith('/')) return 'rclone';
  return 'local';
}

/**
 * Best-effort parser for pre-v1.6.1 legacy remote targets (`targetConfig == null`)
 * so opening Edit on an existing job pre-fills its visual fields instead of resetting
 * them to placeholder defaults like `cloud:nas-backup`.
 */
export function parseLegacyTarget(
  kind: 'restic' | 'rclone',
  target: string,
): Partial<BackupTargetFormFields> {
  const t = target.trim();
  const type = inferTargetType(kind, t);
  if (type === 'local') return { targetType: 'local' };

  if (type === 'rclone') {
    const ref = t.startsWith('rclone:') ? t.slice('rclone:'.length) : t;
    const colon = ref.indexOf(':');
    if (colon > 0) {
      return {
        targetType: 'rclone',
        rcloneBackend: 'custom',
        rcloneRemote: ref.slice(0, colon),
        rclonePath: ref.slice(colon + 1),
      };
    }
    return { targetType: 'rclone', rcloneBackend: 'custom', rcloneRemote: ref || 'cloud', rclonePath: '' };
  }

  if (type === 'rest') {
    const raw = t.slice('rest:'.length).replace(/\/+$/, '');
    try {
      const u = new URL(raw);
      const restUsername = u.username ? decodeURIComponent(u.username) : '';
      u.username = '';
      u.password = '';
      return {
        targetType: 'rest',
        restUrl: u.toString().replace(/\/+$/, ''),
        ...(restUsername ? { restUsername } : {}),
      };
    } catch {
      return { targetType: 'rest', restUrl: raw };
    }
  }

  if (type === 's3') {
    const raw = t.slice('s3:'.length);
    const withScheme = raw.includes('://') ? raw : `https://${raw}`;
    try {
      const u = new URL(withScheme);
      const segs = u.pathname.replace(/^\/+|\/+$/g, '').split('/').filter(Boolean);
      const s3Bucket = segs[0] ?? '';
      const s3Prefix = segs.slice(1).join('/');
      const s3Endpoint = raw.includes('://')
        ? `${u.protocol}//${u.host}`
        : u.host === 's3.amazonaws.com'
          ? ''
          : `${u.protocol}//${u.host}`;
      return { targetType: 's3', s3Endpoint, s3Bucket, s3Prefix };
    } catch {
      return { targetType: 's3' };
    }
  }

  if (type === 'sftp') {
    if (!t.startsWith('sftp://')) {
      // Legacy Restic colon syntax: sftp:user@host:/abs/path or sftp:user@host:rel/path
      const body = t.slice('sftp:'.length);
      const colonIdx = body.lastIndexOf(':');
      if (colonIdx > 0) {
        const hostPart = body.slice(0, colonIdx);
        const sftpPath = body.slice(colonIdx + 1) || '/srv/backup/restic';
        const atIdx = hostPart.lastIndexOf('@');
        const sftpUser = atIdx >= 0 ? hostPart.slice(0, atIdx) : '';
        const sftpHost = (atIdx >= 0 ? hostPart.slice(atIdx + 1) : hostPart).replace(/^\[|\]$/g, '');
        return { targetType: 'sftp', sftpUser, sftpHost, sftpPort: 22, sftpPath };
      }
    }
    try {
      const u = new URL(t.startsWith('sftp://') ? t : `sftp://${t.slice('sftp:'.length)}`);
      const rawPath = decodeURIComponent(u.pathname || '');
      const sftpPath = rawPath.startsWith('//') ? rawPath.slice(1) : rawPath.replace(/^\/+/, '');
      return {
        targetType: 'sftp',
        sftpUser: decodeURIComponent(u.username || ''),
        sftpHost: u.hostname.replace(/^\[|\]$/g, ''),
        sftpPort: u.port ? Number(u.port) || 22 : 22,
        sftpPath: sftpPath || '/srv/backup/restic',
      };
    } catch {
      return { targetType: 'sftp' };
    }
  }

  return { targetType: type };
}

export function previewTargetURL(f: BackupTargetFormFields): string {
  if (f.targetType === 'local') return f.target.trim();
  if (f.targetType === 's3') {
    const bucket = f.s3Bucket.trim() || '<bucket>';
    const prefix = f.s3Prefix.trim().replace(/^\/+|\/+$/g, '');
    const suffix = prefix ? `${bucket}/${prefix}` : bucket;
    if (f.kind === 'rclone') return `hd_s3:${suffix}`;
    const rawEp = f.s3Endpoint.trim();
    const ep = rawEp
      ? (rawEp.includes('://') ? rawEp : `https://${rawEp}`).replace(/\/+$/, '')
      : 's3.amazonaws.com';
    return `s3:${ep}/${suffix}`;
  }
  if (f.targetType === 'sftp') {
    const user = f.sftpUser.trim() || '<user>';
    const rawHost = f.sftpHost.trim() || '<host>';
    const host = rawHost.includes(':') && !rawHost.startsWith('[') ? `[${rawHost}]` : rawHost;
    const port = f.sftpPort || 22;
    const p = f.sftpPath.trim() || '/backup';
    if (f.kind === 'rclone') return `hd_sftp:${p}`;
    const urlPath = p.startsWith('/') ? `//${p.replace(/^\/+/, '')}` : `/${p}`;
    return `sftp://${user}@${host}:${port}${urlPath}`;
  }
  if (f.targetType === 'rest') {
    const u = (f.restUrl.trim() || 'https://<host>:8000').replace(/\/+$/, '');
    return `rest:${u}/`;
  }
  const remote = f.rcloneRemote.trim() || 'cloud';
  let rp = f.rclonePath.trim();
  if (f.rcloneBackend === 's3') {
    const b = f.s3Bucket.trim() || '<bucket>';
    const px = f.s3Prefix.trim().replace(/^\/+|\/+$/g, '');
    rp = px ? `${b}/${px}` : b;
  } else if (f.rcloneBackend === 'sftp') {
    rp = f.sftpPath.trim() || '/backup';
  } else {
    rp = rp.replace(/^\/+/, '');
  }
  const ref = `${remote}:${rp || '<path>'}`;
  return f.kind === 'restic' ? `rclone:${ref}` : ref;
}

export function shouldClearTargetSecret(f: BackupTargetFormFields): boolean {
  if (f.clearTargetSecret) return true;
  if (f.targetType === 'rest' && f.hasRestPassword && !f.restUsername.trim() && !f.restPassword) {
    return true;
  }
  return false;
}

export function buildTargetPayload(f: BackupTargetFormFields) {
  if (f.targetType === 'local') {
    return { type: 'local' as const };
  }
  if (f.targetType === 's3') {
    return {
      type: 's3' as const,
      s3Provider: f.s3Provider,
      s3Endpoint: f.s3Endpoint.trim(),
      s3Region: f.s3Region.trim(),
      s3Bucket: f.s3Bucket.trim(),
      s3Prefix: f.s3Prefix.trim(),
      s3AccessKey: f.s3AccessKey.trim(),
      ...(f.s3SecretKey ? { s3SecretKey: f.s3SecretKey } : {}),
    };
  }
  if (f.targetType === 'sftp') {
    const includePassword = f.kind === 'rclone' && Boolean(f.sftpPassword);
    return {
      type: 'sftp' as const,
      sftpHost: f.sftpHost.trim(),
      sftpPort: Number(f.sftpPort) || 22,
      sftpUser: f.sftpUser.trim(),
      sftpPath: f.sftpPath.trim(),
      sftpKeyPath: f.sftpKeyPath.trim(),
      ...(includePassword ? { sftpPassword: f.sftpPassword } : {}),
    };
  }
  if (f.targetType === 'rest') {
    return {
      type: 'rest' as const,
      restUrl: f.restUrl.trim(),
      restUsername: f.restUsername.trim(),
      ...(f.restPassword ? { restPassword: f.restPassword } : {}),
    };
  }
  return {
    type: 'rclone' as const,
    rcloneRemote: f.rcloneRemote.trim() || 'cloud',
    rclonePath: f.rclonePath.trim(),
    rcloneBackend: f.rcloneBackend,
    ...(f.rcloneBackend === 's3'
      ? {
          s3Provider: f.s3Provider,
          s3Endpoint: f.s3Endpoint.trim(),
          s3Region: f.s3Region.trim(),
          s3Bucket: f.s3Bucket.trim(),
          s3Prefix: f.s3Prefix.trim(),
          s3AccessKey: f.s3AccessKey.trim(),
          ...(f.s3SecretKey ? { s3SecretKey: f.s3SecretKey } : {}),
        }
      : {}),
    ...(f.rcloneBackend === 'sftp'
      ? {
          sftpHost: f.sftpHost.trim(),
          sftpPort: Number(f.sftpPort) || 22,
          sftpUser: f.sftpUser.trim(),
          sftpPath: f.sftpPath.trim(),
          sftpKeyPath: f.sftpKeyPath.trim(),
          ...(f.sftpPassword ? { sftpPassword: f.sftpPassword } : {}),
        }
      : {}),
    ...(f.rcloneBackend === 'webdav'
      ? {
          webdavUrl: f.webdavUrl.trim(),
          webdavVendor: f.webdavVendor,
          webdavUser: f.webdavUser.trim(),
          ...(f.webdavPassword ? { webdavPassword: f.webdavPassword } : {}),
        }
      : {}),
  };
}
