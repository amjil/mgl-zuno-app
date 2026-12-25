const IS_HTTPS = typeof window !== 'undefined' && window.location.protocol === 'https:';
const DEFAULT_HOST = typeof window !== 'undefined' ? window.location.hostname : '127.0.0.1';
const STORAGE_BASE = (
  import.meta.env.VITE_STORAGE_URL ||
  (IS_HTTPS ? 'https://storage.amjil.net' : `http://${DEFAULT_HOST}:5000`)
).replace(/\/+$/, '');

const ALLOWED_IMAGE_TYPES = new Set(['image/jpeg', 'image/png', 'image/webp']);

export interface UploadedImage {
  file_id: string;
}

export async function uploadZunoImage(
  file: File,
  getToken: () => Promise<string | null>,
  isPrivate = false,
): Promise<UploadedImage> {
  if (!ALLOWED_IMAGE_TYPES.has(file.type)) {
    throw new Error('Only JPEG, PNG, and WebP images are supported');
  }
  const token = await getToken();
  if (!token) {
    throw new Error('Authentication required');
  }

  const form = new FormData();
  form.append('visibility', isPrivate ? 'private' : 'public');
  form.append('file', file, file.name);

  const base = import.meta.env.DEV ? '/storage' : STORAGE_BASE;
  const res = await fetch(`${base}/api/v1/images`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
      'X-App-Name': 'zuno',
    },
    body: form,
  });

  if (!res.ok) {
    const text = await res.text().catch(() => '');
    throw new Error(`Image upload failed (HTTP ${res.status}): ${text || res.statusText}`);
  }

  const data = (await res.json()) as Record<string, unknown>;
  return { file_id: String(data.id) };
}
