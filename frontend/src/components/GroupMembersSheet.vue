<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import type { ConversationMember, MemberRole } from '@mgl-messaging';
import type { UserProfile, UserSearchCard, ZunoApiClient } from '../api/zuno';
import VerticalTextInput from './VerticalTextInput.vue';

const props = defineProps<{
  api: ZunoApiClient;
  groupTitle: string;
  currentUserId: string;
  myRole: MemberRole | null;
  isCreator: boolean;
  members: ConversationMember[];
  usersById: Record<string, UserProfile>;
  addMembers: (userIds: string[]) => Promise<void>;
  removeMember: (userId: string) => Promise<void>;
  updateRole: (userId: string, role: MemberRole) => Promise<void>;
  leaveGroup: () => Promise<void>;
  dissolveGroup: () => Promise<void>;
}>();

const emit = defineEmits<{
  close: [];
  openProfile: [username: string];
}>();

const searchQuery = ref('');
const candidates = ref<UserSearchCard[]>([]);
const busy = ref(false);
const error = ref('');

let searchTimer = 0;
let controller: AbortController | null = null;

const canManage = computed(() => props.myRole === 'owner' || props.myRole === 'admin');
const isOwner = computed(() => props.myRole === 'owner');
const isSoleMember = computed(() => props.members.length <= 1);
const memberIdSet = computed(() => new Set(props.members.map((m) => m.user_id)));

function canKick(m: ConversationMember): boolean {
  if (m.user_id === props.currentUserId || m.member_role === 'owner') return false;
  if (props.myRole === 'owner') return true;
  return props.myRole === 'admin' && m.member_role === 'member';
}

function displayNameFor(userId: string): string {
  const u = props.usersById[userId];
  return u?.display_name || u?.username || userId.slice(0, 8);
}

function handleFor(userId: string): string {
  return props.usersById[userId]?.username || '';
}

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

async function runSearch(): Promise<void> {
  const q = searchQuery.value.trim();
  controller?.abort();
  if (!q || !canManage.value) {
    candidates.value = [];
    return;
  }
  controller = new AbortController();
  try {
    const res = await props.api.searchUsers(q, '', 12, controller.signal);
    candidates.value = res.items.filter((u) => !memberIdSet.value.has(u.user_id));
  } catch (err) {
    if ((err as { name?: string })?.name === 'AbortError') return;
  }
}

async function withBusy(fn: () => Promise<void>): Promise<void> {
  if (busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    await fn();
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    busy.value = false;
  }
}

function handleInvite(u: UserSearchCard): void {
  void withBusy(async () => {
    await props.addMembers([u.user_id]);
    candidates.value = candidates.value.filter((c) => c.user_id !== u.user_id);
  });
}

function handleKick(userId: string): void {
  void withBusy(() => props.removeMember(userId));
}

function handleToggleAdmin(m: ConversationMember): void {
  const next: MemberRole = m.member_role === 'admin' ? 'member' : 'admin';
  void withBusy(() => props.updateRole(m.user_id, next));
}

function handleTransferOwner(userId: string): void {
  void withBusy(() => props.updateRole(userId, 'owner'));
}

function handleLeaveOrDissolve(): void {
  void withBusy(async () => {
    if (props.isCreator && isSoleMember.value) {
      await props.dissolveGroup();
    } else {
      await props.leaveGroup();
    }
    emit('close');
  });
}

watch(searchQuery, () => {
  window.clearTimeout(searchTimer);
  searchTimer = window.setTimeout(() => void runSearch(), 260);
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
        <h3 class="zuno-sheet-title mn-text">{{ groupTitle }} · ᠭᠡᠰᠢᠭᠦᠳ</h3>
        <span class="zuno-char-counter">{{ members.length }}</span>
      </header>

      <div class="zuno-sheet-fields" data-mn-scroll-x>
        <p v-if="error" class="zuno-sheet-error" role="alert">{{ error }}</p>

        <!-- Invite new member (owner / admin only) -->
        <div v-if="canManage" class="zuno-vform-col">
          <label class="zuno-vform-label mn-text">ᠭᠡᠰᠢᠭᠦᠨ ᠨᠡᠮᠡᠬᠦ</label>
          <VerticalTextInput
            v-model="searchQuery"
            :disabled="busy"
            placeholder="ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ ᠬᠠᠢᠬᠤ…"
          />
          <div v-if="candidates.length > 0" class="zuno-group-pick-list">
            <button
              v-for="u in candidates"
              :key="u.user_id"
              type="button"
              class="zuno-tag-chip"
              :disabled="busy"
              @click="handleInvite(u)"
            >
              <span :class="isMongolian(u.display_name || u.username) ? 'mn-text' : 'is-sideways'">
                {{ u.display_name || u.username }}
              </span>
              <span>+</span>
            </button>
          </div>
        </div>

        <!-- Active member list -->
        <article v-for="m in members" :key="m.user_id" class="zuno-block-card">
          <button
            type="button"
            class="zuno-post-author"
            :class="isMongolian(displayNameFor(m.user_id)) ? 'mn-text' : 'is-sideways'"
            @click="handleFor(m.user_id) && emit('openProfile', handleFor(m.user_id))"
          >
            {{ displayNameFor(m.user_id) }}
          </button>
          <span
            v-if="handleFor(m.user_id)"
            class="zuno-post-handle"
            :class="{ 'mn-text is-mn-handle': isMongolian(handleFor(m.user_id)) }"
          >
            @{{ handleFor(m.user_id) }}
          </span>
          <span v-if="m.member_role !== 'member'" class="zuno-ext-badge">
            {{ m.member_role.toUpperCase() }}
          </span>

          <div class="zuno-member-ops">
            <button
              v-if="isOwner && m.user_id !== currentUserId"
              type="button"
              class="zuno-icon-btn bordered"
              :disabled="busy"
              :title="m.member_role === 'admin' ? 'Demote to member' : 'Promote to admin'"
              @click="handleToggleAdmin(m)"
            >
              {{ m.member_role === 'admin' ? '↓' : '★' }}
            </button>

            <button
              v-if="isOwner && m.user_id !== currentUserId"
              type="button"
              class="zuno-icon-btn bordered"
              :disabled="busy"
              title="Transfer group ownership"
              @click="handleTransferOwner(m.user_id)"
            >
              👑
            </button>

            <button
              v-if="canKick(m)"
              type="button"
              class="zuno-icon-btn bordered"
              :disabled="busy"
              title="Remove member"
              @click="handleKick(m.user_id)"
            >
              ×
            </button>
          </div>
        </article>
      </div>

      <div class="zuno-sheet-actions">
        <button
          type="button"
          class="zuno-sheet-btn danger-solid mn-text"
          :disabled="busy || (isOwner && !isSoleMember)"
          :title="isOwner && !isSoleMember ? 'Transfer ownership or remove other members first' : ''"
          @click="handleLeaveOrDissolve"
        >
          {{ isCreator && isSoleMember ? 'ᠪᠦᠯᠦᠭ ᠲᠠᠷᠠᠭᠠᠬᠤ' : 'ᠪᠦᠯᠦᠭ ᠡᠴᠡ ᠭᠠᠷᠬᠤ' }}
        </button>

        <button type="button" class="zuno-sheet-btn mn-text" :disabled="busy" @click="emit('close')">
          ᠬᠠᠭᠠᠬᠤ
        </button>
      </div>
    </section>
  </div>
</template>
