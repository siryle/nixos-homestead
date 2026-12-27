/**
 * Build the cache-busted avatar URL for the current authenticated user.
 */
export function avatarUrl(ver: number): string {
  return `/api/harbordesk/avatar?v=${ver}`;
}
