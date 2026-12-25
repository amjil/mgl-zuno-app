<script setup lang="ts">
import { computed } from 'vue';
import type { NotificationItem } from '../api/notifications';
import type {
  EffectivePrefState,
  NotifDrawerMode,
} from '../composables/useNotifications';

interface PrefTypeMeta {
  type: string;
  label: string;
  code: string;
}

const ZUNO_NOTIFICATION_TYPES: PrefTypeMeta[] = [
  { type: 'social.follow', label: 'ᠳᠠᠭᠠᠬᠤ', code: 'social.follow' },
  { type: 'social.like', label: 'ᠲᠠᠭᠠᠯᠠᠬᠤ', code: 'social.like' },
  { type: 'social.reply', label: 'ᠬᠠᠷᠢᠭᠤᠯᠬᠤ', code: 'social.reply' },
  { type: 'social.repost', label: 'ᠳᠠᠮᠵᠢᠭᠤᠯᠬᠤ', code: 'social.repost' },
  { type: 'social.mention', label: '@ ᠳᠤᠷᠠᠳᠬᠤ', code: 'social.mention' },
];

const props = defineProps<{
  mode: NotifDrawerMode;
  items: NotificationItem[];
  totalUnread: number;
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  prefsLoading: boolean;
  prefsError: string;
  savingPrefKeys: Record<string, boolean>;
  resolvePreference: (notificationType: string) => EffectivePrefState;
  pushSupported?: boolean;
  pushServerEnabled?: boolean;
  pushPermission?: NotificationPermission;
  pushSubscribed?: boolean;
  pushBusy?: boolean;
  pushError?: string;
  isIosSafari?: boolean;
  isStandalone?: boolean;
  canInstallPwa?: boolean;
}>();

const emit = defineEmits<{
  close: [];
  setMode: [mode: NotifDrawerMode];
  openItem: [item: NotificationItem];
  deleteItem: [item: NotificationItem];
  markAllRead: [];
  loadMore: [];
  updatePreference: [
    payload: {
      notificationType: string;
      inboxEnabled: boolean;
      pushEnabled: boolean;
    },
  ];
  togglePush: [];
  installApp: [];
}>();

const appMasterState = computed(() => props.resolvePreference('*'));

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

function isSaving(notifType: string): boolean {
  return Boolean(props.savingPrefKeys[`zuno:${notifType}`]);
}

function onToggleInbox(notifType: string, cur: EffectivePrefState): void {
  if (cur.mandatory || isSaving(notifType)) return;
  emit('updatePreference', {
    notificationType: notifType,
    inboxEnabled: !cur.inboxEnabled,
    pushEnabled: cur.pushEnabled,
  });
}

function onTogglePush(notifType: string, cur: EffectivePrefState): void {
  if (cur.pushMandatory || !cur.inboxEnabled || isSaving(notifType)) return;
  emit('updatePreference', {
    notificationType: notifType,
    inboxEnabled: cur.inboxEnabled,
    pushEnabled: !cur.pushEnabled,
  });
}

function formatShortTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  const today = new Date();
  if (d.toDateString() === today.toDateString()) return `${hh}:${mm}`;
  return `${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`;
}
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="emit('close')">
    <aside class="zuno-notif-drawer" aria-label="Notifications">
      <!-- Column 1: Vertical header -->
      <header class="zuno-notif-header">
        <span class="zuno-notif-heading mn-text">
          {{ mode === 'preferences' ? 'ᠲᠣᠬᠢᠷᠠᠭᠤᠯᠭ᠎ᠠ' : 'ᠮᠡᠳᠡᠭᠳᠡᠯ' }}
        </span>
        <span v-if="mode === 'inbox' && totalUnread > 0" class="zuno-notif-count">
          {{ totalUnread > 99 ? '99+' : totalUnread }}
        </span>

        <div class="zuno-notif-header-actions">
          <button
            v-if="mode === 'inbox'"
            type="button"
            class="zuno-icon-btn"
            title="Mark all as read"
            :disabled="totalUnread === 0"
            @click="emit('markAllRead')"
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="20 6 9 17 4 12" />
              <polyline points="22 10 13.5 18.5 11 16" />
            </svg>
          </button>

          <button
            type="button"
            class="zuno-icon-btn"
            :class="{ active: mode === 'preferences' }"
            :title="mode === 'preferences' ? 'Back to inbox' : 'Notification preferences'"
            :aria-pressed="mode === 'preferences'"
            @click="emit('setMode', mode === 'preferences' ? 'inbox' : 'preferences')"
          >
            <svg v-if="mode === 'inbox'" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="12" cy="12" r="3" />
              <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
            </svg>
            <svg v-else width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="15 18 9 12 15 6" />
            </svg>
          </button>

          <button type="button" class="zuno-icon-btn" aria-label="Close" @click="emit('close')">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round">
              <line x1="18" y1="6" x2="6" y2="18" />
              <line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>
      </header>

      <!-- Mode A: Inbox -->
      <template v-if="mode === 'inbox'">
        <div class="zuno-notif-list" data-mn-scroll-x>
          <div v-if="loading" class="zuno-notif-empty mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
          <div v-else-if="items.length === 0" class="zuno-notif-empty mn-text">ᠮᠡᠳᠡᠭᠳᠡᠯ ᠦᠭᠡᠢ</div>

          <article
            v-for="item in items"
            :key="item.notification_id"
            class="zuno-notif-card"
            :class="{ 'is-unread': !item.is_read }"
            @click="emit('openItem', item)"
          >
            <div class="zuno-notif-meta">
              <span v-if="!item.is_read" class="zuno-notif-dot" aria-hidden="true" />
              <span class="zuno-notif-time">{{ formatShortTime(item.created_at) }}</span>
              <button
                type="button"
                class="zuno-notif-del"
                title="Delete"
                @click.stop="emit('deleteItem', item)"
              >
                ×
              </button>
            </div>

            <h4 class="zuno-notif-title" :class="isMongolian(item.title) ? 'mn-text' : 'is-sideways'">
              {{ item.title }}
            </h4>

            <p
              v-if="item.body"
              class="zuno-notif-body"
              :class="isMongolian(item.body) ? 'mn-text' : 'is-sideways'"
            >
              {{ item.body }}
            </p>
          </article>

          <button
            v-if="hasMore"
            type="button"
            class="zuno-vbtn zuno-notif-more mn-text"
            :disabled="loadingMore"
            @click="emit('loadMore')"
          >
            {{ loadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
          </button>
        </div>
      </template>

      <!-- Mode B: Notification Preferences (Xamt-style cards & toggle switches) -->
      <template v-else>
        <div class="zuno-notif-list zuno-pref-list" data-mn-scroll-x>
          <!-- Device Web Push card -->
          <section class="zuno-pref-card is-device-push">
            <div class="zuno-pref-card-head">
              <span class="zuno-pref-badge">WEB PUSH</span>
              <h4 class="zuno-pref-title mn-text">ᠲᠥᠬᠥᠭᠡᠷᠦᠮᠵᠢ&#x202F;ᠶᠢᠨ ᠲᠦᠯᠬᠢᠯᠲᠡ</h4>
            </div>

            <div class="zuno-pref-switches">
              <p v-if="isIosSafari && !isStandalone" class="zuno-pref-note">
                iOS: Share → Add to Home Screen
              </p>
              <p v-else-if="!pushSupported" class="zuno-pref-note">
                Push unsupported
              </p>
              <p v-else-if="!pushServerEnabled" class="zuno-pref-note">
                mgl-push not configured
              </p>
              <button
                v-else
                type="button"
                role="switch"
                class="zuno-pref-row"
                :aria-checked="Boolean(pushSubscribed)"
                :disabled="pushBusy || pushPermission === 'denied'"
                @click="emit('togglePush')"
              >
                <span class="zuno-pref-row-label mn-text">
                  {{ pushSubscribed ? 'ᠨᠡᠭᠡᠭᠡᠯᠲᠡᠲᠡᠢ' : 'ᠬᠠᠭᠠᠯᠲᠠᠲᠠᠢ' }}
                </span>
                <span class="zuno-switch" :class="{ 'is-on': pushSubscribed }">
                  <span class="zuno-switch-thumb" />
                </span>
              </button>

              <p v-if="pushPermission === 'denied'" class="zuno-sheet-error">
                Permission blocked
              </p>
              <p v-if="pushError" class="zuno-sheet-error" role="alert">
                {{ pushError }}
              </p>

              <button
                v-if="canInstallPwa && !isStandalone"
                type="button"
                class="zuno-vbtn primary mn-text zuno-pwa-install-btn"
                @click="emit('installApp')"
              >
                ᠠᠫᠫ ᠰᠠᠭᠤᠯᠭᠠᠬᠤ
              </button>
            </div>
          </section>

          <p v-if="prefsError" class="zuno-sheet-error" role="alert">
            {{ prefsError }}
          </p>

          <div v-if="prefsLoading" class="zuno-notif-empty mn-text">
            ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…
          </div>

          <template v-else>
            <!-- Wildcard '*' master card -->
            <section class="zuno-pref-card is-master">
              <div class="zuno-pref-card-head">
                <span class="zuno-pref-badge">ZUNO · *</span>
                <h4 class="zuno-pref-title mn-text">ᠪᠦᠬᠦ ᠮᠡᠳᠡᠭᠳᠡᠯ</h4>
              </div>

              <div class="zuno-pref-switches">
                <button
                  type="button"
                  role="switch"
                  class="zuno-pref-row"
                  :aria-checked="appMasterState.inboxEnabled"
                  :disabled="isSaving('*')"
                  @click="onToggleInbox('*', appMasterState)"
                >
                  <span class="zuno-pref-row-label mn-text">ᠬᠠᠢᠷᠴᠠᠭ</span>
                  <span class="zuno-switch" :class="{ 'is-on': appMasterState.inboxEnabled }">
                    <span class="zuno-switch-thumb" />
                  </span>
                </button>

                <button
                  type="button"
                  role="switch"
                  class="zuno-pref-row"
                  :class="{ 'is-dim': !appMasterState.inboxEnabled }"
                  :aria-checked="appMasterState.inboxEnabled && appMasterState.pushEnabled"
                  :disabled="!appMasterState.inboxEnabled || isSaving('*')"
                  @click="onTogglePush('*', appMasterState)"
                >
                  <span class="zuno-pref-row-label mn-text">ᠲᠦᠯᠬᠢᠯᠲᠡ</span>
                  <span
                    class="zuno-switch"
                    :class="{ 'is-on': appMasterState.inboxEnabled && appMasterState.pushEnabled }"
                  >
                    <span class="zuno-switch-thumb" />
                  </span>
                </button>
              </div>
            </section>

            <!-- Per-type override cards -->
            <section
              v-for="meta in ZUNO_NOTIFICATION_TYPES"
              :key="meta.type"
              class="zuno-pref-card"
              :class="{
                'is-mandatory': resolvePreference(meta.type).mandatory,
                'is-inherited': resolvePreference(meta.type).inherited,
              }"
            >
              <div class="zuno-pref-card-head">
                <span class="zuno-pref-code">{{ meta.code }}</span>
                <h4 class="zuno-pref-title mn-text">{{ meta.label }}</h4>
                <span
                  v-if="resolvePreference(meta.type).mandatory"
                  class="zuno-pref-lock mn-text"
                >
                  ᠬᠠᠭᠠᠵᠤ ᠪᠣᠯᠬᠤ ᠦᠭᠡᠢ
                </span>
                <span
                  v-else-if="resolvePreference(meta.type).inherited"
                  class="zuno-pref-hint"
                >
                  *
                </span>
              </div>

              <div class="zuno-pref-switches">
                <button
                  type="button"
                  role="switch"
                  class="zuno-pref-row"
                  :aria-checked="resolvePreference(meta.type).inboxEnabled"
                  :disabled="resolvePreference(meta.type).mandatory || isSaving(meta.type)"
                  @click="onToggleInbox(meta.type, resolvePreference(meta.type))"
                >
                  <span class="zuno-pref-row-label mn-text">ᠬᠠᠢᠷᠴᠠᠭ</span>
                  <span
                    class="zuno-switch"
                    :class="{
                      'is-on': resolvePreference(meta.type).inboxEnabled,
                      'is-locked': resolvePreference(meta.type).mandatory,
                    }"
                  >
                    <span class="zuno-switch-thumb" />
                  </span>
                </button>

                <button
                  type="button"
                  role="switch"
                  class="zuno-pref-row"
                  :class="{ 'is-dim': !resolvePreference(meta.type).inboxEnabled }"
                  :aria-checked="
                    resolvePreference(meta.type).inboxEnabled &&
                    resolvePreference(meta.type).pushEnabled
                  "
                  :disabled="
                    resolvePreference(meta.type).pushMandatory ||
                    !resolvePreference(meta.type).inboxEnabled ||
                    isSaving(meta.type)
                  "
                  @click="onTogglePush(meta.type, resolvePreference(meta.type))"
                >
                  <span class="zuno-pref-row-label mn-text">ᠲᠦᠯᠬᠢᠯᠲᠡ</span>
                  <span
                    class="zuno-switch"
                    :class="{
                      'is-on':
                        resolvePreference(meta.type).inboxEnabled &&
                        resolvePreference(meta.type).pushEnabled,
                      'is-locked': resolvePreference(meta.type).pushMandatory,
                    }"
                  >
                    <span class="zuno-switch-thumb" />
                  </span>
                </button>
              </div>
            </section>
          </template>
        </div>
      </template>
    </aside>
  </div>
</template>
