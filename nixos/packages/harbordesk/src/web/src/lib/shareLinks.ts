export function resolveShareURL(share: { token: string; url?: string }): string {
  if (share.url && /^https?:\/\//.test(share.url)) return share.url;
  return new URL(share.url || `/s/${share.token}`, window.location.origin).href;
}
