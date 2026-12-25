<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { MessagingClient, type Conversation } from '@mgl-messaging';
import type { PostItem, UserProfile, ZunoApiClient } from '../api/zuno';

const IS_HTTPS = typeof window !== 'undefined' && window.location.protocol === 'https:';
const DEFAULT_HOST = typeof window !== 'undefined' ? window.location.hostname : '127.0.0.1';
const MESSAGING_BASE = (
  import.meta.env.VITE_MESSAGING_URL ||
  (IS_HTTPS ? 'https://messaging.amjil.net' : `http://${DEFAULT_HOST}:4003`)
).replace(/\/+$/, '');

const props = defineProps<{
  post: PostItem;
  api: ZunoApiClient;
  currentUserId: string;
  getOptionalToken: () => Promise<string | null>;
}>();

const emit = defineEmits<{
  close: [];
  sent: [label: string];
}>();

const conversations = ref<Conversation[]>([]);
const peerByConv = reactive<Record<string, UserProfile>>({});
const loading = ref(true);
const sendingId = ref('');
const error = ref('');

const client = new MessagingClient({
  baseUrl: MESSAGING_BASE,
  appKey: 'zuno',
  getToken: async () => (await props.getOptionalToken()) ?? '',
  getAuthzToken: async (req) => {
    if (req.action !== 'message.send' || !req.conversationId) return undefined;
    const conv = conversations.value.find((c) => c.conversation_id === req.conversationId);
    if (conv?.conversation_type === 'group') return undefined;
    const res = await props.api.mintMessagingAuthz({
      action: 'direct.send',
      conversation_id: req.conversationId,
    });
    return res.token;
  },
});

function convLabel(conv: Conversation): string {
  if (conv.conversation_type === 'group') return conv.title?.trim() || 'ᠪᠦᠯᠦᠭ';
  const peer = peerByConv[conv.conversation_id];
  return peer?.display_name || peer?.username || conv.conversation_id.slice(0, 8);
}

async function sendTo(conv: Conversation): Promise<void> {
  if (sendingId.value) return;
  sendingId.value = conv.conversation_id;
  error.value = '';
  try {
    const excerpt = Array.from((props.post.content || '').replace(/\s+/g, ' ').trim()).slice(0, 80).join('');
    await client.sendMessage({
      conversation_id: conv.conversation_id,
      message_type: 'shared_post',
      content: {
        type: 'shared_post',
        post_id: props.post.post_id,
        author_name: props.post.author.display_name || props.post.author.username,
        username: props.post.author.username,
        excerpt: excerpt || props.post.external_ref?.title || '',
      },
    });
    emit('sent', convLabel(conv));
    emit('close');
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    sendingId.value = '';
  }
}

onMounted(async () => {
  loading.value = true;
  try {
    const res = await client.listConversations({ limit: 30 });
    const list = (res.items ?? []).filter(
      (c) => c.conversation_type === 'direct' || c.conversation_type === 'group',
    );
    conversations.value = list;
    await Promise.allSettled(
      list
        .filter((c) => c.conversation_type === 'direct')
        .map(async (c) => {
          const members = await client.listMembers(c.conversation_id);
          const other = members.find((m) => m.user_id !== props.currentUserId);
          if (other) {
            peerByConv[c.conversation_id] = await props.api.getUser(other.user_id);
          }
        }),
    );
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    loading.value = false;
  }
});
</script>

<template>
  <div class="zuno-sheet-backdrop" @click.self="!sendingId && emit('close')">
    <section class="zuno-sheet-panel" role="dialog" aria-modal="true">
      <header class="zuno-sheet-title-col">
        <h3 class="zuno-sheet-title mn-text">ᠵᠤᠷᠪᠤᠰ&#x202F;ᠲᠤ ᠬᠤᠪᠢᠶᠠᠬᠤ</h3>
      </header>

      <div class="zuno-sheet-fields" data-mn-scroll-x>
        <div class="zuno-reply-context">
          <span class="zuno-reply-context__author mn-text">
            {{ post.author.display_name || post.author.username }}
          </span>
          <p class="zuno-reply-context__text mn-text">{{ post.content || post.external_ref?.title || '' }}</p>
        </div>

        <p v-if="error" class="zuno-sheet-error" role="alert">{{ error }}</p>
        <div v-if="loading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
        <div v-else-if="conversations.length === 0" class="zuno-empty-card mn-text">
          ᠶᠠᠷᠢᠯᠴᠠᠭ᠎ᠠ ᠦᠭᠡᠢ
        </div>

        <article v-for="conv in conversations" :key="conv.conversation_id" class="zuno-block-card">
          <span v-if="conv.conversation_type === 'group'" class="zuno-ext-badge">GRP</span>
          <span class="zuno-post-author mn-text">{{ convLabel(conv) }}</span>
          <button
            type="button"
            class="zuno-vbtn primary mn-text zuno-unblock-btn"
            :disabled="Boolean(sendingId)"
            @click="sendTo(conv)"
          >
            {{ sendingId === conv.conversation_id ? '…' : 'ᠢᠯᠡᠭᠡᠬᠦ' }}
          </button>
        </article>
      </div>

      <div class="zuno-sheet-actions">
        <button type="button" class="zuno-sheet-btn mn-text" :disabled="Boolean(sendingId)" @click="emit('close')">
          ᠬᠠᠭᠠᠬᠤ
        </button>
      </div>
    </section>
  </div>
</template>
