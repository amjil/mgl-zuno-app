export function copyText(text: string): Promise<void> {
  if (copyWithExecCommand(text)) {
    return Promise.resolve();
  }
  if (navigator.clipboard?.writeText) {
    return Promise.race([
      navigator.clipboard.writeText(text),
      new Promise<never>((_, reject) => {
        window.setTimeout(() => reject(new Error('clipboard timeout')), 500);
      }),
    ]);
  }
  return Promise.reject(new Error('copy failed'));
}

function copyWithExecCommand(text: string): boolean {
  const active = document.activeElement;
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.setAttribute('aria-hidden', 'true');
  textarea.style.cssText =
    'position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;padding:0;border:0;writing-mode:horizontal-tb;font-size:12pt;';

  document.body.appendChild(textarea);
  textarea.focus({ preventScroll: true });
  textarea.select();
  textarea.setSelectionRange(0, text.length);

  let ok = false;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }

  textarea.remove();
  if (active instanceof HTMLElement) active.focus({ preventScroll: true });
  return ok;
}
