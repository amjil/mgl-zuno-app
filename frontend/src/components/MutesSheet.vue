<script setup lang="ts">
import type { MutedUser } from '../api/zuno';
import AvatarInitial from './AvatarInitial.vue';

defineProps<{
  items: MutedUser[];
  loading: boolean;
  busyId: string;
}>();

const emit = defineEmits<{
  close: [];
  unmute: [user: MutedUser];
}>();

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="emit('close')">
    <section class="zuno-sheet-panel" role="dialog" aria-modal="true">
      <header class="zuno-sheet-title-col">
        <h3 class="zuno-sheet-title mn-text">ᠳᠠᠭᠤ ᠶᠢ ᠨᠢ ᠬᠠᠭᠠᠭᠰᠠᠨ</h3>
      </header>

      <div class="zuno-sheet-fields" data-mn-scroll-x>
        <div v-if="loading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
        <div v-else-if="items.length === 0" class="zuno-empty-card mn-text">
          ᠳᠠᠭᠤ ᠶᠢ ᠨᠢ ᠬᠠᠭᠠᠭᠰᠠᠨ ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ ᠦᠭᠡᠢ
        </div>

        <article v-for="u in items" :key="u.user_id" class="zuno-block-card">
          <div class="zuno-post-avatar">
            <img v-if="u.avatar_url" :src="u.avatar_url" alt="" />
            <AvatarInitial v-else :name="u.display_name || u.username" />
          </div>
          <span
            class="zuno-post-author"
            :class="isMongolian(u.display_name || u.username) ? 'mn-text' : 'is-sideways'"
          >
            {{ u.display_name || u.username }}
          </span>
          <span
            class="zuno-post-handle"
            :class="{ 'mn-text is-mn-handle': isMongolian(u.username) }"
          >
            @{{ u.username }}
          </span>

          <button
            type="button"
            class="zuno-vbtn mn-text zuno-unblock-btn"
            :disabled="busyId === u.user_id"
            @click="emit('unmute', u)"
          >
            ᠨᠡᠭᠡᠭᠡᠬᠦ
          </button>
        </article>
      </div>

      <div class="zuno-sheet-actions">
        <button type="button" class="zuno-sheet-btn mn-text" @click="emit('close')">
          ᠬᠠᠭᠠᠬᠤ
        </button>
      </div>
    </section>
  </div>
</template>
