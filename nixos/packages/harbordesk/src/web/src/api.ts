import type { AuthUser, DemoSnapshot, HardwareInfo, SystemStatus } from './types';

export async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (
    init?.body !== undefined &&
    !(init.body instanceof FormData) &&
    !headers.has('Content-Type')
  ) {
    headers.set('Content-Type', 'application/json');
  }
  const res = await fetch(url, {
    credentials: 'same-origin',
    ...init,
    headers,
  });
  const text = await res.text();
  let data: unknown = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!res.ok) {
    const errObj = data as { error?: string; message?: string; totpRequired?: boolean };
    const errMsg = errObj?.error || errObj?.message || text || `HTTP ${res.status}`;
    if (
      res.status === 401 &&
      typeof window !== 'undefined' &&
      !url.startsWith('/api/auth/login') &&
      !url.startsWith('/api/auth/setup') &&
      !url.startsWith('/api/auth/me')
    ) {
      window.dispatchEvent(new Event('harbordesk:session-expired'));
    }
    throw Object.assign(new Error(errMsg), {
      status: res.status,
      totpRequired: Boolean(errObj?.totpRequired),
    });
  }
  return data as T;
}

export function fetchStatus(): Promise<SystemStatus> {
  return request<SystemStatus>('/api/harbordesk/status');
}

export function fetchHardware(): Promise<HardwareInfo> {
  return request<HardwareInfo>('/api/harbordesk/hardware');
}

export function fetchSystemInfo(): Promise<{
  name?: string;
  needsSetup: boolean;
  ffmpegAvailable?: boolean;
}> {
  return request('/api/system/info');
}

export function fetchAuthMe(): Promise<AuthUser> {
  return request<{ user: AuthUser } | AuthUser>('/api/auth/me').then((d) =>
    'user' in d ? d.user : d,
  );
}

export function authSetup(
  username: string,
  password: string,
): Promise<{ user: AuthUser }> {
  return request('/api/auth/setup', {
    method: 'POST',
    body: JSON.stringify({ username, password }),
  });
}

export function authLogin(
  username: string,
  password: string,
  totpCode?: string,
): Promise<{ user: AuthUser }> {
  return request('/api/auth/login', {
    method: 'POST',
    body: JSON.stringify({
      username,
      password,
      ...(totpCode ? { totpCode } : {}),
    }),
  });
}

export function authLogout(): Promise<void> {
  return request('/api/auth/logout', { method: 'POST' }).then(() => undefined);
}

export function fetchDemoState(): Promise<DemoSnapshot> {
  return request<DemoSnapshot>('/api/harbordesk/demo/state');
}

export function runDemoAction(
  type: string,
  payload: Record<string, unknown> = {},
): Promise<{ message: string; state: DemoSnapshot }> {
  return request<{ message: string; state: DemoSnapshot }>(
    '/api/harbordesk/demo/action',
    {
      method: 'POST',
      body: JSON.stringify({ type, payload }),
    },
  );
}
