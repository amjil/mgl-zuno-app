<script setup lang="ts">
import { computed } from 'vue';
import { formatVoiceDuration, type VoiceGestureMode } from '@mgl-messaging';

const props = defineProps<{
  mode: VoiceGestureMode;
  elapsedMs: number;
  maxDurationMs: number;
  remainingSec: number;
  isNearLimit: boolean;
  bars: number[];
  previewPlaying: boolean;
  cancelProgress: number;
  lockProgress: number;
  sending: boolean;
  hint: string;
}>();

const emit = defineEmits<{
  cancel: [];
  stopToPreview: [];
  togglePreview: [];
  send: [];
}>();

const isInteractive = computed(() => props.mode === 'locked' || props.mode === 'preview');
const isRecording = computed(
  () => props.mode === 'holding' || props.mode === 'cancelling' || props.mode === 'locked',
);

const statusText = computed(() => {
  if (props.mode === 'cancelling') return 'ᠲᠠᠯᠪᠢᠵᠤ ᠪᠣᠯᠢᠬᠤ';
  if (props.mode === 'preview') return 'ᠰᠣᠨᠣᠰᠴᠤ ᠢᠯᠡᠭᠡᠬᠦ';
  return 'ᠳᠠᠭᠤ ᠪᠢᠴᠢᠵᠦ ᠪᠠᠢᠨ᠎ᠠ';
});
</script>

<template>
  <Teleport to="body">
    <div v-if="hint && mode === 'idle'" class="mgl-voice-hint-toast mn-text" role="status">
      {{ hint }}
    </div>

    <div
      v-if="mode !== 'idle'"
      class="mgl-voice-hud-backdrop"
      :class="{ 'is-interactive': isInteractive }"
    >
      <div
        class="mgl-voice-hud-card"
        :class="{
          'is-cancelling': mode === 'cancelling',
          'is-warning': isNearLimit && mode !== 'cancelling',
        }"
        role="dialog"
        aria-label="Voice recording"
      >
        <!-- Column 1: Recording indicator, timer & Mongolian status -->
        <div class="mgl-voice-hud-status-col">
          <span v-if="isRecording" class="mgl-voice-rec-dot" aria-hidden="true" />
          <span class="mgl-voice-hud-timer">
            {{ formatVoiceDuration(elapsedMs) }}
            <small>/ {{ formatVoiceDuration(maxDurationMs) }}</small>
          </span>
          <span v-if="isNearLimit && isRecording" class="mgl-voice-hud-countdown">
            -{{ remainingSec }}s
          </span>
          <span class="mgl-voice-hud-label mn-text">{{ statusText }}</span>
        </div>

        <!-- Column 2: Sleek vertical waveform (thin 3px bars, width = amplitude) -->
        <div class="mgl-voice-hud-wave" aria-hidden="true">
          <span
            v-for="(amp, idx) in bars"
            :key="idx"
            class="mgl-voice-hud-bar"
            :class="{ 'is-live': isRecording || previewPlaying }"
            :style="{ width: `${Math.round(22 + amp * 78)}%` }"
          />
        </div>

        <!-- Column 3A: Holding gesture guides (slide up cancel / slide left lock) -->
        <div v-if="mode === 'holding' || mode === 'cancelling'" class="mgl-voice-hud-guides">
          <div
            class="mgl-voice-guide-pill"
            :class="{ 'is-cancel-hot': mode === 'cancelling' || cancelProgress > 0.75 }"
          >
            <span class="mgl-voice-guide-ico" aria-hidden="true">↑</span>
            <span class="mn-text">
              {{ mode === 'cancelling' ? 'ᠲᠠᠯᠪᠢᠵᠤ ᠪᠣᠯᠢᠬᠤ' : 'ᠪᠣᠯᠢᠬᠤ' }}
            </span>
          </div>

          <div
            class="mgl-voice-guide-pill"
            :class="{ 'is-lock-hot': lockProgress > 0.65 }"
          >
            <span class="mgl-voice-guide-ico" aria-hidden="true">←</span>
            <span class="mn-text">ᠲᠦᠭᠵᠢᠬᠦ</span>
          </div>
        </div>

        <!-- Column 3B: Hands-free Locked / Preview vertical action buttons -->
        <div v-else class="mgl-voice-hud-actions">
          <button
            type="button"
            class="mgl-voice-hud-btn is-danger"
            :disabled="sending"
            @click="emit('cancel')"
          >
            <span class="mgl-voice-guide-ico" aria-hidden="true">×</span>
            <span class="mn-text">ᠪᠣᠯᠢᠬᠤ</span>
          </button>

          <button
            v-if="mode === 'locked'"
            type="button"
            class="mgl-voice-hud-btn"
            :disabled="sending"
            @click="emit('stopToPreview')"
          >
            <span class="mgl-voice-guide-ico" aria-hidden="true">■</span>
            <span class="mn-text">ᠰᠣᠨᠣᠰᠬᠤ</span>
          </button>

          <button
            v-else
            type="button"
            class="mgl-voice-hud-btn"
            :disabled="sending"
            @click="emit('togglePreview')"
          >
            <span class="mgl-voice-guide-ico" aria-hidden="true">{{ previewPlaying ? '⏸' : '▶' }}</span>
            <span class="mn-text">{{ previewPlaying ? 'ᠵᠣᠭᠰᠣᠭᠠᠬᠤ' : 'ᠰᠣᠨᠣᠰᠬᠤ' }}</span>
          </button>

          <button
            type="button"
            class="mgl-voice-hud-btn is-primary"
            :disabled="sending"
            @click="emit('send')"
          >
            <span class="mgl-voice-guide-ico" aria-hidden="true">➤</span>
            <span class="mn-text">{{ sending ? '…' : 'ᠢᠯᠡᠭᠡᠬᠦ' }}</span>
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
