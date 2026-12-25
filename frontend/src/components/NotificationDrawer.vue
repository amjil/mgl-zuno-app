<script setup lang="ts">
import type { NotificationItem } from '../api/notifications';
import type { NotifDrawerMode } from '../composables/useNotifications';

const PREF_TYPES = [
  { type: '*', label: 'ᠪᠦᠬᠦ ᠮᠡᠳᠡᠭᠳᠡᠯ' },
  { type: 'social.follow', label: 'ᠳᠠᠭᠠᠬᠤ' },
  { type: 'social.like', label: 'ᠲᠠᠭᠠᠯᠠᠬᠤ' },
  { type: 'social.reply', label: 'ᠬᠠᠷᠢᠭᠤᠯᠬᠤ' },
  { type: 'social.repost', label: 'ᠳᠠᠮᠵᠢᠭᠤᠯᠬᠤ' },
  { type: 'social.mention', label: '@ ᠳᠤᠷᠠᠳᠬᠤ' },
];

const props = defineProps<{
  mode: NotifDrawerMode;
  items: NotificationItem[];
  totalUnread: number;
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  prefsLoading: boolean;
  prefsError?: string;
  savingKey: string;
  mandatoryTypes: string[];
  resolvePref: (notifType: string) => { inbox: boolean; push: boolean };
  isStandalone: boolean;
  isIosSafari: boolean;
  pushSupported: boolean;
  pushServerEnabled: boolean;
  pushPermission: NotificationPermission;
  pushSubscribed: boolean;
  pushBusy: boolean;
  pushError?: string;
}>();

const emit = defineEmits<{
  close: [];
  setMode: [mode: NotifDrawerMode];
  openItem: [item: NotificationItem];
  deleteItem: [item: NotificationItem];
  markAllRead: [];
  loadMore: [];
  togglePref: [payload: { notifType: string; field: 'inbox' | 'push' }];
  togglePush: [];
}>();

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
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

function isMandatory(notifType: string): boolean {
  return props.mandatoryTypes.includes(notifType);
}
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="emit('close')">
    <aside class="zuno-notif-drawer" aria-label="Notifications">
      <header class="zuno-notif-header">
        <span class="zuno-sheet-title mn-text">
          {{ mode === 'preferences' ? 'ᠲᠣᠬᠢᠷᠠᠭᠤᠯᠭ᠎ᠠ' : 'ᠮᠡᠳᠡᠭᠳᠡᠯ' }}
        </span>
        <span v-if="mode === 'inbox' && totalUnread > 0" class="zuno-tag-count">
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
            ✓
          </button>
          <button
            type="button"
            class="zuno-icon-btn"
            :title="mode === 'preferences' ? 'Back to inbox' : 'Preferences'"
            @click="emit('setMode', mode === 'preferences' ? 'inbox' : 'preferences')"
          >
            {{ mode === 'preferences' ? '‹' : '⚙' }}
          </button>
          <button type="button" class="zuno-icon-btn" aria-label="Close" @click="emit('close')">
            ×
          </button>
        </div>
      </header>

      <template v-if="mode === 'inbox'">
        <div class="zuno-notif-list">
          <div v-if="loading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
          <div v-else-if="items.length === 0" class="zuno-empty-card mn-text">ᠮᠡᠳᠡᠭᠳᠡᠯ ᠦᠭᠡᠢ</div>

          <article
            v-for="item in items"
            :key="item.notification_id"
            class="zuno-notif-card"
            :class="{ 'is-unread': !item.is_read }"
            @click="emit('openItem', item)"
          >
            <div class="zuno-notif-meta">
              <span v-if="!item.is_read" class="zuno-notif-dot" aria-hidden="true" />
              <span class="zuno-post-time">{{ formatShortTime(item.created_at) }}</span>
              <button
                type="button"
                class="zuno-icon-btn"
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
            class="zuno-vbtn zuno-load-more mn-text"
            :disabled="loadingMore"
            @click="emit('loadMore')"
          >
            {{ loadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
          </button>
        </div>
      </template>

      <template v-else>
        <p v-if="prefsError" class="zuno-sheet-error" role="alert">{{ prefsError }}</p>
        <div v-if="prefsLoading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
        <div v-else class="zuno-notif-prefs">
          <article class="zuno-pref-row">
            <span class="mn-text">ᠲᠦᠯᠬᠢᠬᠦ ᠮᠡᠳᠡᠭᠳᠡᠯ</span>
            <p v-if="isIosSafari && !isStandalone" class="zuno-report-desc">
              iOS: Add to Home Screen first
            </p>
            <p v-else-if="!pushSupported" class="zuno-report-desc">
              Web Push not supported
            </p>
            <p v-else-if="!pushServerEnabled" class="zuno-report-desc">
              VAPID not enabled
            </p>
            <template v-else>
              <button
                type="button"
                class="zuno-vbtn mn-text"
                :class="{ primary: pushSubscribed }"
                :disabled="pushBusy || pushPermission === 'denied'"
                @click="emit('togglePush')"
              >
                {{ pushBusy ? '…' : pushSubscribed ? 'ᠨᠡᠭᠡᠭᠡᠯᠲᠡᠲᠡᠢ' : 'ᠬᠠᠭᠠᠯᠲᠠᠲᠠᠢ' }}
              </button>
              <p v-if="pushPermission === 'denied'" class="zuno-sheet-error">
                Blocked in browser
              </p>
            </template>
            <p v-if="pushError" class="zuno-sheet-error" role="alert">{{ pushError }}</p>
          </article>

          <article v-for="row in PREF_TYPES" :key="row.type" class="zuno-pref-row">
            <span class="mn-text">{{ row.label }}</span>
            <button
              type="button"
              class="zuno-vbtn mn-text"
              :class="{ primary: resolvePref(row.type).inbox }"
              :disabled="isMandatory(row.type) || savingKey === `${row.type}:inbox`"
              @click="emit('togglePref', { notifType: row.type, field: 'inbox' })"
            >
              ᠬᠠᠢᠷᠴᠠᠭ
            </button>
            <button
              type="button"
              class="zuno-vbtn mn-text"
              :class="{ primary: resolvePref(row.type).push }"
              :disabled="isMandatory(row.type) || savingKey === `${row.type}:push`"
              @click="emit('togglePref', { notifType: row.type, field: 'push' })"
            >
              ᠲᠦᠯᠬᠢᠬᠦ
            </button>
          </article>
        </div>
      </template>
    </aside>
  </div>
</template>
