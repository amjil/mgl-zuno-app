<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { MglIME } from 'mgl-web-ime';
import MobileImeBar from './MobileImeBar.vue';
import { IME_BASE } from '../config/endpoints';

const STORAGE_KEY = 'zuno_use_builtin_ime';
const IME_BAR_HEIGHT = 34;

interface ActiveImeEntry {
  id: number;
  teardown: () => void;
}

function detectTouchMobile(): boolean {
  if (typeof window === 'undefined') return false;
  const coarse = window.matchMedia?.('(pointer: coarse)').matches ?? false;
  const mobileUA = /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini|Mobile/i.test(
    navigator.userAgent,
  );
  return mobileUA || (coarse && window.innerWidth <= 900);
}

let nextInstanceId = 1;
let activeImeEntry: ActiveImeEntry | null = null;
const sharedUseBuiltinIme = ref(
  typeof localStorage !== 'undefined' ? localStorage.getItem(STORAGE_KEY) !== 'false' : true,
);

const props = defineProps<{
  modelValue: string;
  placeholder?: string;
  disabled?: boolean;
  multiline?: boolean;
  wide?: boolean;
  autofocus?: boolean;
  asciiOnly?: boolean;
}>();

const emit = defineEmits<{
  'update:modelValue': [value: string];
  submit: [];
}>();

const instanceId = nextInstanceId++;
const textareaRef = ref<HTMLTextAreaElement | null>(null);
const useBuiltinIme = sharedUseBuiltinIme;
const isMobileProfile = ref(detectTouchMobile());
const keyboardVisible = ref(false);
const isFocused = ref(false);

let ime: MglIME | null = null;
let overlayObserver: ResizeObserver | null = null;
let unsubMode: (() => void) | null = null;
let unsubCommit: (() => void) | null = null;
let unsubInput: (() => void) | null = null;
let unsubCompEnd: (() => void) | null = null;
let unsubState: (() => void) | null = null;
let shiftDownAt = 0;
let shiftChorded = false;

function dismissComposition(): void {
  const c = ime?.core;
  if (typeof c?.dismissComposition === 'function') {
    c.dismissComposition();
  } else {
    c?.cancelComposition?.();
  }
}

async function commitPending(): Promise<void> {
  if (!ime || props.asciiOnly) {
    emitSyncFromElement();
    return;
  }
  const st = ime.getState?.();
  if (st?.enabled && (st.composition || (st.candidates?.length ?? 0) > 0)) {
    try {
      await ime.core?.commitCurrent?.({ addSpaceAfter: false });
    } catch {
      // Fall through to sync current element value
    }
  }
  emitSyncFromElement();
}

function normalizeValue(raw: string): string {
  return props.multiline ? raw : raw.replace(/[\r\n]+/g, ' ');
}

function emitSyncFromElement(): void {
  const el = textareaRef.value;
  if (!el) return;
  const next = normalizeValue(el.value);
  if (!props.multiline && el.value !== next) {
    el.value = next;
  }
  if (next !== props.modelValue) {
    emit('update:modelValue', next);
  }
}

function clearRootKeyboardVars(): void {
  const root = document.documentElement;
  root.style.setProperty('--zuno-ime-kb-raw', '0px');
  root.style.setProperty('--zuno-kb-h', '0px');
  root.classList.remove('zuno-kb-open');
}

function isNativeMobileKeyboardOpen(): boolean {
  if (!isFocused.value || !isMobileProfile.value) return false;
  return Boolean(props.asciiOnly || !useBuiltinIme.value);
}

function syncKeyboardOffset(): void {
  const root = document.documentElement;
  const builtInVisible = Boolean(
    isFocused.value &&
      ime &&
      ime.profile === 'mobile' &&
      useBuiltinIme.value &&
      !props.asciiOnly &&
      ime.keyboardEl?.visible,
  );
  keyboardVisible.value = builtInVisible;

  if (builtInVisible && ime) {
    const kbH = ime.keyboardEl?.offsetHeight || 280;
    if (ime.candidatesEl) {
      const targetBottom = `${kbH + IME_BAR_HEIGHT + 6}px`;
      if (ime.candidatesEl.style.bottom !== targetBottom) {
        ime.candidatesEl.style.bottom = targetBottom;
      }
      ime.candidatesEl.style.zIndex = '10015';
    }
    root.style.setProperty('--zuno-ime-kb-raw', `${kbH}px`);
    root.style.setProperty('--zuno-kb-h', `${kbH + IME_BAR_HEIGHT}px`);
    root.classList.add('zuno-kb-open');
    return;
  }

  if (isNativeMobileKeyboardOpen()) {
    root.style.setProperty('--zuno-ime-kb-raw', '0px');
    root.style.setProperty('--zuno-kb-h', '0px');
    root.classList.add('zuno-kb-open');
    return;
  }

  if (!activeImeEntry || activeImeEntry.id === instanceId) {
    clearRootKeyboardVars();
  }
}

function destroyImeInstance(): void {
  unsubMode?.();
  unsubCommit?.();
  unsubInput?.();
  unsubCompEnd?.();
  unsubState?.();
  unsubMode = null;
  unsubCommit = null;
  unsubInput = null;
  unsubCompEnd = null;
  unsubState = null;

  ime?.keyboardEl?.removeEventListener('mgl-ime-keyboard-show', syncKeyboardOffset);
  ime?.keyboardEl?.removeEventListener('mgl-ime-keyboard-hide', syncKeyboardOffset);
  overlayObserver?.disconnect();
  overlayObserver = null;

  if (ime) {
    const st = ime.getState?.();
    if (st?.enabled && (st.composition || (st.candidates?.length ?? 0) > 0)) {
      try {
        void ime.core?.commitCurrent?.({ addSpaceAfter: false });
      } catch {
        // Fallback to dismiss below
      }
      emitSyncFromElement();
    }
    dismissComposition();
    ime.hideKeyboard();
    if (ime.candidatesEl) ime.candidatesEl.visible = false;
    ime.destroy();
    ime = null;
  }
  keyboardVisible.value = false;
}

function releaseOwnership(): void {
  destroyImeInstance();
  if (!activeImeEntry || activeImeEntry.id === instanceId) {
    activeImeEntry = null;
    clearRootKeyboardVars();
  }
}

function mountIme(): void {
  const el = textareaRef.value;
  if (!el || props.disabled || props.asciiOnly || !useBuiltinIme.value) return;

  if (activeImeEntry && activeImeEntry.id !== instanceId) {
    activeImeEntry.teardown();
    activeImeEntry = null;
  }
  destroyImeInstance();

  try {
    ime = new MglIME({
      target: el,
      profile: 'auto',
      keyboard: 'auto',
      baseUrl: IME_BASE,
      mount: document.body,
    });
    isMobileProfile.value = ime.profile === 'mobile';
    activeImeEntry = { id: instanceId, teardown: releaseOwnership };

    unsubMode = ime.on('mgl-ime-mode-change', () => emitSyncFromElement());
    unsubCommit = ime.on('mgl-ime-commit', () => requestAnimationFrame(emitSyncFromElement));
    unsubInput = ime.on('mgl-ime-input', () => emitSyncFromElement());
    unsubCompEnd = ime.on('mgl-ime-composition-end', () => emitSyncFromElement());

    ime.enable();
    ime.setKeyboardMode('auto');

    if (ime.profile === 'mobile') {
      unsubState = ime.on('state', syncKeyboardOffset);
      ime.keyboardEl?.addEventListener('mgl-ime-keyboard-show', syncKeyboardOffset);
      ime.keyboardEl?.addEventListener('mgl-ime-keyboard-hide', syncKeyboardOffset);
      if (typeof ResizeObserver !== 'undefined' && ime.keyboardEl) {
        overlayObserver = new ResizeObserver(syncKeyboardOffset);
        overlayObserver.observe(ime.keyboardEl);
      }
      ime.showKeyboard();
      requestAnimationFrame(() => {
        ime?.syncMobileChrome();
        syncKeyboardOffset();
      });
    } else {
      ime.hideKeyboard();
    }
  } catch (err) {
    console.error('[VerticalTextInput] MglIME init failed:', err);
    releaseOwnership();
  }
}

function toggleIme(): void {
  if (props.asciiOnly) return;
  useBuiltinIme.value = !useBuiltinIme.value;
  try {
    localStorage.setItem(STORAGE_KEY, String(useBuiltinIme.value));
  } catch {
    // Ignore storage quota errors
  }
  if (useBuiltinIme.value) {
    isFocused.value = true;
    textareaRef.value?.focus();
    mountIme();
  } else {
    releaseOwnership();
    if (isFocused.value) {
      textareaRef.value?.focus();
      syncKeyboardOffset();
    }
  }
}

function hideKeyboard(): void {
  isFocused.value = false;
  releaseOwnership();
  textareaRef.value?.blur();
}

function onPointerDown(): void {
  if (props.disabled) return;
  isFocused.value = true;
  if (!props.asciiOnly && useBuiltinIme.value && (!ime || activeImeEntry?.id !== instanceId)) {
    mountIme();
  }
}

function onFocus(): void {
  if (props.disabled) return;
  isFocused.value = true;
  if (!props.asciiOnly && useBuiltinIme.value) {
    if (!ime || activeImeEntry?.id !== instanceId) {
      mountIme();
    } else if (ime.profile === 'mobile') {
      ime.showKeyboard();
      requestAnimationFrame(syncKeyboardOffset);
    }
  } else {
    syncKeyboardOffset();
  }
}

function onBlur(): void {
  window.setTimeout(() => {
    const active = document.activeElement;
    const stillInside =
      active === textareaRef.value ||
      Boolean(active?.closest?.('mgl-keyboard, mgl-candidates, .zuno-ime-bar'));
    if (stillInside) return;
    isFocused.value = false;
    void commitPending().finally(() => {
      if (!isFocused.value) releaseOwnership();
    });
  }, 80);
}

function onKeydown(e: KeyboardEvent): void {
  if (!isFocused.value) return;

  if (
    e.key === 'ArrowLeft' ||
    e.key === 'ArrowRight' ||
    e.key === 'ArrowUp' ||
    e.key === 'ArrowDown' ||
    e.key === 'Home' ||
    e.key === 'End' ||
    e.key === 'PageUp' ||
    e.key === 'PageDown' ||
    e.key === ' '
  ) {
    e.stopPropagation();
  }

  if (!props.asciiOnly && (e.metaKey || e.ctrlKey) && e.shiftKey && e.key.toLowerCase() === 'm') {
    e.preventDefault();
    e.stopImmediatePropagation();
    toggleIme();
    return;
  }

  if (!props.asciiOnly && !isMobileProfile.value && !props.disabled) {
    if (e.key === 'Shift' && !e.repeat) {
      shiftDownAt = performance.now();
      shiftChorded = false;
    } else if (shiftDownAt > 0) {
      shiftChorded = true;
    }
  }

  if (e.key !== 'Enter' || e.isComposing || e.keyCode === 229) return;

  const isSubmitCombo = props.multiline ? e.metaKey || e.ctrlKey : !e.shiftKey;
  if (!isSubmitCombo) return;

  const st = ime?.getState();
  if (!props.asciiOnly && useBuiltinIme.value && st?.composing && (st.composition?.length ?? 0) > 0) {
    return;
  }
  e.preventDefault();
  e.stopImmediatePropagation();
  void commitPending().then(() => {
    dismissComposition();
    emit('submit');
  });
}

function onKeyup(e: KeyboardEvent): void {
  if (!isFocused.value || props.asciiOnly || isMobileProfile.value || props.disabled) return;
  if (e.key !== 'Shift') return;
  const elapsed = performance.now() - shiftDownAt;
  const wasTap = shiftDownAt > 0 && !shiftChorded && elapsed < 300;
  shiftDownAt = 0;
  shiftChorded = false;
  if (wasTap && !useBuiltinIme.value) toggleIme();
}

watch(
  () => props.modelValue,
  (val) => {
    if (textareaRef.value && textareaRef.value.value !== val) {
      textareaRef.value.value = val;
    }
  },
);

onMounted(() => {
  const el = textareaRef.value;
  if (!el) return;
  el.value = props.modelValue;
  el.addEventListener('pointerdown', onPointerDown);
  el.addEventListener('focus', onFocus);
  el.addEventListener('blur', onBlur);
  el.addEventListener('keydown', onKeydown, true);
  el.addEventListener('keyup', onKeyup, true);
  el.addEventListener('input', emitSyncFromElement);

  if (props.autofocus && !props.disabled && !isMobileProfile.value) {
    el.focus();
  }
});

onBeforeUnmount(() => {
  const el = textareaRef.value;
  el?.removeEventListener('pointerdown', onPointerDown);
  el?.removeEventListener('focus', onFocus);
  el?.removeEventListener('blur', onBlur);
  el?.removeEventListener('keydown', onKeydown, true);
  el?.removeEventListener('keyup', onKeyup, true);
  el?.removeEventListener('input', emitSyncFromElement);
  isFocused.value = false;
  releaseOwnership();
});

defineExpose({
  commitPending,
  hideKeyboard,
  focus: () => textareaRef.value?.focus(),
});
</script>

<template>
  <div class="zuno-vfield-wrap">
    <textarea
      ref="textareaRef"
      class="zuno-vfield-input"
      :class="{
        'mn-text': !asciiOnly,
        'is-multiline': multiline,
        'is-wide': wide,
        'is-ascii': asciiOnly,
      }"
      :disabled="disabled"
      :placeholder="placeholder"
      spellcheck="false"
      @pointerdown.stop
      @mousedown.stop
    />
    <button
      v-if="!asciiOnly && (!isMobileProfile || !useBuiltinIme)"
      type="button"
      class="zuno-icon-btn bordered zuno-vfield-ime-btn"
      :class="{ active: useBuiltinIme }"
      title="Toggle Mongolian / System IME (Cmd/Ctrl+Shift+M)"
      @mousedown.prevent
      @click="toggleIme"
    >
      {{ useBuiltinIme ? 'MN' : 'SYS' }}
    </button>

    <MobileImeBar
      :visible="!asciiOnly && isFocused && keyboardVisible && useBuiltinIme"
      :use-builtin-ime="useBuiltinIme"
      @toggle-ime="toggleIme"
      @close="hideKeyboard"
    />
  </div>
</template>
