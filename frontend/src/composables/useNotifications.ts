import { onBeforeUnmount, ref, watch, type Ref } from 'vue';
import {
  NotificationApiClient,
  type NotificationItem,
  type NotificationPreference,
} from '../api/notifications';
import type { UserProfile } from '../api/zuno';

export type NotifDrawerMode = 'inbox' | 'preferences';

export function useNotifications(options: {
  user: Ref<UserProfile | null>;
  getAccessToken: () => Promise<string | null>;
  onIncoming?: (title: string, body: string) => void;
}) {
  const api = new NotificationApiClient(options.getAccessToken);

  const APP_ID = 'zuno';
  const drawerOpen = ref(false);
  const mode = ref<NotifDrawerMode>('inbox');
  const items = ref<NotificationItem[]>([]);
  const nextCursor = ref('');
  const loading = ref(false);
  const loadingMore = ref(false);
  const totalUnread = ref(0);

  const preferences = ref<NotificationPreference[]>([]);
  const mandatoryTypes = ref<string[]>(['security.alert']);
  const prefsLoading = ref(false);
  const prefsError = ref('');
  const savingKey = ref('');

  let stopStream: (() => void) | null = null;

  async function refreshUnread(): Promise<void> {
    if (!options.user.value) {
      totalUnread.value = 0;
      return;
    }
    try {
      const res = await api.unreadCount({ appId: APP_ID });
      totalUnread.value = res.by_app?.[APP_ID] ?? res.total ?? 0;
    } catch {
      // Keep UI resilient if notification service is offline
    }
  }

  async function loadInbox(reset = true): Promise<void> {
    if (!options.user.value) return;
    if (reset) loading.value = true;
    else {
      if (!nextCursor.value || loadingMore.value) return;
      loadingMore.value = true;
    }
    try {
      const res = await api.list({
        appId: APP_ID,
        limit: 25,
        cursor: reset ? undefined : nextCursor.value,
      });
      items.value = reset ? res.items : [...items.value, ...res.items];
      nextCursor.value = res.next_cursor ?? '';
    } finally {
      loading.value = false;
      loadingMore.value = false;
    }
  }

  async function loadPreferences(): Promise<void> {
    if (!options.user.value) return;
    prefsLoading.value = true;
    prefsError.value = '';
    try {
      const res = await api.listPreferences(APP_ID);
      preferences.value = res.items ?? [];
      if (res.mandatory_types?.length) mandatoryTypes.value = res.mandatory_types;
    } catch (err) {
      prefsError.value = err instanceof Error ? err.message : 'Failed to load preferences';
    } finally {
      prefsLoading.value = false;
    }
  }

  function resolvePref(notifType: string): { inbox: boolean; push: boolean } {
    const wild = preferences.value.find((p) => p.app_id === APP_ID && p.notification_type === '*');
    const exact =
      notifType === '*'
        ? wild
        : preferences.value.find((p) => p.app_id === APP_ID && p.notification_type === notifType);
    return {
      inbox: exact ? exact.inbox_enabled : wild ? wild.inbox_enabled : true,
      push: exact ? exact.push_enabled : wild ? wild.push_enabled : true,
    };
  }

  async function togglePref(notifType: string, field: 'inbox' | 'push'): Promise<void> {
    if (savingKey.value) return;
    prefsError.value = '';
    const cur = resolvePref(notifType);
    const nextInbox = field === 'inbox' ? !cur.inbox : cur.inbox;
    const nextPush = field === 'push' ? !cur.push : cur.push;
    const prevSnapshot = preferences.value.map((p) => ({ ...p }));

    const optimistic: NotificationPreference = {
      user_id: options.user.value?.user_id ?? '',
      app_id: APP_ID,
      notification_type: notifType,
      inbox_enabled: nextInbox,
      push_enabled: nextPush,
      updated_at: new Date().toISOString(),
    };
    const existingIdx = preferences.value.findIndex(
      (p) => p.app_id === APP_ID && p.notification_type === notifType,
    );
    if (existingIdx >= 0) preferences.value.splice(existingIdx, 1, optimistic);
    else preferences.value.push(optimistic);

    savingKey.value = `${notifType}:${field}`;
    try {
      const saved = await api.upsertPreference(APP_ID, notifType, {
        inbox_enabled: nextInbox,
        push_enabled: nextPush,
      });
      const idx = preferences.value.findIndex(
        (p) => p.app_id === saved.app_id && p.notification_type === saved.notification_type,
      );
      if (idx >= 0) preferences.value.splice(idx, 1, saved);
      else preferences.value.push(saved);
    } catch (err) {
      preferences.value = prevSnapshot;
      prefsError.value = err instanceof Error ? err.message : 'Failed to save preference';
    } finally {
      savingKey.value = '';
    }
  }

  async function openDrawer(): Promise<void> {
    drawerOpen.value = true;
    await Promise.all([
      mode.value === 'inbox' ? loadInbox(true) : loadPreferences(),
      refreshUnread(),
    ]);
  }

  async function markItemRead(item: NotificationItem): Promise<void> {
    if (item.is_read) return;
    item.is_read = true;
    await api.markRead(item.notification_id).catch(() => {});
    await refreshUnread();
  }

  async function markIdRead(notificationId: string): Promise<void> {
    if (!notificationId) return;
    const existing = items.value.find((n) => n.notification_id === notificationId);
    if (existing) {
      await markItemRead(existing);
      return;
    }
    await api.markRead(notificationId).catch(() => {});
    await refreshUnread();
  }

  async function markAllRead(): Promise<void> {
    await api.markReadAll(APP_ID);
    for (const n of items.value) n.is_read = true;
    await refreshUnread();
  }

  async function deleteItem(item: NotificationItem): Promise<void> {
    items.value = items.value.filter((n) => n.notification_id !== item.notification_id);
    await api.softDelete(item.notification_id).catch(() => {});
    await refreshUnread();
  }

  function startStream(): void {
    stopStream?.();
    stopStream = null;
    if (!options.user.value) return;

    void refreshUnread();
    stopStream = api.connectStream({
      onConnected: () => void refreshUnread(),
      onCreated: (evt) => {
        if (evt.app_id !== APP_ID) return;
        totalUnread.value += 1;
        if (drawerOpen.value) {
          items.value = [
            {
              notification_id: evt.notification_id,
              user_id: evt.user_id,
              app_id: evt.app_id,
              type: evt.notification_type,
              title: evt.title,
              body: evt.body,
              deep_link: evt.deep_link,
              is_read: false,
              created_at: evt.created_at,
            },
            ...items.value,
          ];
        }
        options.onIncoming?.(evt.title, evt.body || '');
      },
      onRead: () => void refreshUnread(),
      onDeleted: (evt) => {
        if (evt.notification_id) {
          items.value = items.value.filter((n) => n.notification_id !== evt.notification_id);
        }
        void refreshUnread();
      },
    });
  }

  watch(
    () => options.user.value?.user_id ?? '',
    (uid) => {
      if (uid) startStream();
      else {
        stopStream?.();
        stopStream = null;
        totalUnread.value = 0;
        items.value = [];
      }
    },
    { immediate: true },
  );

  onBeforeUnmount(() => {
    stopStream?.();
    stopStream = null;
  });

  return {
    drawerOpen,
    mode,
    items,
    nextCursor,
    loading,
    loadingMore,
    totalUnread,
    preferences,
    mandatoryTypes,
    prefsLoading,
    prefsError,
    savingKey,
    openDrawer,
    loadInbox,
    loadPreferences,
    resolvePref,
    togglePref,
    markItemRead,
    markIdRead,
    markAllRead,
    deleteItem,
  };
}
