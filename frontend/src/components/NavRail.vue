<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import type { UserProfile } from '../api/zuno';
import AvatarInitial from './AvatarInitial.vue';

defineOptions({ inheritAttrs: false });

export type NavTab =
  | 'feed'
  | 'search'
  | 'hashtag'
  | 'bookmarks'
  | 'settings'
  | 'admin'
  | 'profile'
  | 'post'
  | 'messages';

export type ConnectionStatus = 'connected' | 'connecting' | 'reconnecting' | 'disconnected';

const props = defineProps<{
  activeTab: NavTab;
  user: UserProfile | null;
  unreadCount?: number;
  unreadMessages?: number;
  connectionState?: ConnectionStatus;
}>();

const emit = defineEmits<{
  navigate: [tab: 'feed' | 'search' | 'bookmarks' | 'settings' | 'admin' | 'profile' | 'messages'];
  compose: [];
  openNotifications: [];
  openBlocks: [];
  login: [];
  logout: [];
}>();

const menuOpen = ref(false);
const avatarWrapRef = ref<HTMLElement | null>(null);
const menuRef = ref<HTMLElement | null>(null);
const menuStyle = ref<Record<string, string>>({});

const unreadLabel = computed(() => {
  const n = props.unreadCount ?? 0;
  if (n <= 0) return '';
  return n > 99 ? '99+' : String(n);
});

const unreadMessagesLabel = computed(() => {
  const n = props.unreadMessages ?? 0;
  if (n <= 0) return '';
  return n > 99 ? '99+' : String(n);
});

const connStatus = computed<ConnectionStatus>(() => props.connectionState ?? 'disconnected');

const connLabel = computed(() => {
  if (connStatus.value === 'connected') return 'ᠬᠣᠯᠪᠣᠭᠳᠠᠭᠰᠠᠨ';
  if (connStatus.value === 'connecting' || connStatus.value === 'reconnecting') {
    return 'ᠬᠣᠯᠪᠣᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…';
  }
  return 'ᠲᠠᠰᠤᠷᠠᠭᠰᠠᠨ';
});

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

function positionMenu(): void {
  const anchor = avatarWrapRef.value;
  if (!anchor) return;
  const rect = anchor.getBoundingClientRect();
  const vh = window.visualViewport?.height ?? window.innerHeight;
  const left = Math.max(8, Math.round(rect.right + 10));
  const bottom = Math.max(10, Math.round(vh - rect.bottom));
  menuStyle.value = {
    left: `${left}px`,
    bottom: `${bottom}px`,
  };
}

function closeMenu(): void {
  menuOpen.value = false;
}

async function toggleMenu(): Promise<void> {
  if (!props.user) {
    emit('login');
    return;
  }
  menuOpen.value = !menuOpen.value;
  if (menuOpen.value) {
    await nextTick();
    positionMenu();
  }
}

function handleMenuAction(action: 'profile' | 'blocks' | 'logout'): void {
  closeMenu();
  if (action === 'profile') emit('navigate', 'profile');
  else if (action === 'blocks') emit('openBlocks');
  else emit('logout');
}

function onDocumentPointerDown(e: PointerEvent): void {
  if (!menuOpen.value) return;
  const target = e.target as Node | null;
  if (avatarWrapRef.value?.contains(target) || menuRef.value?.contains(target)) return;
  closeMenu();
}

function onDocumentKeydown(e: KeyboardEvent): void {
  if (menuOpen.value && e.key === 'Escape') {
    closeMenu();
  }
}

function onViewportResize(): void {
  if (menuOpen.value) positionMenu();
}

watch(
  () => props.user?.user_id ?? '',
  (uid) => {
    if (!uid) closeMenu();
  },
);

onMounted(() => {
  document.addEventListener('pointerdown', onDocumentPointerDown, true);
  window.addEventListener('keydown', onDocumentKeydown);
  window.addEventListener('resize', onViewportResize);
});

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocumentPointerDown, true);
  window.removeEventListener('keydown', onDocumentKeydown);
  window.removeEventListener('resize', onViewportResize);
});
</script>

<template>
  <aside class="zuno-nav-rail" v-bind="$attrs" aria-label="Primary navigation">
    <button
      type="button"
      class="zuno-brand-btn"
      title="Zuno — ᠵᠦᠨᠣ"
      @click="emit('navigate', 'feed')"
    >
      <span class="mn-text">ᠵ</span>
    </button>

    <nav class="zuno-nav-items">
      <button
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'feed' }"
        title="ᠨᠢᠭᠤᠷ · ᠨᠡᠭᠡᠭᠡᠬᠦ (Home & Explore)"
        @click="emit('navigate', 'feed')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 9l9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
          <polyline points="9 22 9 12 15 12 15 22" />
        </svg>
      </button>

      <button
        type="button"
        class="zuno-rail-btn"
        title="ᠮᠡᠳᠡᠭᠳᠡᠯ (Notifications)"
        @click="user ? emit('openNotifications') : emit('login')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M18 8A6 6 0 0 0 6 8c0 7-3 9-3 9h18s-3-2-3-9" />
          <path d="M13.73 21a2 2 0 0 1-3.46 0" />
        </svg>
        <span v-if="unreadLabel" class="zuno-rail-badge">{{ unreadLabel }}</span>
      </button>

      <button
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'messages' }"
        title="ᠵᠤᠷᠪᠤᠰ (Messages)"
        @click="user ? emit('navigate', 'messages') : emit('login')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
        </svg>
        <span v-if="unreadMessagesLabel" class="zuno-rail-badge is-msg">{{ unreadMessagesLabel }}</span>
      </button>

      <button
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'search' }"
        title="ᠬᠠᠢᠯᠲᠠ (Search)"
        @click="emit('navigate', 'search')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="11" cy="11" r="7" />
          <line x1="21" y1="21" x2="16.65" y2="16.65" />
        </svg>
      </button>

      <button
        v-if="user"
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'bookmarks' }"
        title="ᠬᠠᠳᠠᠭᠠᠯᠠᠭᠰᠠᠨ (Bookmarks)"
        @click="emit('navigate', 'bookmarks')"
      >
        <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
        </svg>
      </button>

      <button
        v-if="user"
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'settings' }"
        title="ᠲᠣᠬᠢᠷᠠᠭᠤᠯᠭ᠎ᠠ (Settings)"
        @click="emit('navigate', 'settings')"
      >
        <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="12" r="3" />
          <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
        </svg>
      </button>

      <button
        v-if="user?.is_admin"
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'admin' }"
        title="ᠬᠢᠨᠠᠯᠲᠠ (Moderation)"
        @click="emit('navigate', 'admin')"
      >
        <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
        </svg>
      </button>

      <div class="zuno-rail-sep" />

      <button
        type="button"
        class="zuno-rail-btn is-compose"
        title="ᠨᠡᠢᠲᠡᠯᠡᠬᠦ (New Post)"
        @click="user ? emit('compose') : emit('login')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 5v14M5 12h14" />
        </svg>
      </button>
    </nav>

    <div class="zuno-rail-footer">
      <div v-if="user" ref="avatarWrapRef" class="zuno-avatar-wrap">
        <button
          type="button"
          class="zuno-avatar-btn"
          :class="{ active: activeTab === 'profile' || menuOpen }"
          :title="`${user.display_name} (@${user.username}) · ${connStatus}`"
          aria-haspopup="menu"
          :aria-expanded="menuOpen"
          @click="toggleMenu"
        >
          <img v-if="user.avatar_url" :src="user.avatar_url" alt="" />
          <AvatarInitial v-else :name="user.display_name || user.username" />
        </button>

        <span
          class="zuno-avatar-status"
          :class="`is-${connStatus}`"
          :title="connStatus"
          aria-hidden="true"
        />
      </div>

      <button
        v-else
        type="button"
        class="zuno-rail-btn is-login"
        title="ᠨᠡᠪᠲᠡᠷᠡᠬᠦ (Sign in with Amjil ID)"
        @click="emit('login')"
      >
        <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4" />
          <polyline points="10 17 15 12 10 7" />
          <line x1="15" y1="12" x2="3" y2="12" />
        </svg>
      </button>
    </div>
  </aside>

  <!-- Account popover menu (Xamt-style vertical-lr menu portaled to body) -->
  <Teleport to="body">
    <div
      v-if="menuOpen && user"
      ref="menuRef"
      class="zuno-profile-menu"
      :style="menuStyle"
      role="menu"
      aria-label="Account menu"
    >
      <div class="zuno-profile-menu__head">
        <span
          class="zuno-profile-menu__name"
          :class="isMongolian(user.display_name || user.username) ? 'mn-text' : 'is-sideways'"
        >
          {{ user.display_name || user.username }}
        </span>
        <span
          class="zuno-post-handle"
          :class="{ 'mn-text is-mn-handle': isMongolian(user.username) }"
        >
          @{{ user.username }}
        </span>
        <span class="zuno-profile-menu__conn">
          <span class="zuno-profile-menu__conn-dot" :class="`is-${connStatus}`" />
          <span class="mn-text">{{ connLabel }}</span>
        </span>
      </div>

      <div class="zuno-profile-menu__items">
        <button
          type="button"
          role="menuitem"
          class="zuno-profile-menu__item"
          @click="handleMenuAction('profile')"
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
            <circle cx="12" cy="7" r="4" />
          </svg>
          <span class="mn-text">ᠮᠢᠨᠦ ᠨᠢᠭᠤᠷ</span>
        </button>

        <button
          type="button"
          role="menuitem"
          class="zuno-profile-menu__item"
          @click="handleMenuAction('blocks')"
        >
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="10" />
            <line x1="4.93" y1="4.93" x2="19.07" y2="19.07" />
          </svg>
          <span class="mn-text">ᠬᠣᠷᠢᠭᠯᠠᠭᠰᠠᠨ</span>
        </button>

        <button
          type="button"
          role="menuitem"
          class="zuno-profile-menu__item is-danger"
          @click="handleMenuAction('logout')"
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
            <polyline points="16 17 21 12 16 7" />
            <line x1="21" y1="12" x2="9" y2="12" />
          </svg>
          <span class="mn-text">ᠭᠠᠷᠬᠤ</span>
        </button>
      </div>
    </div>
  </Teleport>
</template>
