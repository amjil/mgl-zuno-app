<script setup lang="ts">
import { computed } from 'vue';
import type { UserProfile } from '../api/zuno';

export type NavTab =
  | 'explore'
  | 'following'
  | 'search'
  | 'hashtag'
  | 'profile'
  | 'post'
  | 'messages';

const props = defineProps<{
  activeTab: NavTab;
  user: UserProfile | null;
  unreadCount?: number;
}>();

const emit = defineEmits<{
  navigate: [tab: 'explore' | 'following' | 'search' | 'profile' | 'messages'];
  compose: [];
  openNotifications: [];
  openBlocks: [];
  login: [];
  logout: [];
}>();

const userInitial = computed(() => {
  const s = (props.user?.display_name || props.user?.username || 'Z').trim();
  return Array.from(s)[0]?.toUpperCase() || 'Z';
});

const unreadLabel = computed(() => {
  const n = props.unreadCount ?? 0;
  if (n <= 0) return '';
  return n > 99 ? '99+' : String(n);
});
</script>

<template>
  <aside class="zuno-nav-rail" aria-label="Primary navigation">
    <button
      type="button"
      class="zuno-brand-btn"
      title="Zuno — ᠵᠦᠨᠣ"
      @click="emit('navigate', user ? 'following' : 'explore')"
    >
      <span class="mn-text">ᠵ</span>
    </button>

    <nav class="zuno-nav-items">
      <button
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'following' }"
        title="ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠭ᠎ᠠ (Following)"
        @click="user ? emit('navigate', 'following') : emit('login')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 9l9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
          <polyline points="9 22 9 12 15 12 15 22" />
        </svg>
      </button>

      <button
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'explore' }"
        title="ᠨᠡᠭᠡᠭᠡᠬᠦ (Explore)"
        @click="emit('navigate', 'explore')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="12" r="10" />
          <polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76" />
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
      </button>

      <button
        type="button"
        class="zuno-rail-btn"
        :class="{ active: activeTab === 'profile' }"
        title="ᠮᠢᠨᠦ ᠨᠢᠭᠤᠷ (Profile)"
        @click="user ? emit('navigate', 'profile') : emit('login')"
      >
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
          <circle cx="12" cy="7" r="4" />
        </svg>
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
      <template v-if="user">
        <button
          type="button"
          class="zuno-avatar-btn"
          :title="`${user.display_name} (@${user.username})`"
          @click="emit('navigate', 'profile')"
        >
          <img v-if="user.avatar_url" :src="user.avatar_url" alt="" />
          <span v-else>{{ userInitial }}</span>
        </button>

        <button
          type="button"
          class="zuno-rail-btn is-subtle"
          title="ᠬᠣᠷᠢᠭᠯᠠᠭᠰᠠᠨ (Blocked Users)"
          @click="emit('openBlocks')"
        >
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="10" />
            <line x1="4.93" y1="4.93" x2="19.07" y2="19.07" />
          </svg>
        </button>

        <button
          type="button"
          class="zuno-rail-btn is-subtle danger"
          title="ᠭᠠᠷᠬᠤ (Logout)"
          @click="emit('logout')"
        >
          <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
            <polyline points="16 17 21 12 16 7" />
            <line x1="21" y1="12" x2="9" y2="12" />
          </svg>
        </button>
      </template>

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
</template>
