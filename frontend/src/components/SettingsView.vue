<script setup lang="ts">
import type { UserProfile } from '../api/zuno';

defineProps<{
  user: UserProfile;
  theme: 'light' | 'dark';
  canInstall: boolean;
  isStandalone: boolean;
  isIosSafari: boolean;
}>();

const emit = defineEmits<{
  toggleTheme: [];
  installApp: [];
  editProfile: [];
  openBlocks: [];
  openMutes: [];
  openBookmarks: [];
  openAdmin: [];
  logout: [];
}>();
</script>

<template>
  <section class="zuno-settings-card">
    <h3 class="zuno-trending-title mn-text">ᠥᠩᠭᠡ&#x202F;ᠶᠢᠨ ᠲᠣᠬᠢᠷᠠᠭᠤᠯᠭ᠎ᠠ</h3>
    <button type="button" class="zuno-vbtn primary mn-text" @click="emit('toggleTheme')">
      {{ theme === 'dark' ? 'ᠭᠡᠷᠡᠯᠲᠦ ᠭᠣᠷᠢᠮ' : 'ᠬᠠᠷᠠᠩᠭᠤᠢ ᠭᠣᠷᠢᠮ' }}
    </button>
  </section>

  <section v-if="!isStandalone && (canInstall || isIosSafari)" class="zuno-settings-card">
    <h3 class="zuno-trending-title mn-text">PWA ᠰᠠᠭᠤᠯᠭᠠᠬᠤ</h3>
    <button
      v-if="canInstall"
      type="button"
      class="zuno-vbtn primary mn-text"
      @click="emit('installApp')"
    >
      ᠠᠫᠫ ᠰᠠᠭᠤᠯᠭᠠᠬᠤ
    </button>
    <p v-else class="zuno-report-desc mn-text">
      Safari · Share → Add to Home Screen
    </p>
  </section>

  <section class="zuno-settings-card">
    <h3 class="zuno-trending-title mn-text">ᠪᠦᠷᠢᠳᠬᠡᠯ</h3>
    <div class="zuno-settings-actions">
      <button type="button" class="zuno-vbtn mn-text" @click="emit('editProfile')">
        ᠮᠡᠳᠡᠭᠡᠯᠡᠯ ᠵᠠᠰᠠᠬᠤ
      </button>
      <button type="button" class="zuno-vbtn mn-text" @click="emit('openBookmarks')">
        ᠬᠠᠳᠠᠭᠠᠯᠠᠭᠰᠠᠨ
      </button>
      <button type="button" class="zuno-vbtn mn-text" @click="emit('openBlocks')">
        ᠬᠣᠷᠢᠭᠯᠠᠭᠰᠠᠨ
      </button>
      <button type="button" class="zuno-vbtn mn-text" @click="emit('openMutes')">
        ᠳᠠᠭᠤ&#x202F;ᠶᠢ ᠬᠠᠭᠠᠭᠰᠠᠨ
      </button>
      <button
        v-if="user.is_admin"
        type="button"
        class="zuno-vbtn primary mn-text"
        @click="emit('openAdmin')"
      >
        ᠬᠢᠨᠠᠯᠲᠠ&#x202F;ᠶᠢᠨ ᠰᠠᠮᠪᠠᠷ᠎ᠠ
      </button>
      <button type="button" class="zuno-vbtn danger mn-text" @click="emit('logout')">
        ᠭᠠᠷᠬᠤ
      </button>
    </div>
  </section>
</template>
