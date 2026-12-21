<script setup lang="ts">
defineProps<{
  visible: boolean;
  useBuiltinIme: boolean;
}>();

const emit = defineEmits<{
  toggleIme: [];
  close: [];
}>();
</script>

<template>
  <Teleport to="body">
    <div
      v-if="visible"
      class="zuno-ime-bar"
      role="toolbar"
      aria-label="Keyboard toolbar"
      @pointerdown.prevent
    >
      <button
        type="button"
        class="zuno-ime-bar__toggle"
        :class="{ 'is-active': useBuiltinIme }"
        :title="useBuiltinIme ? 'Switch to system keyboard' : 'Switch to built-in Mongolian IME'"
        @pointerdown.prevent
        @click="emit('toggleIme')"
      >
        {{ useBuiltinIme ? 'MN' : 'SYS' }}
      </button>

      <button
        type="button"
        class="zuno-ime-bar__close"
        aria-label="Hide keyboard"
        title="Hide keyboard"
        @pointerdown.prevent
        @click="emit('close')"
      >
        <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <polyline points="6 9 12 15 18 9" />
        </svg>
      </button>
    </div>
  </Teleport>
</template>
