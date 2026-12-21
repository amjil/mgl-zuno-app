<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue';
import type { PostItem, PostVisibility } from '../api/zuno';
import { uploadZunoImage } from '../api/storage';
import VerticalTextInput from './VerticalTextInput.vue';

interface PendingImage {
  id: string;
  file: File;
  previewUrl: string;
  uploadedFileId?: string;
  uploadedPrivate?: boolean;
}

const props = defineProps<{
  replyTo?: PostItem | null;
  quotePost?: PostItem | null;
  getOptionalToken: () => Promise<string | null>;
  submitPost: (payload: {
    content: string;
    visibility: PostVisibility;
    media: Array<{ file_id: string }>;
    replyToPostId?: string;
    quotePostId?: string;
    idempotencyKey: string;
  }) => Promise<void>;
}>();

const emit = defineEmits<{
  close: [];
}>();

const content = ref('');
const visibility = ref<PostVisibility>('public');
const images = ref<PendingImage[]>([]);
const fileInputRef = ref<HTMLInputElement | null>(null);
const inputRef = ref<InstanceType<typeof VerticalTextInput> | null>(null);
const busy = ref(false);
const error = ref('');

let draftIdempotencyKey = makeId();

function makeId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

const charCount = computed(() => Array.from(content.value.trim()).length);
const canSubmit = computed(
  () =>
    !busy.value &&
    charCount.value <= 5000 &&
    (charCount.value > 0 || images.value.length > 0 || Boolean(props.quotePost)),
);

function onFilesPicked(e: Event): void {
  const input = e.target as HTMLInputElement;
  if (!input.files) return;
  const remain = Math.max(0, 4 - images.value.length);
  const picked = Array.from(input.files)
    .filter((f) => ['image/jpeg', 'image/png', 'image/webp'].includes(f.type))
    .slice(0, remain)
    .map((file) => ({
      id: makeId(),
      file,
      previewUrl: URL.createObjectURL(file),
    }));
  images.value = [...images.value, ...picked];
  input.value = '';
}

function removeImage(id: string): void {
  const target = images.value.find((i) => i.id === id);
  if (target) URL.revokeObjectURL(target.previewUrl);
  images.value = images.value.filter((i) => i.id !== id);
}

async function handleSubmit(): Promise<void> {
  if (!canSubmit.value) return;
  inputRef.value?.hideKeyboard();
  busy.value = true;
  error.value = '';

  try {
    const isPrivate = visibility.value === 'followers';
    const uploaded: Array<{ file_id: string }> = [];
    for (const img of images.value) {
      if (!img.uploadedFileId || img.uploadedPrivate !== isPrivate) {
        const res = await uploadZunoImage(img.file, props.getOptionalToken, isPrivate);
        img.uploadedFileId = res.file_id;
        img.uploadedPrivate = isPrivate;
      }
      uploaded.push({ file_id: img.uploadedFileId });
    }

    await props.submitPost({
      content: content.value.trim(),
      visibility: visibility.value,
      media: uploaded,
      replyToPostId: props.replyTo?.post_id,
      quotePostId: props.quotePost?.post_id,
      idempotencyKey: draftIdempotencyKey,
    });
    draftIdempotencyKey = makeId();
    emit('close');
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    busy.value = false;
  }
}

onBeforeUnmount(() => {
  for (const img of images.value) URL.revokeObjectURL(img.previewUrl);
});
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="!busy && emit('close')">
    <section class="zuno-sheet-panel" role="dialog" aria-modal="true">
      <header class="zuno-sheet-title-col">
        <h3 class="zuno-sheet-title mn-text">
          {{ replyTo ? 'ᠬᠠᠷᠢᠭᠤᠯᠬᠤ' : quotePost ? 'ᠡᠰᠢᠯᠡᠵᠦ ᠳᠠᠮᠵᠢᠭᠤᠯᠬᠤ' : 'ᠰᠢᠨ᠎ᠡ ᠨᠡᠢᠲᠡᠯᠡᠯ' }}
        </h3>
        <span class="zuno-char-counter" :class="{ 'is-over': charCount > 5000 }">
          {{ charCount }} / 5000
        </span>
      </header>

      <div class="zuno-sheet-fields" data-mn-scroll-x>
        <!-- Reply / quote parent preview column -->
        <div v-if="replyTo || quotePost" class="zuno-reply-context">
          <span class="zuno-reply-context__author mn-text">
            {{ replyTo ? '↳' : '❝' }}
            {{ (replyTo || quotePost)!.author.display_name || (replyTo || quotePost)!.author.username }}
          </span>
          <p class="zuno-reply-context__text mn-text">{{ (replyTo || quotePost)!.content }}</p>
        </div>

        <div class="zuno-vform-col">
          <VerticalTextInput
            ref="inputRef"
            v-model="content"
            :disabled="busy"
            :multiline="true"
            :wide="true"
            :autofocus="true"
            :placeholder="replyTo ? 'ᠬᠠᠷᠢᠭᠤ ᠪᠢᠴᠢᠬᠦ…' : quotePost ? 'ᠡᠰᠢᠯᠡᠯ ᠪᠢᠴᠢᠬᠦ…' : 'ᠶᠠᠭᠤ ᠪᠣᠳᠣᠵᠤ ᠪᠠᠢᠨ᠎ᠠ ᠪᠤᠢ…'"
            @submit="handleSubmit"
          />
        </div>

        <!-- Pending images rail (up to 4) -->
        <div v-if="images.length > 0" class="zuno-compose-media">
          <div v-for="img in images" :key="img.id" class="zuno-compose-thumb">
            <img :src="img.previewUrl" alt="" />
            <button
              type="button"
              class="zuno-compose-thumb__del"
              title="Remove"
              @click="removeImage(img.id)"
            >
              ×
            </button>
          </div>
        </div>

        <p v-if="error" class="zuno-sheet-error" role="alert">{{ error }}</p>
      </div>

      <div class="zuno-sheet-actions">
        <input
          ref="fileInputRef"
          type="file"
          accept="image/jpeg,image/png,image/webp"
          multiple
          hidden
          @change="onFilesPicked"
        />

        <button
          type="button"
          class="zuno-sheet-btn primary mn-text"
          :disabled="!canSubmit"
          @click="handleSubmit"
        >
          {{ busy ? '…' : replyTo ? 'ᠬᠠᠷᠢᠭᠤᠯᠬᠤ' : quotePost ? 'ᠡᠰᠢᠯᠡᠵᠦ ᠳᠠᠮᠵᠢᠭᠤᠯᠬᠤ' : 'ᠨᠡᠢᠲᠡᠯᠡᠬᠦ' }}
        </button>

        <button
          type="button"
          class="zuno-sheet-btn mn-text"
          :disabled="busy || images.length >= 4"
          @click="fileInputRef?.click()"
        >
          ᠵᠢᠷᠤᠭ ({{ images.length }}/4)
        </button>

        <button
          type="button"
          class="zuno-sheet-btn mn-text"
          :class="{ 'is-active-opt': visibility === 'followers' }"
          :disabled="busy"
          @click="visibility = visibility === 'public' ? 'followers' : 'public'"
        >
          {{ visibility === 'public' ? 'ᠨᠡᠢᠲᠡ\u202Fᠳᠦ' : 'ᠳᠠᠭᠠᠭᠴᠢ\u202Fᠳᠤ' }}
        </button>

        <button
          type="button"
          class="zuno-sheet-btn mn-text"
          :disabled="busy"
          @click="emit('close')"
        >
          ᠪᠣᠯᠢᠬᠤ
        </button>
      </div>
    </section>
  </div>
</template>
