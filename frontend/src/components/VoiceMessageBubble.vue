<script setup lang="ts">
import { useVoicePlayer } from '@mgl-messaging';

const props = defineProps<{
  messageId: string;
  attachmentId?: string;
  durationMs: number;
  waveform?: unknown;
  isMine: boolean;
  sending?: boolean;
  resolveUrl: (msgId: string, attId: string, forceRefresh?: boolean) => Promise<string>;
}>();

const player = useVoicePlayer({
  messageId: () => props.messageId,
  attachmentId: () => props.attachmentId,
  durationMs: () => props.durationMs,
  waveform: () => props.waveform,
  sending: () => Boolean(props.sending),
  resolveUrl: (msgId, attId, forceRefresh) => props.resolveUrl(msgId, attId, forceRefresh),
});
</script>

<template>
  <div
    class="mgl-voice-bubble"
    :class="{ 'is-mine': isMine, 'is-playing': player.playing.value }"
    @click.stop
  >
    <button
      type="button"
      class="mgl-voice-play"
      :disabled="sending || !attachmentId"
      :aria-label="player.playing.value ? 'Pause voice message' : 'Play voice message'"
      @click="player.togglePlay"
    >
      <span v-if="player.loading.value || sending" class="mgl-voice-spinner" aria-hidden="true" />
      <svg v-else-if="player.playing.value" width="14" height="14" viewBox="0 0 24 24" fill="currentColor">
        <rect x="6" y="4" width="4" height="16" rx="1" />
        <rect x="14" y="4" width="4" height="16" rx="1" />
      </svg>
      <svg v-else width="14" height="14" viewBox="0 0 24 24" fill="currentColor">
        <polygon points="6 4 20 12 6 20 6 4" />
      </svg>
    </button>

    <div
      class="mgl-voice-wave"
      role="slider"
      tabindex="0"
      aria-label="Voice progress"
      aria-orientation="vertical"
      :aria-valuemin="0"
      :aria-valuemax="Math.round(player.totalSec.value)"
      :aria-valuenow="Math.round(player.currentSec.value)"
      @pointerdown="player.onSeekPointerDown"
      @pointermove="player.onSeekPointerMove"
      @pointerup="player.onSeekPointerUp"
      @pointercancel="player.onSeekPointerUp"
      @keydown="player.onSeekKeyDown"
    >
      <span
        v-for="(amp, idx) in player.bars.value"
        :key="idx"
        class="mgl-voice-bar"
        :class="{
          'is-active':
            idx / player.bars.value.length <= player.progress.value &&
            (player.playing.value || player.currentSec.value > 0),
        }"
        :style="{ width: `${Math.round(28 + amp * 72)}%` }"
      />
    </div>

    <div class="mgl-voice-meta">
      <span class="mgl-voice-time">{{ player.loadError.value ? '!' : player.timeLabel.value }}</span>
      <button
        v-if="player.playing.value || player.currentSec.value > 0"
        type="button"
        class="mgl-voice-speed"
        title="Playback speed"
        @click="player.cycleSpeed"
      >
        {{ player.playbackRate.value }}x
      </button>
    </div>
  </div>
</template>
