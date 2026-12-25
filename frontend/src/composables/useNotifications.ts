import { onBeforeUnmount, ref, watch, type Ref } from 'vue';
import {
  NotificationApiClient,
  type NotificationItem,
  type NotificationPreference,
} from '../api/notifications';
import type { UserProfile } from '../api/zuno';

export type NotifDrawerMode = 'inbox' | 'preferences';

export interface EffectivePrefState {
  inboxEnabled: boolean;
  pushEnabled: boolean;
  inherited: boolean;
  mandatory: boolean;
  pushMandatory: boolean;
}

const APP_ID = 'zuno';

export function useNotifications(options: {
  user: Ref<UserProfile | null>;
  getAccessToken: () => Promise<string | null>;
  onIncoming?: (title: string, body: string) => void;
}) {
  const api = new NotificationApiClient(options.getAccessToken);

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
  const prefsLoaded = ref(false);
  const prefsError = ref('');
  const savingPrefKeys = ref<Record<string, boolean>>({});

  let stopStream: (() => void) | null = null;

  function prefKey(notificationType: string): string {
    return `${APP_ID}:${notificationType}`;
  }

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

  async function loadPreferences(force = false): Promise<void> {
    if (!options.user.value || prefsLoading.value || (prefsLoaded.value && !force)) return;
    prefsLoading.value = true;
    prefsError.value = '';
    try {
      const res = await api.listPreferences(APP_ID);
      preferences.value = res.items ?? [];
      if (res.mandatory_types?.length) {
        mandatoryTypes.value = res.mandatory_types;
      }
      prefsLoaded.value = true;
    } catch (err) {
      prefsError.value = err instanceof Error ? err.message : 'Failed to load preferences';
    } finally {
      prefsLoading.value = false;
    }
  }

  function setDrawerMode(next: NotifDrawerMode): void {
    mode.value = next;
    if (next === 'preferences') {
      void loadPreferences();
    } else {
      void loadInbox(true);
    }
  }

  function resolvePreference(notificationType: string): EffectivePrefState {
    const wildcard = preferences.value.find(
      (p) => p.app_id === APP_ID && p.notification_type === '*',
    );
    const exact =
      notificationType === '*'
        ? wildcard
        : preferences.value.find(
            (p) => p.app_id === APP_ID && p.notification_type === notificationType,
          );

    const isMandatory =
      notificationType !== '*' && mandatoryTypes.value.includes(notificationType);
    const isPushMandatory = notificationType === 'security.alert';

    let inboxEnabled = true;
    let pushEnabled = true;
    if (wildcard) {
      inboxEnabled = wildcard.inbox_enabled;
      pushEnabled = wildcard.push_enabled;
    }
    if (exact) {
      inboxEnabled = exact.inbox_enabled;
      pushEnabled = exact.push_enabled;
    }
    if (isMandatory) {
      inboxEnabled = true;
      if (isPushMandatory) pushEnabled = true;
    }

    return {
      inboxEnabled,
      pushEnabled,
      inherited: notificationType !== '*' && !exact,
      mandatory: isMandatory,
      pushMandatory: isPushMandatory,
    };
  }

  async function updatePreference(input: {
    notificationType: string;
    inboxEnabled: boolean;
    pushEnabled: boolean;
  }): Promise<void> {
    const key = prefKey(input.notificationType);
    if (savingPrefKeys.value[key]) return;

    prefsError.value = '';
    const prevList = preferences.value.map((p) => ({ ...p }));
    const optimistic: NotificationPreference = {
      user_id: options.user.value?.user_id ?? '',
      app_id: APP_ID,
      notification_type: input.notificationType,
      inbox_enabled: input.inboxEnabled,
      push_enabled: input.pushEnabled,
      updated_at: new Date().toISOString(),
    };

    const idx = preferences.value.findIndex(
      (p) => p.app_id === APP_ID && p.notification_type === input.notificationType,
    );
    if (idx >= 0) {
      preferences.value = [
        ...preferences.value.slice(0, idx),
        optimistic,
        ...preferences.value.slice(idx + 1),
      ];
    } else {
      preferences.value = [...preferences.value, optimistic];
    }

    savingPrefKeys.value = { ...savingPrefKeys.value, [key]: true };
    try {
      const saved = await api.upsertPreference(APP_ID, input.notificationType, {
        inbox_enabled: input.inboxEnabled,
        push_enabled: input.pushEnabled,
      });
      const savedIdx = preferences.value.findIndex(
        (p) => p.app_id === saved.app_id && p.notification_type === saved.notification_type,
      );
      if (savedIdx >= 0) {
        preferences.value = [
          ...preferences.value.slice(0, savedIdx),
          saved,
          ...preferences.value.slice(savedIdx + 1),
        ];
      }
    } catch (err) {
      preferences.value = prevList;
      prefsError.value = err instanceof Error ? err.message : 'Failed to save preference';
    } finally {
      const nextSaving = { ...savingPrefKeys.value };
      delete nextSaving[key];
      savingPrefKeys.value = nextSaving;
    }
  }

  async function openDrawer(): Promise<void> {
    drawerOpen.value = true;
    if (mode.value === 'preferences') {
      await Promise.all([loadPreferences(true), refreshUnread()]);
    } else {
      await Promise.all([loadInbox(true), refreshUnread()]);
    }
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
      if (uid) {
        startStream();
      } else {
        stopStream?.();
        stopStream = null;
        totalUnread.value = 0;
        items.value = [];
        preferences.value = [];
        prefsLoaded.value = false;
        prefsError.value = '';
        savingPrefKeys.value = {};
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
    savingPrefKeys,
    openDrawer,
    setDrawerMode,
    loadInbox,
    loadPreferences,
    resolvePreference,
    updatePreference,
    markItemRead,
    markIdRead,
    markAllRead,
    deleteItem,
  };
}
