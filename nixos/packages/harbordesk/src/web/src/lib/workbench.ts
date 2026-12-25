export interface ManagementConfig {
  httpPort: number;
  runningPort: number;
  restartRequired: boolean;
  instanceId: string;
}

// A forwarded HTTPS/tunnel/container URL is not the native listener address.
// Keep that entry unchanged; its external mapping is managed separately.
export function workbenchRestartURL(config: ManagementConfig, href: string): string {
  const url = new URL(href);
  if (url.protocol === 'http:' && Number(url.port || 80) === config.runningPort) {
    url.port = String(config.httpPort);
  }
  return url.href;
}
