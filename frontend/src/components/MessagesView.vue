<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import {
  useMessaging,
  type Conversation,
  type MemberRole,
  type UIMessage,
} from '@mgl-messaging';
import type { GroupInfo, GroupQuota, UserProfile, ZunoApiClient } from '../api/zuno';
import VerticalTextInput from './VerticalTextInput.vue';
import CreateGroupSheet from './CreateGroupSheet.vue';
import GroupMembersSheet from './GroupMembersSheet.vue';

const IS_HTTPS = typeof window !== 'undefined' && window.location.protocol === 'https:';
const DEFAULT_HOST = typeof window !== 'undefined' ? window.location.hostname : '127.0.0.1';
const MESSAGING_BASE = (
  import.meta.env.VITE_MESSAGING_URL ||
  (IS_HTTPS ? 'https://messaging.amjil.net' : `http://${DEFAULT_HOST}:4003`)
).replace(/\/+$/, '');

const props = defineProps<{
  api: ZunoApiClient;
  currentUser: UserProfile;
  getOptionalToken: () => Promise<string | null>;
  initialPeerUserId?: string;
}>();

const emit = defineEmits<{
  openPostById: [postId: string];
  openProfile: [username: string];
  error: [msg: string];
}>();

const activeConvId = ref('');
const convFilter = ref<'all' | 'direct' | 'group'>('all');
const peerByConv = reactive<Record<string, UserProfile>>({});
const usersById = reactive<Record<string, UserProfile>>({
  [props.currentUser.user_id]: props.currentUser,
});
const createdGroupsByConv = reactive<Record<string, GroupInfo>>({});
const groupQuota = ref<GroupQuota | null>(null);

const createGroupOpen = ref(false);
const membersOpen = ref(false);
const draft = ref('');
const sending = ref(false);

const messaging = useMessaging({
  baseUrl: MESSAGING_BASE,
  appKey: 'zuno',
  currentUserId: props.currentUser.user_id,
  getToken: async () => (await props.getOptionalToken()) ?? '',
  getAuthzToken: async (req) => {
    if (req.action === 'direct.create' && req.targetUserId) {
      const res = await props.api.mintMessagingAuthz({
        action: 'direct.create',
        target_user_id: req.targetUserId,
      });
      return res.token;
    }
    if (req.action === 'message.send' && req.conversationId) {
      const conv = messaging.conversations.value.find((c) => c.conversation_id === req.conversationId);
      // Group messages do not require direct.send X-App-Authz tokens.
      if (conv?.conversation_type === 'group') return undefined;
      const res = await props.api.mintMessagingAuthz({
        action: 'direct.send',
        conversation_id: req.conversationId,
      });
      return res.token;
    }
    return undefined;
  },
});

const chatConversations = computed(() =>
  messaging.conversations.value.filter((c: Conversation) => {
    if (c.conversation_type !== 'direct' && c.conversation_type !== 'group') return false;
    if (convFilter.value === 'all') return true;
    return c.conversation_type === convFilter.value;
  }),
);

const activeConv = computed<Conversation | null>(
  () => messaging.conversations.value.find((c) => c.conversation_id === activeConvId.value) ?? null,
);

const isActiveGroup = computed(() => activeConv.value?.conversation_type === 'group');

const activeMessages = computed<UIMessage[]>(() =>
  activeConvId.value ? (messaging.messagesByConv[activeConvId.value] ?? []) : [],
);

const activeMembers = computed(() =>
  activeConvId.value ? (messaging.membersByConv[activeConvId.value] ?? []) : [],
);

const activeMyRole = computed<MemberRole | null>(() =>
  activeConvId.value ? messaging.getMyRole(activeConvId.value) : null,
);

const isActiveGroupCreator = computed(() =>
  Boolean(activeConvId.value && createdGroupsByConv[activeConvId.value]),
);

async function ensureUserProfile(userId: string): Promise<UserProfile | null> {
  if (!userId) return null;
  if (usersById[userId]) return usersById[userId];
  try {
    const profile = await props.api.getUser(userId);
    usersById[userId] = profile;
    return profile;
  } catch {
    return null;
  }
}

async function refreshGroupMeta(): Promise<void> {
  try {
    const [q, mine] = await Promise.all([
      props.api.getGroupQuota(),
      props.api.listMyGroups(),
    ]);
    groupQuota.value = q;
    for (const k of Object.keys(createdGroupsByConv)) delete createdGroupsByConv[k];
    for (const g of mine) createdGroupsByConv[g.conversation_id] = g;
  } catch {
    // Keep UI resilient
  }
}

async function resolveConversationPeer(conv: Conversation): Promise<void> {
  if (conv.conversation_type !== 'direct' || peerByConv[conv.conversation_id]) return;
  try {
    const members = await messaging.loadMembers(conv.conversation_id);
    const other = members.find((m) => m.user_id !== props.currentUser.user_id);
    if (!other) return;
    const profile = await ensureUserProfile(other.user_id);
    if (profile) peerByConv[conv.conversation_id] = profile;
  } catch {
    // Fallback to truncated conversation ID
  }
}

function conversationLabel(conv: Conversation): string {
  if (conv.conversation_type === 'group') {
    return conv.title?.trim() || 'ᠪᠦᠯᠦᠭ';
  }
  const peer = peerByConv[conv.conversation_id];
  return peer?.display_name || peer?.username || conv.conversation_id.slice(0, 8);
}

async function selectConversation(convId: string): Promise<void> {
  activeConvId.value = convId;
  membersOpen.value = false;
  await messaging.openConversation(convId, 50);
  const conv = messaging.conversations.value.find((c) => c.conversation_id === convId);
  if (conv?.conversation_type === 'group') {
    const list = await messaging.loadMembers(convId).catch(() => []);
    for (const m of list) void ensureUserProfile(m.user_id);
  }
}

async function openDirectWithUser(targetUserId: string): Promise<void> {
  try {
    const res = await messaging.client.createDirect(targetUserId, 'shared');
    await messaging.refreshConversations();
    const peer = await ensureUserProfile(targetUserId);
    if (peer) peerByConv[res.conversation_id] = peer;
    await selectConversation(res.conversation_id);
  } catch (err) {
    emit('error', err instanceof Error ? err.message : String(err));
  }
}

async function handleGroupCreated(created: GroupInfo): Promise<void> {
  createGroupOpen.value = false;
  await Promise.all([messaging.refreshConversations(), refreshGroupMeta()]);
  await selectConversation(created.conversation_id);
}

async function handleOpenMembers(): Promise<void> {
  if (!activeConvId.value || !isActiveGroup.value) return;
  membersOpen.value = true;
  const list = await messaging.loadMembers(activeConvId.value).catch(() => []);
  for (const m of list) void ensureUserProfile(m.user_id);
}

async function handleAddMembers(userIds: string[]): Promise<void> {
  if (!activeConvId.value) return;
  await messaging.addMembers(activeConvId.value, userIds);
  for (const uid of userIds) void ensureUserProfile(uid);
}

async function handleRemoveMember(userId: string): Promise<void> {
  if (!activeConvId.value) return;
  await messaging.removeMember(activeConvId.value, userId);
}

async function handleUpdateRole(userId: string, role: MemberRole): Promise<void> {
  if (!activeConvId.value) return;
  await messaging.updateMemberRole(activeConvId.value, userId, role);
}

async function handleLeaveGroup(): Promise<void> {
  if (!activeConvId.value) return;
  const leavingId = activeConvId.value;
  await messaging.leaveConversation(leavingId);
  activeConvId.value = chatConversations.value.find((c) => c.conversation_id !== leavingId)?.conversation_id ?? '';
}

async function handleDissolveGroup(): Promise<void> {
  if (!activeConvId.value) return;
  const targetId = activeConvId.value;
  await props.api.dissolveGroup(targetId);
  await Promise.all([messaging.refreshConversations(), refreshGroupMeta()]);
  activeConvId.value = chatConversations.value[0]?.conversation_id ?? '';
}

async function handleSend(): Promise<void> {
  const text = draft.value.trim();
  if (!activeConvId.value || !text || sending.value) return;
  sending.value = true;
  try {
    await messaging.sendText(activeConvId.value, text);
    draft.value = '';
  } catch (err) {
    emit('error', err instanceof Error ? err.message : String(err));
  } finally {
    sending.value = false;
  }
}

function parseSharedPost(msg: UIMessage): { postId: string; author: string; excerpt: string } | null {
  const c = msg.content as Record<string, unknown> | undefined;
  if (!c || (msg.message_type !== 'shared_post' && c.type !== 'shared_post')) return null;
  const postId = String(c.post_id || '');
  if (!postId) return null;
  return {
    postId,
    author: String(c.author_name || c.username || 'Zuno'),
    excerpt: String(c.excerpt || ''),
  };
}

watch(
  () => messaging.conversations.value,
  (list) => {
    for (const c of list) void resolveConversationPeer(c);
  },
  { immediate: true },
);

watch(
  activeMessages,
  (list) => {
    if (!isActiveGroup.value) return;
    for (const m of list) {
      if (m.sender_id && !usersById[m.sender_id]) {
        void ensureUserProfile(m.sender_id);
      }
    }
  },
  { immediate: true },
);

watch(
  () => props.initialPeerUserId,
  (uid) => {
    if (uid) void openDirectWithUser(uid);
  },
);

onMounted(async () => {
  await Promise.all([messaging.start(), refreshGroupMeta()]);
  if (props.initialPeerUserId) {
    await openDirectWithUser(props.initialPeerUserId);
  } else if (chatConversations.value.length > 0) {
    await selectConversation(chatConversations.value[0].conversation_id);
  }
});
</script>

<template>
  <!-- Conversation list & group creation column -->
  <section class="zuno-dm-list">
    <div class="zuno-dm-list-head">
      <div class="zuno-dm-filters" role="tablist">
        <button
          type="button"
          class="zuno-tab-btn mn-text"
          :class="{ active: convFilter === 'all' }"
          @click="convFilter = 'all'"
        >
          ᠪᠦᠭᠦᠳᠡ
        </button>
        <button
          type="button"
          class="zuno-tab-btn mn-text"
          :class="{ active: convFilter === 'direct' }"
          @click="convFilter = 'direct'"
        >
          ᠵᠤᠷᠪᠤᠰ
        </button>
        <button
          type="button"
          class="zuno-tab-btn mn-text"
          :class="{ active: convFilter === 'group' }"
          @click="convFilter = 'group'"
        >
          ᠪᠦᠯᠦᠭ
        </button>
      </div>

      <button
        v-if="groupQuota && groupQuota.max_groups > 0"
        type="button"
        class="zuno-vbtn primary mn-text zuno-new-group-btn"
        :disabled="!groupQuota.can_create"
        :title="`Groups created: ${groupQuota.used}/${groupQuota.max_groups}`"
        @click="createGroupOpen = true"
      >
        <span>+ ᠪᠦᠯᠦᠭ</span>
        <span class="zuno-quota-pill">
          {{ groupQuota.used }}/{{ groupQuota.max_groups }}
        </span>
      </button>
    </div>

    <div v-if="chatConversations.length === 0" class="zuno-empty-card mn-text">
      ᠵᠤᠷᠪᠤᠰ ᠦᠭᠡᠢ
    </div>

    <button
      v-for="conv in chatConversations"
      :key="conv.conversation_id"
      type="button"
      class="zuno-dm-item"
      :class="{ active: conv.conversation_id === activeConvId }"
      @click="selectConversation(conv.conversation_id)"
    >
      <span v-if="conv.conversation_type === 'group'" class="zuno-ext-badge">GRP</span>
      <span class="zuno-post-author mn-text">{{ conversationLabel(conv) }}</span>
      <span v-if="conv.conversation_type === 'direct' && peerByConv[conv.conversation_id]" class="zuno-post-handle">
        @{{ peerByConv[conv.conversation_id].username }}
      </span>
    </button>
  </section>

  <!-- Active conversation stream -->
  <template v-if="activeConv">
    <!-- Group header actions column -->
    <section v-if="isActiveGroup" class="zuno-group-bar">
      <span class="zuno-post-author mn-text">{{ conversationLabel(activeConv) }}</span>
      <button type="button" class="zuno-vbtn mn-text" @click="handleOpenMembers">
        ᠭᠡᠰᠢᠭᠦᠳ ({{ activeMembers.length }})
      </button>
    </section>

    <div v-if="activeMessages.length === 0" class="zuno-empty-card mn-text">
      ᠶᠠᠷᠢᠯᠴᠠᠭ᠎ᠠ ᠡᠬᠢᠯᠡᠭᠦᠯᠬᠦ
    </div>

    <article
      v-for="msg in activeMessages"
      :key="msg.message_id"
      class="zuno-dm-bubble"
      :class="{ 'is-mine': msg.sender_id === currentUser.user_id }"
    >
      <button
        v-if="isActiveGroup && msg.sender_id !== currentUser.user_id"
        type="button"
        class="zuno-dm-sender mn-text"
        @click="usersById[msg.sender_id]?.username && emit('openProfile', usersById[msg.sender_id].username)"
      >
        {{ usersById[msg.sender_id]?.display_name || usersById[msg.sender_id]?.username || msg.sender_id.slice(0, 8) }}
      </button>

      <p v-if="msg.deleted_at" class="zuno-dm-recalled mn-text">
        〈 ᠪᠤᠴᠠᠭᠠᠭᠳᠠᠪᠠ 〉
      </p>
      <div
        v-else-if="parseSharedPost(msg)"
        class="zuno-quote-card"
        @click="emit('openPostById', parseSharedPost(msg)!.postId)"
      >
        <span class="zuno-quote-author mn-text">↗ {{ parseSharedPost(msg)!.author }}</span>
        <p class="zuno-quote-text mn-text">{{ parseSharedPost(msg)!.excerpt }}</p>
      </div>
      <p v-else class="zuno-post-content mn-text">
        {{ String(msg.content?.text || '') }}
      </p>

      <div v-if="msg.delivery_status !== 'sent'" class="zuno-dm-status">
        <span v-if="msg.delivery_status === 'queued' || msg.delivery_status === 'sending'">…</span>
        <button
          v-else-if="msg.delivery_status === 'failed' && msg.client_message_id"
          type="button"
          class="zuno-icon-btn bordered"
          @click="messaging.retryMessage(msg.client_message_id)"
        >
          Retry
        </button>
      </div>
    </article>

    <!-- Right-docked vertical composer -->
    <section class="zuno-dm-composer">
      <VerticalTextInput
        v-model="draft"
        :disabled="sending"
        :placeholder="isActiveGroup ? 'ᠪᠦᠯᠦᠭ ᠲᠦ ᠪᠢᠴᠢᠬᠦ…' : 'ᠵᠤᠷᠪᠤᠰ ᠪᠢᠴᠢᠬᠦ…'"
        @submit="handleSend"
      />
      <button
        type="button"
        class="zuno-vbtn primary mn-text"
        :disabled="sending || !draft.trim()"
        @click="handleSend"
      >
        ᠢᠯᠡᠭᠡᠬᠦ
      </button>
    </section>
  </template>

  <Teleport to="body">
    <CreateGroupSheet
      v-if="createGroupOpen"
      :api="api"
      :current-user-id="currentUser.user_id"
      :quota="groupQuota"
      @created="handleGroupCreated"
      @close="createGroupOpen = false"
    />

    <GroupMembersSheet
      v-if="membersOpen && activeConv && isActiveGroup"
      :api="api"
      :group-title="conversationLabel(activeConv)"
      :current-user-id="currentUser.user_id"
      :my-role="activeMyRole"
      :is-creator="isActiveGroupCreator"
      :members="activeMembers"
      :users-by-id="usersById"
      :add-members="handleAddMembers"
      :remove-member="handleRemoveMember"
      :update-role="handleUpdateRole"
      :leave-group="handleLeaveGroup"
      :dissolve-group="handleDissolveGroup"
      @open-profile="(u) => { membersOpen = false; emit('openProfile', u); }"
      @close="membersOpen = false"
    />
  </Teleport>
</template>
