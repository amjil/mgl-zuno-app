<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue';
import type { GroupInfo, GroupQuota, UserSearchCard, ZunoApiClient } from '../api/zuno';
import VerticalTextInput from './VerticalTextInput.vue';

type InputHandle = InstanceType<typeof VerticalTextInput> | null;

const props = defineProps<{
  api: ZunoApiClient;
  currentUserId: string;
  quota: GroupQuota | null;
}>();

const emit = defineEmits<{
  close: [];
  created: [group: GroupInfo];
}>();

const title = ref('');
const memberQuery = ref('');
const titleInputRef = ref<InputHandle>(null);
const memberQueryInputRef = ref<InputHandle>(null);
const searchResults = ref<UserSearchCard[]>([]);
const selectedMembers = ref<UserSearchCard[]>([]);
const searching = ref(false);
const busy = ref(false);
const error = ref('');

let searchTimer = 0;
let controller: AbortController | null = null;

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

function isSelected(userId: string): boolean {
  return selectedMembers.value.some((m) => m.user_id === userId);
}

function toggleMember(u: UserSearchCard): void {
  if (u.user_id === props.currentUserId) return;
  if (isSelected(u.user_id)) {
    selectedMembers.value = selectedMembers.value.filter((m) => m.user_id !== u.user_id);
  } else {
    selectedMembers.value = [...selectedMembers.value, u];
  }
}

async function runUserSearch(): Promise<void> {
  const q = memberQuery.value.trim();
  controller?.abort();
  if (!q) {
    searchResults.value = [];
    searching.value = false;
    return;
  }
  searching.value = true;
  controller = new AbortController();
  try {
    const res = await props.api.searchUsers(q, '', 15, controller.signal);
    searchResults.value = res.items.filter((u) => u.user_id !== props.currentUserId);
  } catch (err) {
    if ((err as { name?: string })?.name === 'AbortError') return;
  } finally {
    searching.value = false;
  }
}

async function handleSubmit(): Promise<void> {
  if (busy.value || !props.quota?.can_create) return;
  await titleInputRef.value?.commitPending();
  titleInputRef.value?.hideKeyboard();
  memberQueryInputRef.value?.hideKeyboard();

  const nextTitle = title.value.trim();
  if (!nextTitle) {
    error.value = 'Group title is required';
    return;
  }

  busy.value = true;
  error.value = '';
  try {
    const created = await props.api.createGroup({
      title: nextTitle,
      member_ids: selectedMembers.value.map((m) => m.user_id),
    });
    emit('created', created);
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    busy.value = false;
  }
}

watch(memberQuery, () => {
  window.clearTimeout(searchTimer);
  searchTimer = window.setTimeout(() => void runUserSearch(), 260);
});

onBeforeUnmount(() => {
  window.clearTimeout(searchTimer);
  controller?.abort();
});
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="!busy && emit('close')">
    <section class="zuno-sheet-panel" role="dialog" aria-modal="true">
      <header class="zuno-sheet-title-col">
        <h3 class="zuno-sheet-title mn-text">ᠪᠦᠯᠦᠭ ᠦᠦᠰᠬᠡᠬᠦ</h3>
        <span
          v-if="quota"
          class="zuno-char-counter"
          :class="{ 'is-over': !quota.can_create }"
        >
          {{ quota.used }} / {{ quota.max_groups }}
        </span>
      </header>

      <div class="zuno-sheet-fields" data-mn-scroll-x>
        <p v-if="quota && !quota.can_create" class="zuno-sheet-error" role="alert">
          {{
            quota.max_groups === 0
              ? 'Group creation is disabled'
              : `Group creation limit reached (${quota.used}/${quota.max_groups})`
          }}
        </p>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠪᠦᠯᠦᠭ ᠦᠨ ᠨᠡᠷ᠎ᠡ</label>
          <VerticalTextInput
            ref="titleInputRef"
            v-model="title"
            :disabled="busy || !quota?.can_create"
            :autofocus="true"
            placeholder="ᠨᠡᠷ᠎ᠡ ᠪᠢᠴᠢᠬᠦ…"
            @submit="handleSubmit"
          />
        </div>

        <div class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠭᠡᠰᠢᠭᠦᠨ ᠨᠡᠮᠡᠬᠦ</label>
          <VerticalTextInput
            ref="memberQueryInputRef"
            v-model="memberQuery"
            :disabled="busy || !quota?.can_create"
            placeholder="ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ ᠬᠠᠢᠬᠤ…"
          />
        </div>

        <!-- Selected initial members -->
        <div v-if="selectedMembers.length > 0" class="zuno-vform-col">
          <span class="zuno-vform-label mn-text">
            ᠰᠣᠩᠭᠣᠭᠰᠠᠨ ({{ selectedMembers.length }})
          </span>
          <div class="zuno-group-pick-list">
            <button
              v-for="m in selectedMembers"
              :key="m.user_id"
              type="button"
              class="zuno-tag-chip is-selected"
              @click="toggleMember(m)"
            >
              <span :class="isMongolian(m.display_name || m.username) ? 'mn-text' : 'is-sideways'">
                {{ m.display_name || m.username }}
              </span>
              <span>×</span>
            </button>
          </div>
        </div>

        <!-- Search candidates -->
        <div v-if="searching || searchResults.length > 0" class="zuno-vform-col">
          <span class="zuno-vform-label mn-text">
            {{ searching ? 'ᠬᠠᠢᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…' : 'ᠢᠯᠡᠷᠡᠭᠰᠡᠨ' }}
          </span>
          <div class="zuno-group-pick-list">
            <button
              v-for="u in searchResults"
              :key="u.user_id"
              type="button"
              class="zuno-tag-chip"
              :class="{ 'is-selected': isSelected(u.user_id) }"
              @click="toggleMember(u)"
            >
              <span :class="isMongolian(u.display_name || u.username) ? 'mn-text' : 'is-sideways'">
                {{ u.display_name || u.username }}
              </span>
              <span
                class="zuno-post-handle"
                :class="{ 'mn-text is-mn-handle': isMongolian(u.username) }"
              >
                @{{ u.username }}
              </span>
              <span>{{ isSelected(u.user_id) ? '✓' : '+' }}</span>
            </button>
          </div>
        </div>

        <p v-if="error" class="zuno-sheet-error" role="alert">{{ error }}</p>
      </div>

      <div class="zuno-sheet-actions">
        <button
          type="button"
          class="zuno-sheet-btn primary mn-text"
          :disabled="busy || !quota?.can_create"
          @mousedown.prevent
          @click="handleSubmit"
        >
          {{ busy ? '…' : 'ᠦᠦᠰᠬᠡᠬᠦ' }}
        </button>
        <button type="button" class="zuno-sheet-btn mn-text" :disabled="busy" @click="emit('close')">
          ᠪᠣᠯᠢᠬᠤ
        </button>
      </div>
    </section>
  </div>
</template>
