<script setup lang="ts">
import { computed } from 'vue';

const props = defineProps<{
  name?: string;
  fallback?: string;
}>();

const initial = computed(() => {
  const s = (props.name || '').trim();
  if (!s) return props.fallback || 'Z';
  const chars = Array.from(s);
  const first = chars[0];
  if (!first) return props.fallback || 'Z';
  const cp = first.codePointAt(0) ?? 0;
  if (cp >= 0x1800 && cp <= 0x18af) {
    const next = chars[1]?.codePointAt(0) ?? 0;
    // Keep FVS1-4 after the first letter so the glyph does not fall back
    if ((next >= 0x180b && next <= 0x180d) || next === 0x180f) {
      return first + chars[1];
    }
    return first;
  }
  return first.toUpperCase();
});

const isMongolian = computed(() => /[\u1800-\u18AF]/.test(initial.value));
</script>

<template>
  <span :class="{ 'zuno-avatar-mn': isMongolian }">{{ initial }}</span>
</template>
