<script setup lang="ts">
import type { UserProfile } from '../api/zuno';

defineProps<{
  user: UserProfile;
  theme: 'light' | 'dark';
  canInstall: boolean;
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
  toggleTheme: [];
  installApp: [];
  togglePush: [];
  editProfile: [];
  openBlocks: [];
  openMutes: [];
  openBookmarks: [];
  openAdmin: [];
  logout: [];
}>();
</script>

<template>
  <!-- 1. Device Web Push Card -->
  <section class="zuno-pref-card zuno-settings-panel is-device-push">
    <div class="zuno-pref-card-head">
      <span class="zuno-pref-badge">WEB PUSH</span>
      <h3 class="zuno-pref-title mn-text">ᠲᠥᠬᠥᠭᠡᠷᠦᠮᠵᠢ&#x202F;ᠶᠢᠨ ᠲᠦᠯᠬᠢᠯᠲᠡ</h3>
    </div>

    <div class="zuno-pref-switches">
      <p v-if="isIosSafari && !isStandalone" class="zuno-pref-note">
        iOS: Share → Add to Home Screen
      </p>
      <p v-else-if="!pushSupported" class="zuno-pref-note">
        Web Push not supported
      </p>
      <p v-else-if="!pushServerEnabled" class="zuno-pref-note">
        mgl-push not configured
      </p>
      <button
        v-else
        type="button"
        role="switch"
        class="zuno-pref-row"
        :aria-checked="pushSubscribed"
        :disabled="pushBusy || pushPermission === 'denied'"
        @click="emit('togglePush')"
      >
        <span class="zuno-pref-row-label mn-text">
          {{ pushBusy ? '…' : pushSubscribed ? 'ᠨᠡᠭᠡᠭᠡᠯᠲᠡᠲᠡᠢ' : 'ᠬᠠᠭᠠᠯᠲᠠᠲᠠᠢ' }}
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
    </div>
  </section>

  <!-- 2. Appearance / Dark Mode Card -->
  <section class="zuno-pref-card zuno-settings-panel">
    <div class="zuno-pref-card-head">
      <span class="zuno-pref-badge">THEME</span>
      <h3 class="zuno-pref-title mn-text">ᠥᠩᠭᠡ&#x202F;ᠶᠢᠨ ᠲᠣᠬᠢᠷᠠᠭᠤᠯᠭ᠎ᠠ</h3>
    </div>

    <div class="zuno-pref-switches">
      <button
        type="button"
        role="switch"
        class="zuno-pref-row"
        :aria-checked="theme === 'dark'"
        @click="emit('toggleTheme')"
      >
        <span class="zuno-pref-row-label mn-text">ᠬᠠᠷᠠᠩᠭᠤᠢ ᠭᠣᠷᠢᠮ</span>
        <span class="zuno-switch" :class="{ 'is-on': theme === 'dark' }">
          <span class="zuno-switch-thumb" />
        </span>
      </button>
    </div>
  </section>

  <!-- 3. PWA Install Card -->
  <section
    v-if="!isStandalone && (canInstall || isIosSafari)"
    class="zuno-pref-card zuno-settings-panel"
  >
    <div class="zuno-pref-card-head">
      <span class="zuno-pref-badge">PWA</span>
      <h3 class="zuno-pref-title mn-text">PWA ᠰᠠᠭᠤᠯᠭᠠᠬᠤ</h3>
    </div>

    <div class="zuno-pref-switches">
      <button
        v-if="canInstall"
        type="button"
        class="zuno-vbtn primary mn-text zuno-pwa-install-btn"
        @click="emit('installApp')"
      >
        ᠠᠫᠫ ᠰᠠᠭᠤᠯᠭᠠᠬᠤ
      </button>
      <p v-else class="zuno-pref-note">
        Safari · Share → Add to Home Screen
      </p>
    </div>
  </section>

  <!-- 4. Account & Safety Card -->
  <section class="zuno-pref-card zuno-settings-panel">
    <div class="zuno-pref-card-head">
      <span class="zuno-pref-badge">ACCOUNT</span>
      <h3 class="zuno-pref-title mn-text">ᠪᠦᠷᠢᠳᠬᠡᠯ</h3>
      <span
        class="zuno-pref-code"
        :class="{ 'mn-text is-mn-handle': /[\u1800-\u18AF]/.test(user.username) }"
      >
        @{{ user.username }}
      </span>
    </div>

    <div class="zuno-settings-cols">
      <div class="zuno-settings-col">
        <button type="button" class="zuno-vbtn mn-text" @click="emit('editProfile')">
          ᠮᠡᠳᠡᠭᠡᠯᠡᠯ ᠵᠠᠰᠠᠬᠤ
        </button>
        <button type="button" class="zuno-vbtn mn-text" @click="emit('openBookmarks')">
          ᠬᠠᠳᠠᠭᠠᠯᠠᠭᠰᠠᠨ
        </button>
        <button
          v-if="user.is_admin"
          type="button"
          class="zuno-vbtn primary mn-text"
          @click="emit('openAdmin')"
        >
          ᠬᠢᠨᠠᠯᠲᠠ&#x202F;ᠶᠢᠨ ᠰᠠᠮᠪᠠᠷ᠎ᠠ
        </button>
      </div>

      <div class="zuno-settings-col">
        <button type="button" class="zuno-vbtn mn-text" @click="emit('openBlocks')">
          ᠬᠣᠷᠢᠭᠯᠠᠭᠰᠠᠨ
        </button>
        <button type="button" class="zuno-vbtn mn-text" @click="emit('openMutes')">
          ᠳᠠᠭᠤ&#x202F;ᠶᠢ ᠬᠠᠭᠠᠭᠰᠠᠨ
        </button>
        <button type="button" class="zuno-vbtn danger mn-text" @click="emit('logout')">
          ᠭᠠᠷᠬᠤ
        </button>
      </div>
    </div>
  </section>
</template>
