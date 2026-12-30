import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue';
import type { UserProfile, WebPushSubscriptionPayload, ZunoApiClient } from '../api/zuno';

const PENDING_UNSUB_KEY = 'zuno_pending_unsub_endpoint';

function urlBase64ToUint8Array(base64String: string): Uint8Array<ArrayBuffer> {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
  const raw = window.atob(base64);
  const buffer = new ArrayBuffer(raw.length);
  const output = new Uint8Array(buffer);
  for (let i = 0; i < raw.length; i++) {
    output[i] = raw.charCodeAt(i);
  }
  return output;
}

function extractKeys(sub: PushSubscription | PushSubscriptionJSON): WebPushSubscriptionPayload | null {
  const json = typeof (sub as PushSubscription).toJSON === 'function'
    ? (sub as PushSubscription).toJSON()
    : (sub as PushSubscriptionJSON);
  const endpoint = json.endpoint || '';
  const p256dh = json.keys?.p256dh || '';
  const auth = json.keys?.auth || '';
  if (!endpoint || !p256dh || !auth) return null;
  return {
    endpoint,
    p256dh,
    auth,
    expiration_time: json.expirationTime ?? null,
  };
}

function matchesVapidKey(sub: PushSubscription, expectedBase64Key: string): boolean {
  const raw = sub.options?.applicationServerKey;
  if (!raw || !expectedBase64Key) return false;
  try {
    const current = new Uint8Array(raw);
    const expected = urlBase64ToUint8Array(expectedBase64Key);
    if (current.byteLength !== expected.byteLength) return false;
    for (let i = 0; i < current.byteLength; i++) {
      if (current[i] !== expected[i]) return false;
    }
    return true;
  } catch {
    return false;
  }
}

function formatError(stage: string, err: unknown): string {
  const msg = err instanceof Error ? err.message : String(err);
  if (/failed to fetch/i.test(msg)) {
    return `${stage}: network error (${msg})`;
  }
  return msg;
}

function readPendingUnsubEndpoint(): string {
  try {
    return (localStorage.getItem(PENDING_UNSUB_KEY) || '').trim();
  } catch {
    return '';
  }
}

function writePendingUnsubEndpoint(endpoint: string): void {
  try {
    localStorage.setItem(PENDING_UNSUB_KEY, endpoint);
  } catch {
    // Ignore storage failures
  }
}

function clearPendingUnsubEndpoint(): void {
  try {
    localStorage.removeItem(PENDING_UNSUB_KEY);
  } catch {
    // Ignore storage failures
  }
}

export function useWebPush(options: {
  api: ZunoApiClient;
  user: Ref<UserProfile | null>;
}) {
  const supported = ref(
    typeof window !== 'undefined' &&
      'serviceWorker' in navigator &&
      'PushManager' in window &&
      'Notification' in window,
  );
  const serverEnabled = ref(false);
  const permission = ref<NotificationPermission>(
    typeof Notification !== 'undefined' ? Notification.permission : 'default',
  );
  const subscribed = ref(false);
  const busy = ref(false);
  const error = ref('');

  let vapidPublicKey = '';

  async function getRegistration(): Promise<ServiceWorkerRegistration | null> {
    if (!supported.value) return null;
    try {
      return await navigator.serviceWorker.ready;
    } catch {
      return null;
    }
  }

  async function flushPendingUnsubscribe(skipEndpoint = ''): Promise<void> {
    if (!options.user.value) return;
    const endpoint = readPendingUnsubEndpoint();
    if (!endpoint) return;
    if (skipEndpoint && endpoint === skipEndpoint) {
      clearPendingUnsubEndpoint();
      return;
    }
    try {
      await options.api.deletePushSubscription(endpoint);
      clearPendingUnsubEndpoint();
    } catch {
      // Retry on next refresh or online event
    }
  }

  async function dropMismatchedSubscription(sub: PushSubscription): Promise<void> {
    try {
      await options.api.deletePushSubscription(sub.endpoint);
      if (readPendingUnsubEndpoint() === sub.endpoint) {
        clearPendingUnsubEndpoint();
      }
    } catch {
      writePendingUnsubEndpoint(sub.endpoint);
    }
    await sub.unsubscribe();
  }

  async function refreshState(): Promise<void> {
    error.value = '';
    if (!supported.value) return;
    permission.value = Notification.permission;

    try {
      const cfg = await options.api.getVapidKey();
      serverEnabled.value = Boolean(cfg.enabled && cfg.public_key);
      vapidPublicKey = cfg.public_key || '';
    } catch {
      serverEnabled.value = false;
      vapidPublicKey = '';
    }

    if (!options.user.value) {
      subscribed.value = false;
      return;
    }

    const reg = await getRegistration();
    if (!reg) return;

    const existing = await reg.pushManager.getSubscription();
    await flushPendingUnsubscribe(existing?.endpoint || '');

    if (!existing) {
      subscribed.value = false;
      return;
    }

    if (serverEnabled.value && vapidPublicKey) {
      // If the browser still has a subscription for an old VAPID public key, unsubscribe and silently resubscribe so auth does not fail later at push time
      if (!matchesVapidKey(existing, vapidPublicKey)) {
        try {
          await dropMismatchedSubscription(existing);
        } catch {
          subscribed.value = false;
          return;
        }
        if (Notification.permission !== 'granted') {
          subscribed.value = false;
          return;
        }
        try {
          const fresh = await reg.pushManager.subscribe({
            userVisibleOnly: true,
            applicationServerKey: urlBase64ToUint8Array(vapidPublicKey),
          });
          const freshKeys = extractKeys(fresh);
          if (!freshKeys) {
            await fresh.unsubscribe().catch(() => {});
            subscribed.value = false;
            return;
          }
          try {
            await options.api.savePushSubscription(freshKeys);
            if (readPendingUnsubEndpoint() === freshKeys.endpoint) {
              clearPendingUnsubEndpoint();
            }
            subscribed.value = true;
          } catch {
            await fresh.unsubscribe().catch(() => {});
            subscribed.value = false;
          }
        } catch {
          subscribed.value = false;
        }
        return;
      }

      const keys = extractKeys(existing);
      if (keys) {
        try {
          await options.api.savePushSubscription(keys);
          subscribed.value = true;
        } catch {
          subscribed.value = false;
        }
        return;
      }
    }
    subscribed.value = true;
  }

  async function enablePush(): Promise<boolean> {
    if (!supported.value || !options.user.value || busy.value) return false;
    busy.value = true;
    error.value = '';
    let createdNewSub: PushSubscription | null = null;

    try {
      // When explicitly enabling, refetch the current VAPID public key instead of reusing a stale in-memory cache
      try {
        const cfg = await options.api.getVapidKey();
        serverEnabled.value = Boolean(cfg.enabled && cfg.public_key);
        vapidPublicKey = cfg.public_key || '';
      } catch (err) {
        throw new Error(formatError('vapid-key', err));
      }
      if (!serverEnabled.value || !vapidPublicKey) {
        throw new Error('Server Web Push (VAPID) is not configured');
      }

      const perm = await Notification.requestPermission();
      permission.value = perm;
      if (perm !== 'granted') {
        throw new Error('Notification permission denied');
      }

      const reg = await getRegistration();
      if (!reg) throw new Error('Service Worker not ready');

      let sub = await reg.pushManager.getSubscription();
      if (sub && !matchesVapidKey(sub, vapidPublicKey)) {
        try {
          await dropMismatchedSubscription(sub);
        } catch (err) {
          throw new Error(formatError('unsubscribe-stale', err));
        }
        sub = null;
      }

      if (!sub) {
        try {
          sub = await reg.pushManager.subscribe({
            userVisibleOnly: true,
            applicationServerKey: urlBase64ToUint8Array(vapidPublicKey),
          });
          createdNewSub = sub;
        } catch (err) {
          throw new Error(formatError('pushManager.subscribe', err));
        }
      }

      const keys = extractKeys(sub);
      if (!keys) throw new Error('Failed to read browser push encryption keys');

      try {
        await options.api.savePushSubscription(keys);
      } catch (err) {
        if (createdNewSub) {
          await createdNewSub.unsubscribe().catch(() => {});
        }
        throw new Error(formatError('save-subscription', err));
      }

      if (readPendingUnsubEndpoint() === keys.endpoint) {
        clearPendingUnsubEndpoint();
      }
      subscribed.value = true;
      return true;
    } catch (err) {
      subscribed.value = false;
      error.value = err instanceof Error ? err.message : String(err);
      return false;
    } finally {
      busy.value = false;
    }
  }

  async function disablePush(silent = false): Promise<void> {
    if (!supported.value || (busy.value && !silent)) return;
    if (!silent) {
      busy.value = true;
      error.value = '';
    }
    try {
      const reg = await getRegistration();
      const sub = await reg?.pushManager.getSubscription();
      if (sub) {
        try {
          await options.api.deletePushSubscription(sub.endpoint);
          if (readPendingUnsubEndpoint() === sub.endpoint) {
            clearPendingUnsubEndpoint();
          }
        } catch {
          writePendingUnsubEndpoint(sub.endpoint);
        }
        await sub.unsubscribe().catch(() => {});
      }
      subscribed.value = false;
    } catch (err) {
      if (!silent) error.value = err instanceof Error ? err.message : String(err);
    } finally {
      if (!silent) busy.value = false;
    }
  }

  async function togglePush(): Promise<void> {
    if (subscribed.value) await disablePush(false);
    else await enablePush();
  }

  function onSwMessage(event: MessageEvent): void {
    const data = event.data as {
      type?: string;
      subscription?: PushSubscriptionJSON;
    } | undefined;
    if (data?.type === 'ZUNO_PUSH_RESUBSCRIBE' && data.subscription && options.user.value) {
      const keys = extractKeys(data.subscription);
      if (keys) {
        void options.api.savePushSubscription(keys).catch(() => {});
      }
    }
  }

  watch(
    () => options.user.value?.user_id ?? '',
    (uid) => {
      if (uid) void refreshState();
      else subscribed.value = false;
    },
    { immediate: true },
  );

  function onOnline(): void {
    if (options.user.value) void flushPendingUnsubscribe();
  }

  onMounted(() => {
    if (supported.value) {
      navigator.serviceWorker.addEventListener('message', onSwMessage);
    }
    window.addEventListener('online', onOnline);
  });

  onBeforeUnmount(() => {
    if (supported.value) {
      navigator.serviceWorker.removeEventListener('message', onSwMessage);
    }
    window.removeEventListener('online', onOnline);
  });

  return {
    supported,
    serverEnabled,
    permission,
    subscribed,
    busy,
    error,
    refreshState,
    enablePush,
    disablePush,
    togglePush,
  };
}
