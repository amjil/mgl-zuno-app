<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue';
import type { UpdateProfilePayload, UserProfile } from '../api/zuno';
import { uploadZunoImage } from '../api/storage';
import VerticalTextInput from './VerticalTextInput.vue';

const props = defineProps<{
  profile: UserProfile;
  getOptionalToken: () => Promise<string | null>;
  saveProfile: (payload: UpdateProfilePayload) => Promise<void>;
}>();

const emit = defineEmits<{
  close: [];
}>();

const displayName = ref(props.profile.display_name || '');
const username = ref(props.profile.username || '');
const bio = ref(props.profile.bio || '');
const location = ref(props.profile.location || '');
const website = ref(props.profile.website || '');
const isPrivate = ref(Boolean(props.profile.is_private));

const avatarFile = ref<File | null>(null);
const avatarPreview = ref(props.profile.avatar_url || '');
const fileInputRef = ref<HTMLInputElement | null>(null);
const coverFile = ref<File | null>(null);
const coverPreview = ref(props.profile.cover_url || '');
const clearCover = ref(false);
const coverInputRef = ref<HTMLInputElement | null>(null);
const busy = ref(false);
const error = ref('');

function onPickAvatar(e: Event): void {
  const input = e.target as HTMLInputElement;
  const f = input.files?.[0];
  if (!f) return;
  if (avatarFile.value && avatarPreview.value.startsWith('blob:')) {
    URL.revokeObjectURL(avatarPreview.value);
  }
  avatarFile.value = f;
  avatarPreview.value = URL.createObjectURL(f);
  input.value = '';
}

function onPickCover(e: Event): void {
  const input = e.target as HTMLInputElement;
  const f = input.files?.[0];
  if (!f) return;
  if (coverFile.value && coverPreview.value.startsWith('blob:')) {
    URL.revokeObjectURL(coverPreview.value);
  }
  coverFile.value = f;
  coverPreview.value = URL.createObjectURL(f);
  clearCover.value = false;
  input.value = '';
}

function removeCover(): void {
  if (coverPreview.value.startsWith('blob:')) URL.revokeObjectURL(coverPreview.value);
  coverFile.value = null;
  coverPreview.value = '';
  clearCover.value = true;
}

async function handleSave(): Promise<void> {
  if (busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    let avatarFileId: string | undefined;
    if (avatarFile.value) {
      const uploaded = await uploadZunoImage(avatarFile.value, props.getOptionalToken, false);
      avatarFileId = uploaded.file_id;
    }

    let coverFileId: string | undefined;
    if (coverFile.value) {
      const uploaded = await uploadZunoImage(coverFile.value, props.getOptionalToken, false);
      coverFileId = uploaded.file_id;
    }

    await props.saveProfile({
      display_name: displayName.value.trim(),
      username: username.value.trim(),
      bio: bio.value.trim(),
      location: location.value.trim(),
      website: website.value.trim(),
      is_private: isPrivate.value,
      ...(avatarFileId ? { avatar_file_id: avatarFileId } : {}),
      ...(coverFileId ? { cover_file_id: coverFileId } : clearCover.value ? { clear_cover: true } : {}),
    });
    emit('close');
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    busy.value = false;
  }
}

onBeforeUnmount(() => {
  if (avatarPreview.value.startsWith('blob:')) URL.revokeObjectURL(avatarPreview.value);
  if (coverPreview.value.startsWith('blob:')) URL.revokeObjectURL(coverPreview.value);
});
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="!busy && emit('close')">
    <section class="zuno-sheet-panel" role="dialog" aria-modal="true">
      <header class="zuno-sheet-title-col">
        <h3 class="zuno-sheet-title mn-text">ᠮᠡᠳᠡᠭᠡᠯᠡᠯ ᠵᠠᠰᠠᠬᠤ</h3>
      </header>

      <div class="zuno-sheet-fields" data-mn-scroll-x>
        <div class="zuno-vform-col zuno-avatar-edit-col">
          <input
            ref="fileInputRef"
            type="file"
            accept="image/jpeg,image/png,image/webp"
            hidden
            @change="onPickAvatar"
          />
          <button
            type="button"
            class="zuno-profile-avatar is-editable"
            title="Upload avatar"
            @click="fileInputRef?.click()"
          >
            <img v-if="avatarPreview" :src="avatarPreview" alt="" />
            <span v-else>{{ Array.from((displayName || username || 'Z').trim())[0]?.toUpperCase() || 'Z' }}</span>
          </button>
          <span class="zuno-vform-label mn-text">ᠵᠢᠷᠤᠭ ᠰᠣᠯᠢᠬᠤ</span>
        </div>

        <div class="zuno-vform-col zuno-avatar-edit-col">
          <input ref="coverInputRef" type="file" accept="image/jpeg,image/png,image/webp" hidden @change="onPickCover" />
          <button type="button" class="zuno-cover-edit-btn" @click="coverInputRef?.click()">
            <img v-if="coverPreview" :src="coverPreview" alt="" />
            <span v-else class="mn-text">ᠪᠦᠷᠬᠦᠪᠴᠢ</span>
          </button>
          <button v-if="coverPreview" type="button" class="zuno-icon-btn bordered" @click="removeCover">×</button>
        </div>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠨᠡᠷ᠎ᠡ</label>
          <VerticalTextInput v-model="displayName" :disabled="busy" placeholder="ᠨᠡᠷ᠎ᠡ…" />
        </div>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ&#x202F;ᠶᠢᠨ ᠨᠡᠷ᠎ᠡ</label>
          <VerticalTextInput v-model="username" :disabled="busy" :ascii-only="true" placeholder="username" />
        </div>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠲᠠᠨᠢᠯᠴᠠᠭᠤᠯᠭ᠎ᠠ</label>
          <VerticalTextInput v-model="bio" :disabled="busy" :multiline="true" placeholder="ᠲᠠᠨᠢᠯᠴᠠᠭᠤᠯᠭ᠎ᠠ…" />
        </div>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠪᠠᠢᠷᠢᠯᠠᠯ</label>
          <VerticalTextInput v-model="location" :disabled="busy" placeholder="ᠬᠣᠲᠠ…" />
        </div>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠸᠧᠪ</label>
          <VerticalTextInput v-model="website" :disabled="busy" :ascii-only="true" placeholder="https://..." />
        </div>

        <div class="zuno-vform-col">
          <span class="zuno-vform-label mn-text">ᠨᠢᠭᠤᠴᠠ ᠪᠦᠷᠢᠳᠬᠡᠯ</span>
          <button
            type="button"
            class="zuno-vbtn mn-text"
            :class="{ primary: isPrivate }"
            @click="isPrivate = !isPrivate"
          >
            {{ isPrivate ? 'ᠨᠢᠭᠤᠴᠠ' : 'ᠨᠡᠢᠲᠡ&#x202F;ᠳᠦ' }}
          </button>
        </div>

        <p v-if="error" class="zuno-sheet-error" role="alert">{{ error }}</p>
      </div>

      <div class="zuno-sheet-actions">
        <button
          type="button"
          class="zuno-sheet-btn primary mn-text"
          :disabled="busy || !displayName.trim() || !username.trim()"
          @click="handleSave"
        >
          {{ busy ? '…' : 'ᠬᠠᠳᠠᠭᠠᠯᠠᠬᠤ' }}
        </button>
        <button type="button" class="zuno-sheet-btn mn-text" :disabled="busy" @click="emit('close')">
          ᠪᠣᠯᠢᠬᠤ
        </button>
      </div>
    </section>
  </div>
</template>
