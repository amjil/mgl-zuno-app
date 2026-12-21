<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useMessaging, type Conversation, type UIMessage } from '@mgl-messaging';
import type { UserProfile, ZunoApiClient } from '../api/zuno';
import VerticalTextInput from './VerticalTextInput.vue';

const DEFAULT_HOST = typeof window !== 'undefined' ? window.location.hostname : '127.0.0.1';
const MESSAGING_BASE = (
  import.meta.env.VITE_MESSAGING_URL || `http://${DEFAULT_HOST}:4003`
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
const peerByConv = reactive<Record<string, UserProfile>>({});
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
      const res = await props.api.mintMessagingAuthz({
        action: 'direct.send',
        conversation_id: req.conversationId,
      });
      return res.token;
    }
    return undefined;
  },
});

const directConversations = computed(() =>
  messaging.conversations.value.filter((c: Conversation) => c.conversation_type === 'direct'),
);

const activeMessages = computed<UIMessage[]>(() =>
  activeConvId.value ? (messaging.messagesByConv[activeConvId.value] ?? []) : [],
);

async function resolveConversationPeer(conv: Conversation): Promise<void> {
  if (peerByConv[conv.conversation_id]) return;
  try {
    const members = await messaging.loadMembers(conv.conversation_id);
    const other = members.find((m) => m.user_id !== props.currentUser.user_id);
    if (!other) return;
    peerByConv[conv.conversation_id] = await props.api.getUser(other.user_id);
  } catch {
    // Fallback to truncated conversation ID
  }
}

async function selectConversation(convId: string): Promise<void> {
  activeConvId.value = convId;
  await messaging.openConversation(convId, 50);
}

async function openDirectWithUser(targetUserId: string): Promise<void> {
  try {
    const res = await messaging.client.createDirect(targetUserId, 'shared');
    await messaging.refreshConversations();
    const peer = await props.api.getUser(targetUserId).catch(() => null);
    if (peer) peerByConv[res.conversation_id] = peer;
    await selectConversation(res.conversation_id);
  } catch (err) {
    emit('error', err instanceof Error ? err.message : String(err));
  }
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
  directConversations,
  (list) => {
    for (const c of list) void resolveConversationPeer(c);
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
  await messaging.start();
  if (props.initialPeerUserId) {
    await openDirectWithUser(props.initialPeerUserId);
  } else if (directConversations.value.length > 0) {
    await selectConversation(directConversations.value[0].conversation_id);
  }
});
</script>

<template>
  <!-- Conversation list column -->
  <section class="zuno-dm-list">
    <div v-if="directConversations.length === 0" class="zuno-empty-card mn-text">
      ᠵᠤᠷᠪᠤᠰ ᠦᠭᠡᠢ
    </div>

    <button
      v-for="conv in directConversations"
      :key="conv.conversation_id"
      type="button"
      class="zuno-dm-item"
      :class="{ active: conv.conversation_id === activeConvId }"
      @click="selectConversation(conv.conversation_id)"
    >
      <span class="zuno-post-author mn-text">
        {{ peerByConv[conv.conversation_id]?.display_name || peerByConv[conv.conversation_id]?.username || conv.conversation_id.slice(0, 8) }}
      </span>
      <span v-if="peerByConv[conv.conversation_id]" class="zuno-post-handle">
        @{{ peerByConv[conv.conversation_id].username }}
      </span>
    </button>
  </section>

  <!-- Active DM messages -->
  <template v-if="activeConvId">
    <div v-if="activeMessages.length === 0" class="zuno-empty-card mn-text">
      ᠶᠠᠷᠢᠯᠴᠠᠭ᠎ᠠ ᠡᠬᠢᠯᠡᠭᠦᠯᠬᠦ
    </div>

    <article
      v-for="msg in activeMessages"
      :key="msg.message_id"
      class="zuno-dm-bubble"
      :class="{ 'is-mine': msg.sender_id === currentUser.user_id }"
    >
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

    <!-- Right-docked vertical DM composer -->
    <section class="zuno-dm-composer">
      <VerticalTextInput
        v-model="draft"
        :disabled="sending"
        placeholder="ᠵᠤᠷᠪᠤᠰ ᠪᠢᠴᠢᠬᠦ…"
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
</template>
