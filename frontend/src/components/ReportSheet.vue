<script setup lang="ts">
import { ref } from 'vue';
import type { ReportReason, ReportTargetType } from '../api/zuno';
import VerticalTextInput from './VerticalTextInput.vue';

const REASONS: Array<{ value: ReportReason; label: string }> = [
  { value: 'spam', label: 'ᠬᠣᠭ ᠮᠡᠳᠡᠭᠡ' },
  { value: 'harassment', label: 'ᠳᠠᠷᠠᠮᠲᠠᠯᠠᠯ' },
  { value: 'misinformation', label: 'ᠬᠤᠳᠠᠯ ᠮᠡᠳᠡᠭᠡ' },
  { value: 'illegal', label: 'ᠵᠥᠷᠢᠴᠡᠯᠲᠡᠢ ᠠᠭᠤᠯᠭ᠎ᠠ' },
  { value: 'other', label: 'ᠪᠤᠰᠤᠳ' },
];

const props = defineProps<{
  targetType: ReportTargetType;
  targetId: string;
  targetLabel: string;
  submitReport: (payload: {
    target_type: ReportTargetType;
    target_id: string;
    reason: ReportReason;
    description: string;
  }) => Promise<void>;
}>();

const emit = defineEmits<{
  close: [];
}>();

const reason = ref<ReportReason>('spam');
const description = ref('');
const descInputRef = ref<InstanceType<typeof VerticalTextInput> | null>(null);
const busy = ref(false);
const error = ref('');

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

async function handleSubmit(): Promise<void> {
  if (busy.value) return;
  await descInputRef.value?.commitPending();
  descInputRef.value?.hideKeyboard();

  busy.value = true;
  error.value = '';
  try {
    await props.submitReport({
      target_type: props.targetType,
      target_id: props.targetId,
      reason: reason.value,
      description: description.value.trim(),
    });
    emit('close');
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="!busy && emit('close')">
    <section class="zuno-sheet-panel" role="dialog" aria-modal="true">
      <header class="zuno-sheet-title-col">
        <h3 class="zuno-sheet-title mn-text">ᠮᠡᠳᠡᠭᠳᠡᠬᠦ (Report)</h3>
      </header>

      <div class="zuno-sheet-fields" data-mn-scroll-x>
        <div class="zuno-reply-context">
          <span
            class="zuno-reply-context__author"
            :class="isMongolian(targetLabel) ? 'mn-text' : 'is-sideways'"
          >
            {{ targetLabel }}
          </span>
        </div>

        <div class="zuno-vform-col">
          <span class="zuno-vform-label mn-text">ᠰᠢᠯᠲᠠᠭᠠᠨ</span>
          <div class="zuno-reason-list">
            <button
              v-for="r in REASONS"
              :key="r.value"
              type="button"
              class="zuno-reason-chip mn-text"
              :class="{ active: reason === r.value }"
              @click="reason = r.value"
            >
              {{ r.label }}
            </button>
          </div>
        </div>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠲᠠᠢᠯᠪᠤᠷᠢ</label>
          <VerticalTextInput
            ref="descInputRef"
            v-model="description"
            :disabled="busy"
            :multiline="true"
            placeholder="ᠨᠡᠮᠡᠯᠲᠡ ᠲᠠᠢᠯᠪᠤᠷᠢ…"
          />
        </div>

        <p v-if="error" class="zuno-sheet-error" role="alert">{{ error }}</p>
      </div>

      <div class="zuno-sheet-actions">
        <button
          type="button"
          class="zuno-sheet-btn danger-solid mn-text"
          :disabled="busy"
          @mousedown.prevent
          @click="handleSubmit"
        >
          {{ busy ? '…' : 'ᠢᠯᠡᠭᠡᠬᠦ' }}
        </button>
        <button type="button" class="zuno-sheet-btn mn-text" :disabled="busy" @click="emit('close')">
          ᠪᠣᠯᠢᠬᠤ
        </button>
      </div>
    </section>
  </div>
</template>
