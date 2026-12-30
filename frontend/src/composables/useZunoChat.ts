import {
  computed,
  effectScope,
  onBeforeUnmount,
  reactive,
  ref,
  shallowRef,
  watch,
  type EffectScope,
  type Ref,
} from 'vue';
import {
  MAX_VOICE_DURATION_MS,
  uploadVoiceAttachment,
  useMessaging,
  type Attachment,
  type Conversation,
  type UIMessage,
} from '@mgl-messaging';
import type { UserProfile, ZunoApiClient } from '../api/zuno';
import { MESSAGING_BASE, STORAGE_BASE } from '../config/endpoints';

export type MessagingInstance = ReturnType<typeof useMessaging>;

interface PersistedReadState {
  ids: Record<string, string>;
  ts: Record<string, number>;
  seq: Record<string, number>;
  baselineTs: number;
}

type ConversationWithMeta = Conversation & {
  unread_count?: number;
  last_message_at?: string;
  last_message_id?: string;
  last_sender_id?: string;
};

function storageKey(userId: string): string {
  return `zuno_dm_read_state_v1:${userId}`;
}

function loadReadState(userId: string): PersistedReadState {
  const now = Date.now();
  try {
    const raw = localStorage.getItem(storageKey(userId));
    if (!raw) return { ids: {}, ts: {}, seq: {}, baselineTs: now };
    const parsed = JSON.parse(raw) as Partial<PersistedReadState>;
    return {
      ids: parsed.ids && typeof parsed.ids === 'object' ? parsed.ids : {},
      ts: parsed.ts && typeof parsed.ts === 'object' ? parsed.ts : {},
      seq: parsed.seq && typeof parsed.seq === 'object' ? parsed.seq : {},
      baselineTs: typeof parsed.baselineTs === 'number' ? parsed.baselineTs : now,
    };
  } catch {
    return { ids: {}, ts: {}, seq: {}, baselineTs: now };
  }
}

function saveReadState(userId: string, state: PersistedReadState): void {
  if (!userId) return;
  try {
    localStorage.setItem(storageKey(userId), JSON.stringify(state));
  } catch {
    // Ignore storage quota errors
  }
}

export function useZunoChat(options: {
  api: ZunoApiClient;
  user: Ref<UserProfile | null>;
  getOptionalToken: () => Promise<string | null>;
  isOnMessagesPage: Ref<boolean>;
  onIncomingMessage?: (msg: UIMessage & { conversation_id?: string }) => void;
}) {
  const messaging = shallowRef<MessagingInstance | null>(null);
  const viewingConvId = ref('');
  const isPageVisible = ref(
    typeof document !== 'undefined' ? document.visibilityState === 'visible' : true,
  );

  const lastReadIdByConv = reactive<Record<string, string>>({});
  const lastReadTsByConv = reactive<Record<string, number>>({});
  const lastReadSeqByConv = reactive<Record<string, number>>({});
  const liveUnreadByConv = reactive<Record<string, number>>({});
  const baselineTs = ref(Date.now());

  const seenIncomingIds = new Set<string>();
  let scope: EffectScope | null = null;
  let offMessageNew: (() => void) | null = null;
  let startPromise: Promise<void> | null = null;
  let activeUid = '';

  function clearMap(target: Record<string, unknown>): void {
    for (const k of Object.keys(target)) delete target[k];
  }

  function persistCursors(): void {
    if (!activeUid) return;
    saveReadState(activeUid, {
      ids: { ...lastReadIdByConv },
      ts: { ...lastReadTsByConv },
      seq: { ...lastReadSeqByConv },
      baselineTs: baselineTs.value,
    });
  }

  function markConversationRead(
    convId: string,
    explicitMessageId?: string,
    explicitCreatedAt?: string,
  ): void {
    if (!convId || !activeUid) return;
    const inst = messaging.value;
    const msgs = inst?.messagesByConv[convId];
    const latest = msgs && msgs.length > 0 ? msgs[msgs.length - 1] : null;
    const latestSent =
      msgs && msgs.length > 0
        ? [...msgs].reverse().find((m) => m.delivery_status === 'sent') ?? null
        : null;
    const conv = inst?.conversations.value.find(
      (c) => c.conversation_id === convId,
    ) as ConversationWithMeta | undefined;

    const nextId =
      explicitMessageId ||
      (latestSent ? latestSent.message_id : '') ||
      conv?.last_message_id ||
      conv?.last_message?.message_id ||
      '';
    if (nextId) {
      lastReadIdByConv[convId] = nextId;
    }

    const nextSeq = Math.max(
      latestSent?.sequence ?? 0,
      conv?.last_sequence ?? 0,
    );
    if (nextSeq > 0) {
      lastReadSeqByConv[convId] = Math.max(lastReadSeqByConv[convId] ?? 0, nextSeq);
    }

    const explicitMs = explicitCreatedAt ? Date.parse(explicitCreatedAt) : 0;
    const latestMs = latest?.created_at ? Date.parse(latest.created_at) : 0;
    const convTsRaw = conv?.last_message_at || conv?.last_message?.created_at;
    const convMs = convTsRaw ? Date.parse(convTsRaw) : 0;
    lastReadTsByConv[convId] = Math.max(
      Date.now(),
      lastReadTsByConv[convId] ?? 0,
      Number.isNaN(explicitMs) ? 0 : explicitMs,
      Number.isNaN(latestMs) ? 0 : latestMs,
      Number.isNaN(convMs) ? 0 : convMs,
    );

    if (liveUnreadByConv[convId]) {
      liveUnreadByConv[convId] = 0;
    }
    persistCursors();
  }

  function setViewingConversation(convId: string): void {
    viewingConvId.value = convId;
    if (convId && isPageVisible.value && options.isOnMessagesPage.value) {
      markConversationRead(convId);
    }
  }

  function handleIncomingMessage(msg: UIMessage & { conversation_id?: string }): void {
    const inst = messaging.value;
    if (!inst || !activeUid) return;

    const convId = msg.conversation_id;
    if (!convId || !msg.message_id || msg.deleted_at) return;

    if (msg.sender_id === activeUid) {
      markConversationRead(convId, msg.message_id, msg.created_at);
      return;
    }

    if (seenIncomingIds.has(msg.message_id)) return;
    seenIncomingIds.add(msg.message_id);
    if (seenIncomingIds.size > 500) {
      const oldest = seenIncomingIds.values().next().value;
      if (oldest) seenIncomingIds.delete(oldest);
    }

    const activelyViewing =
      isPageVisible.value &&
      options.isOnMessagesPage.value &&
      viewingConvId.value === convId;
    if (activelyViewing) {
      markConversationRead(convId, msg.message_id, msg.created_at);
      return;
    }

    liveUnreadByConv[convId] = (liveUnreadByConv[convId] ?? 0) + 1;

    if (!inst.conversations.value.some((c) => c.conversation_id === convId)) {
      void inst.refreshConversations().catch(() => {});
    }

    if (!options.isOnMessagesPage.value) {
      options.onIncomingMessage?.(msg);
    }
  }

  const grantCache = new Map<string, { url: string; expiresAtMs: number }>();

  async function resolveAttachmentUrl(
    messageId: string,
    attachmentId: string,
    forceRefresh = false,
  ): Promise<string> {
    const inst = messaging.value;
    if (!inst) throw new Error('Messaging not ready');
    const key = `${messageId}:${attachmentId}`;
    const cached = grantCache.get(key);
    if (!forceRefresh && cached && Date.now() < cached.expiresAtMs - 15_000) {
      return cached.url;
    }
    const grant = await inst.client.getAttachmentGrant(messageId, attachmentId);
    if (messaging.value === inst) {
      grantCache.set(key, {
        url: grant.url,
        expiresAtMs: Date.parse(grant.expires_at),
      });
    }
    return grant.url;
  }

  async function sendVoiceMessage(
    convId: string,
    voice: { file: File; durationMs: number; mimeType: string; waveform: number[] },
  ): Promise<void> {
    const inst = messaging.value;
    if (!inst || !convId) return;
    const safeDuration = Math.min(MAX_VOICE_DURATION_MS, Math.max(0, Math.round(voice.durationMs)));
    const attachment = (await uploadVoiceAttachment(
      voice.file,
      {
        durationMs: safeDuration,
        mimeType: voice.mimeType,
        waveform: voice.waveform,
      },
      {
        storageBase: import.meta.env.DEV ? '/storage' : STORAGE_BASE,
        appName: 'zuno',
        getToken: async () => (await options.getOptionalToken()) ?? '',
      },
    )) as Attachment;

    await inst.sendOptimistic(
      convId,
      'file',
      {
        voice: {
          duration_ms: safeDuration,
          mime_type: voice.mimeType,
          waveform: voice.waveform,
        },
      },
      { attachments: [attachment] },
    );
  }

  function teardown(): void {
    grantCache.clear();
    offMessageNew?.();
    offMessageNew = null;
    messaging.value?.destroy();
    scope?.stop();
    scope = null;
    messaging.value = null;
    startPromise = null;
    activeUid = '';
    viewingConvId.value = '';
    seenIncomingIds.clear();
    clearMap(lastReadIdByConv);
    clearMap(lastReadTsByConv);
    clearMap(lastReadSeqByConv);
    clearMap(liveUnreadByConv);
  }

  function setupForUser(uid: string): void {
    teardown();
    activeUid = uid;

    const saved = loadReadState(uid);
    Object.assign(lastReadIdByConv, saved.ids);
    Object.assign(lastReadTsByConv, saved.ts);
    Object.assign(lastReadSeqByConv, saved.seq);
    baselineTs.value = saved.baselineTs;
    persistCursors();

    scope = effectScope(true);
    const inst = scope.run(() =>
      useMessaging({
        baseUrl: MESSAGING_BASE,
        appKey: 'zuno',
        currentUserId: uid,
        getToken: async () => (await options.getOptionalToken()) ?? '',
        getAuthzToken: async (req) => {
          if (req.action === 'direct.create' && req.targetUserId) {
            const res = await options.api.mintMessagingAuthz({
              action: 'direct.create',
              target_user_id: req.targetUserId,
            });
            return res.token;
          }
          if (req.action === 'message.send' && req.conversationId) {
            const conv = messaging.value?.conversations.value.find(
              (c) => c.conversation_id === req.conversationId,
            );
            if (conv?.conversation_type === 'group') return undefined;
            const res = await options.api.mintMessagingAuthz({
              action: 'direct.send',
              conversation_id: req.conversationId,
            });
            return res.token;
          }
          return undefined;
        },
      }),
    );

    if (!inst) return;
    messaging.value = inst;

    offMessageNew = inst.client.on('messageNew', (raw) => {
      handleIncomingMessage(raw as UIMessage & { conversation_id?: string });
    });

    startPromise = inst.start().catch(() => {});
  }

  async function ensureStarted(): Promise<void> {
    if (startPromise) {
      await startPromise;
    }
  }

  const unreadByConv = computed<Record<string, number>>(() => {
    const inst = messaging.value;
    if (!inst || !activeUid) return {};

    const activeViewing =
      isPageVisible.value && options.isOnMessagesPage.value ? viewingConvId.value : '';

    const convIds = new Set<string>();
    for (const c of inst.conversations.value) {
      if (c.conversation_type === 'direct' || c.conversation_type === 'group') {
        convIds.add(c.conversation_id);
      }
    }
    for (const id of Object.keys(liveUnreadByConv)) {
      if ((liveUnreadByConv[id] ?? 0) > 0) convIds.add(id);
    }

    const out: Record<string, number> = {};
    for (const convId of convIds) {
      if (convId === activeViewing) {
        out[convId] = 0;
        continue;
      }

      let fromMsgs = 0;
      const msgs = inst.messagesByConv[convId];
      if (msgs && msgs.length > 0) {
        const lastReadId = lastReadIdByConv[convId];
        if (lastReadId) {
          const idx = msgs.findIndex((m) => m.message_id === lastReadId);
          const tail = idx >= 0 ? msgs.slice(idx + 1) : msgs;
          fromMsgs = tail.filter((m) => m.sender_id !== activeUid && !m.deleted_at).length;
        } else {
          const lastReadTs = lastReadTsByConv[convId] ?? baselineTs.value;
          fromMsgs = msgs.filter((m) => {
            if (m.sender_id === activeUid || m.deleted_at) return false;
            const t = Date.parse(m.created_at);
            return !Number.isNaN(t) && t > lastReadTs;
          }).length;
        }
      }

      let fromConvMeta = 0;
      let fromSeq = 0;
      const conv = inst.conversations.value.find(
        (c) => c.conversation_id === convId,
      ) as ConversationWithMeta | undefined;
      if (conv) {
        const lastReadId = lastReadIdByConv[convId];
        const lastReadTs = lastReadTsByConv[convId] ?? baselineTs.value;
        const lastMsgAt = conv.last_message_at || conv.last_message?.created_at;
        const lastMsgId = conv.last_message_id || conv.last_message?.message_id;
        const lastSenderId = conv.last_sender_id || conv.last_message?.sender_id;
        const lastMsgMs = lastMsgAt ? Date.parse(lastMsgAt) : NaN;
        const hasNewerMeta =
          (!Number.isNaN(lastMsgMs) && lastMsgMs > lastReadTs) ||
          (Boolean(lastMsgId) && Boolean(lastReadId) && lastMsgId !== lastReadId);
        if (hasNewerMeta && lastSenderId !== activeUid && !conv.last_message?.deleted_at) {
          fromConvMeta =
            typeof conv.unread_count === 'number' && conv.unread_count > 0
              ? conv.unread_count
              : 1;
        }

        const readSeq = Math.max(
          lastReadSeqByConv[convId] ?? 0,
          conv.last_read_sequence ?? 0,
        );
        const latestIsMine =
          Boolean(conv.last_message) &&
          conv.last_message!.sender_id === activeUid &&
          conv.last_message!.sequence >= (conv.last_sequence ?? 0);
        fromSeq = latestIsMine ? 0 : Math.max(0, (conv.last_sequence ?? 0) - readSeq);
      }

      const live = liveUnreadByConv[convId] ?? 0;
      const lastReadId = lastReadIdByConv[convId];
      const lastReadFound =
        Boolean(lastReadId) &&
        Boolean(msgs?.some((m) => m.message_id === lastReadId));
      // Loaded history can exclude own/deleted messages; sequence delta is the
      // fallback for conversations that have not been opened yet.
      const count = lastReadFound
        ? Math.max(fromMsgs, live)
        : Math.max(fromMsgs, live, fromConvMeta, fromSeq);
      if (count > 0) out[convId] = count;
    }

    return out;
  });

  const totalUnread = computed(() =>
    Object.values(unreadByConv.value).reduce((sum, n) => sum + (n > 0 ? n : 0), 0),
  );

  function onVisibilityChange(): void {
    isPageVisible.value = document.visibilityState === 'visible';
    if (isPageVisible.value && options.isOnMessagesPage.value && viewingConvId.value) {
      markConversationRead(viewingConvId.value);
    }
  }

  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', onVisibilityChange);
  }

  watch(
    () => options.user.value?.user_id ?? '',
    (uid) => {
      if (uid) setupForUser(uid);
      else teardown();
    },
    { immediate: true },
  );

  watch(
    () => options.isOnMessagesPage.value,
    (onPage) => {
      if (!onPage) {
        viewingConvId.value = '';
      } else if (isPageVisible.value && viewingConvId.value) {
        markConversationRead(viewingConvId.value);
      }
    },
  );

  onBeforeUnmount(() => {
    if (typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', onVisibilityChange);
    }
    teardown();
  });

  return {
    messaging,
    unreadByConv,
    totalUnread,
    ensureStarted,
    setViewingConversation,
    markConversationRead,
    resolveAttachmentUrl,
    sendVoiceMessage,
  };
}

export type ZunoChatController = ReturnType<typeof useZunoChat>;
