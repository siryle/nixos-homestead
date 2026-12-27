/**
 * Copy text to the clipboard using the async Clipboard API when available,
 * falling back to a hidden textarea + execCommand('copy') on plain HTTP origins.
 */
export async function copyText(text: string): Promise<void> {
  if (
    typeof navigator !== 'undefined' &&
    navigator.clipboard &&
    typeof navigator.clipboard.writeText === 'function'
  ) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // Fall through to execCommand fallback (e.g. non-secure HTTP or denied permission).
    }
  }
  if (
    typeof document === 'undefined' ||
    typeof document.createElement !== 'function'
  ) {
    throw new Error('Clipboard unavailable');
  }
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.top = '-9999px';
  textarea.style.left = '-9999px';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  const selection =
    typeof document.getSelection === 'function' ? document.getSelection() : null;
  const savedRange =
    selection && selection.rangeCount > 0 ? selection.getRangeAt(0) : null;
  try {
    textarea.focus();
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    const ok =
      typeof document.execCommand === 'function' &&
      document.execCommand('copy');
    if (!ok) {
      throw new Error('execCommand copy failed');
    }
  } finally {
    document.body.removeChild(textarea);
    if (selection && savedRange) {
      selection.removeAllRanges();
      selection.addRange(savedRange);
    }
  }
}
