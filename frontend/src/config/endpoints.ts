const IS_HTTPS = typeof window !== 'undefined' && window.location.protocol === 'https:';
const DEFAULT_HOST = typeof window !== 'undefined' ? window.location.hostname : '127.0.0.1';
const DEFAULT_ORIGIN =
  typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1:4006';

function resolveEndpoint(
  envVal: string | undefined,
  httpsDefault: string,
  devPort: number,
): string {
  const raw = (envVal || '').trim();
  if (raw) return raw.replace(/\/+$/, '');
  return (IS_HTTPS ? httpsDefault : `http://${DEFAULT_HOST}:${devPort}`).replace(/\/+$/, '');
}

export const ZUNO_API_BASE = resolveEndpoint(
  import.meta.env.VITE_ZUNO_API_URL,
  DEFAULT_ORIGIN,
  4006,
);

export const STORAGE_BASE = resolveEndpoint(
  import.meta.env.VITE_STORAGE_URL,
  'https://storage.amjil.net',
  5000,
);

export const NOTIFICATION_BASE = resolveEndpoint(
  import.meta.env.VITE_NOTIFICATION_BASE_URL,
  'https://notification.amjil.net',
  4005,
);

export const MESSAGING_BASE = resolveEndpoint(
  import.meta.env.VITE_MESSAGING_URL,
  'https://messaging.amjil.net',
  4003,
);

export const IME_BASE = resolveEndpoint(
  import.meta.env.VITE_IME_BASE_URL,
  'https://ime.amjil.net',
  3003,
);
