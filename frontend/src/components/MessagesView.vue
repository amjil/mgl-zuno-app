<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
import {
  extractVoiceMeta,
  formatVoiceDuration,
  isVoiceAttachment,
  MAX_VOICE_DURATION_MS,
  useVoiceHoldGesture,
  type Attachment,
  type Conversation,
  type MemberRole,
  type UIMessage,
} from '@mgl-messaging';
import type { GroupInfo, GroupQuota, UserProfile, ZunoApiClient } from '../api/zuno';
import type { ZunoChatController } from '../composables/useZunoChat';
import { copyText } from '../utils/clipboard';
import VerticalTextInput from './VerticalTextInput.vue';
import CreateGroupSheet from './CreateGroupSheet.vue';
import GroupMembersSheet from './GroupMembersSheet.vue';
import AvatarInitial from './AvatarInitial.vue';
import VoiceMessageBubble from './VoiceMessageBubble.vue';
import VoiceRecordHud from './VoiceRecordHud.vue';

const AVATAR_PALETTE = ['#2563eb', '#4f46e5', '#0284c7', '#7c3aed', '#0d9488'];

const props = defineProps<{
  api: ZunoApiClient;
  chat: ZunoChatController;
  currentUser: UserProfile;
  initialPeerUserId?: string;
}>();

const emit = defineEmits<{
  openPostById: [postId: string];
  openProfile: [username: string];
  error: [msg: string];
  toast: [text: string, kind?: 'info' | 'error'];
}>();

const activeConvId = ref('');
const convFilter = ref<'all' | 'direct' | 'group'>('all');
const mobileShowChat = ref(false);
const isMobileViewport = ref(
  typeof window !== 'undefined' ? window.innerWidth <= 768 : false,
);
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

const timelineRef = ref<HTMLElement | null>(null);
const composerInputRef = ref<InstanceType<typeof VerticalTextInput> | null>(null);

// Collapse the composer by default on mobile; desktop CSS keeps it expanded
const composerCollapsed = ref(true);
const hasDraft = computed(() => draft.value.trim().length > 0);
const msgApi = computed(() => props.chat.messaging.value);
const unreadByConv = computed(() => props.chat.unreadByConv.value);

const voice = useVoiceHoldGesture({
  maxDurationMs: MAX_VOICE_DURATION_MS,
  disabled: () => !activeConvId.value || sending.value,
  onBeforeStart: () => {
    composerInputRef.value?.hideKeyboard();
  },
  onSend: async (clip) => {
    const convId = activeConvId.value;
    if (!convId) return false;
    sending.value = true;
    try {
      await props.chat.sendVoiceMessage(convId, {
        file: clip.file,
        durationMs: clip.durationMs,
        mimeType: clip.mimeType,
        waveform: clip.waveform,
      });
      await nextTick();
      scrollToLatest(true);
      return true;
    } catch (err) {
      emit('error', err instanceof Error ? err.message : String(err));
      return false;
    } finally {
      sending.value = false;
    }
  },
});

const isVoiceHolding = computed(
  () => voice.gestureMode.value === 'holding' || voice.gestureMode.value === 'cancelling',
);

function voiceAttachmentsOf(msg: UIMessage): Attachment[] {
  return (msg.attachments ?? []).filter((att) => isVoiceAttachment(att));
}

function voiceMetaOf(msg: UIMessage, att: Attachment) {
  return extractVoiceMeta(att, msg.content as Record<string, unknown> | undefined);
}

function collapseComposer(): void {
  voice.cancel();
  composerInputRef.value?.hideKeyboard();
  composerCollapsed.value = true;
}

async function expandComposer(shouldFocus = true): Promise<void> {
  composerCollapsed.value = false;
  if (shouldFocus) {
    await nextTick();
    composerInputRef.value?.focus();
  }
}

function handleMobileBack(): void {
  cancelLongPress();
  closeCtxMenu();
  voice.cancel();
  composerInputRef.value?.hideKeyboard();
  composerCollapsed.value = true;
  mobileShowChat.value = false;
}

function onViewportResize(): void {
  isMobileViewport.value = window.innerWidth <= 768;
}

watch(
  mobileShowChat,
  (open) => {
    if (typeof document !== 'undefined') {
      document.documentElement.classList.toggle('zuno-dm-chat-open', open);
    }
  },
  { immediate: true },
);

watch(
  () => [activeConvId.value, mobileShowChat.value, isMobileViewport.value] as const,
  ([convId, showChat, isMobile]) => {
    const viewing = !isMobile || showChat ? convId : '';
    props.chat.setViewingConversation(viewing);
  },
  { immediate: true },
);

onBeforeUnmount(() => {
  cancelLongPress();
  window.clearTimeout(suppressClickResetTimer);
  window.removeEventListener('keydown', onCtxKeydown);
  window.removeEventListener('resize', onViewportResize);
  props.chat.setViewingConversation('');
  if (typeof document !== 'undefined') {
    document.documentElement.classList.remove('zuno-dm-chat-open');
  }
});

let loadingOlder = false;
let hasMoreOlder = true;
let lastTailMsgId = '';
let lastMsgLen = 0;

const chatConversations = computed(() => {
  const list = msgApi.value?.conversations.value ?? [];
  return list
    .filter((c: Conversation) => {
      if (c.conversation_type !== 'direct' && c.conversation_type !== 'group') return false;
      if (convFilter.value === 'all') return true;
      return c.conversation_type === convFilter.value;
    })
    .sort((a, b) => {
      const ta = a.last_message?.created_at || a.updated_at || '';
      const tb = b.last_message?.created_at || b.updated_at || '';
      return tb.localeCompare(ta);
    });
});

const activeConv = computed<Conversation | null>(
  () =>
    msgApi.value?.conversations.value.find((c) => c.conversation_id === activeConvId.value) ??
    null,
);

const isActiveGroup = computed(() => activeConv.value?.conversation_type === 'group');

const activePeer = computed<UserProfile | null>(() =>
  activeConvId.value && !isActiveGroup.value ? (peerByConv[activeConvId.value] ?? null) : null,
);

const activeMessages = computed<UIMessage[]>(() =>
  activeConvId.value && msgApi.value
    ? (msgApi.value.messagesByConv[activeConvId.value] ?? [])
    : [],
);

const activeMembers = computed(() =>
  activeConvId.value && msgApi.value
    ? (msgApi.value.membersByConv[activeConvId.value] ?? [])
    : [],
);

const activeMyRole = computed<MemberRole | null>(() =>
  activeConvId.value && msgApi.value ? msgApi.value.getMyRole(activeConvId.value) : null,
);

const isActiveGroupCreator = computed(() =>
  Boolean(activeConvId.value && createdGroupsByConv[activeConvId.value]),
);

const connectionState = computed(() => msgApi.value?.connectionState.value ?? 'disconnected');

const CLUSTER_GAP_MS = 5 * 60 * 1000;

interface RenderedMessage {
  msg: UIMessage;
  isMine: boolean;
  showAvatar: boolean;
  showSender: boolean;
  showTime: boolean;
  isGroupedPrev: boolean;
  isGroupedNext: boolean;
}

interface DayGroup {
  key: string;
  label: string;
  items: RenderedMessage[];
}

function canCluster(a: UIMessage, b: UIMessage): boolean {
  if (a.sender_id !== b.sender_id) return false;
  if (a.deleted_at || b.deleted_at) return false;
  const ta = Date.parse(a.created_at);
  const tb = Date.parse(b.created_at);
  if (Number.isNaN(ta) || Number.isNaN(tb)) return false;
  return Math.abs(tb - ta) <= CLUSTER_GAP_MS;
}

function dayKey(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

function formatDayLabel(key: string): string {
  const now = new Date();
  if (key === dayKey(now.toISOString())) return 'ᠥᠨᠥᠳᠥᠷ';
  if (key === dayKey(new Date(now.getTime() - 86_400_000).toISOString())) return 'ᠥᠴᠦᠭᠡᠳᠦᠷ';
  return key;
}

const dayGroups = computed<DayGroup[]>(() => {
  const rawGroups: Array<{ key: string; label: string; msgs: UIMessage[] }> = [];
  let prevDay = '';
  for (const msg of activeMessages.value) {
    const dk = dayKey(msg.created_at);
    if (rawGroups.length === 0 || (dk && dk !== prevDay)) {
      rawGroups.push({
        key: dk || msg.message_id,
        label: dk ? formatDayLabel(dk) : '',
        msgs: [],
      });
    }
    rawGroups[rawGroups.length - 1].msgs.push(msg);
    if (dk) prevDay = dk;
  }

  const myId = props.currentUser.user_id;
  const inGroup = isActiveGroup.value;

  return rawGroups.map((g) => ({
    key: g.key,
    label: g.label,
    items: g.msgs.map((msg, idx) => {
      const prev = idx > 0 ? g.msgs[idx - 1] : null;
      const next = idx < g.msgs.length - 1 ? g.msgs[idx + 1] : null;
      const isMine = msg.sender_id === myId;
      const isGroupedPrev = Boolean(prev && canCluster(prev, msg));
      const isGroupedNext = Boolean(next && canCluster(msg, next));
      return {
        msg,
        isMine,
        // Peer avatars show at the cluster start (top-left); own avatars show at the cluster end (bottom-right)
        showAvatar: isMine ? !isGroupedNext : !isGroupedPrev,
        showSender: inGroup && !isMine && !isGroupedPrev,
        showTime: !isGroupedNext || msg.delivery_status !== 'sent',
        isGroupedPrev,
        isGroupedNext,
      };
    }),
  }));
});

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

function avatarColor(id: string): string {
  let h = 0;
  for (let i = 0; i < id.length; i++) h = (h * 31 + id.charCodeAt(i)) >>> 0;
  return AVATAR_PALETTE[h % AVATAR_PALETTE.length];
}

function formatTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? '' : d.toTimeString().slice(0, 5);
}

function senderProfile(userId: string): UserProfile | null {
  return usersById[userId] ?? null;
}

function senderLabel(userId: string): string {
  const u = usersById[userId];
  return u?.display_name || u?.username || userId.slice(0, 8);
}

function scrollToLatest(smooth = false): void {
  const el = timelineRef.value;
  if (!el) return;
  if (smooth) {
    el.scrollTo({ left: el.scrollWidth, behavior: 'smooth' });
  } else {
    el.scrollLeft = el.scrollWidth;
  }
}

async function handleTimelineScroll(): Promise<void> {
  cancelLongPress();
  if (ctxMenu.value) closeCtxMenu();
  const el = timelineRef.value;
  const convId = activeConvId.value;
  const m = msgApi.value;
  if (!el || !convId || !m || loadingOlder || !hasMoreOlder) return;
  if (el.scrollLeft < 80 && activeMessages.value.length > 0) {
    loadingOlder = true;
    const prevWidth = el.scrollWidth;
    const prevLeft = el.scrollLeft;
    try {
      const more = await m.loadOlderMessages(convId, 50);
      if (activeConvId.value !== convId) return;
      hasMoreOlder = more;
      await nextTick();
      if (activeConvId.value !== convId) return;
      el.scrollLeft = prevLeft + (el.scrollWidth - prevWidth);
    } finally {
      loadingOlder = false;
    }
  }
}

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
  const m = msgApi.value;
  if (!m || conv.conversation_type !== 'direct' || peerByConv[conv.conversation_id]) return;
  try {
    const members = await m.loadMembers(conv.conversation_id);
    const other = members.find((item) => item.user_id !== props.currentUser.user_id);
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

function shouldShowPeerHandle(conv: Conversation): boolean {
  if (conv.conversation_type !== 'direct') return false;
  const peer = peerByConv[conv.conversation_id];
  if (!peer?.username) return false;
  const display = (peer.display_name || '').trim().toLowerCase();
  return Boolean(display && display !== peer.username.trim().toLowerCase());
}

function formatConvTime(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const now = new Date();
  if (d.toDateString() === now.toDateString()) {
    return d.toTimeString().slice(0, 5);
  }
  return `${d.getMonth() + 1}/${d.getDate()}`;
}

function conversationPreview(conv: Conversation): string {
  const list = msgApi.value?.messagesByConv[conv.conversation_id];
  const last = list && list.length > 0 ? list[list.length - 1] : null;
  if (last) {
    if (last.deleted_at) return '〈 ᠪᠤᠴᠠᠭᠠᠭᠳᠠᠪᠠ 〉';
    const voices = voiceAttachmentsOf(last);
    if (voices.length > 0) {
      const meta = voiceMetaOf(last, voices[0]);
      return meta.durationMs > 0 ? `🎙 ${formatVoiceDuration(meta.durationMs)}` : '🎙';
    }
    const shared = parseSharedPost(last);
    if (shared) return `↗ ${shared.excerpt || shared.author}`;
    const text = String(last.content?.text || '').replace(/[\r\n\t]+/g, ' ').trim();
    return text ? Array.from(text).slice(0, 32).join('') : '';
  }

  const lm = conv.last_message;
  if (!lm) return '';
  if (lm.deleted_at) return '〈 ᠪᠤᠴᠠᠭᠠᠭᠳᠠᠪᠠ 〉';
  if (lm.is_voice) {
    return lm.voice_duration_ms && lm.voice_duration_ms > 0
      ? `🎙 ${formatVoiceDuration(lm.voice_duration_ms)}`
      : '🎙';
  }
  if (lm.message_type === 'shared_post') {
    return lm.preview ? `↗ ${Array.from(lm.preview).slice(0, 32).join('')}` : '↗';
  }
  if (lm.preview) {
    return Array.from(lm.preview).slice(0, 32).join('');
  }
  if (lm.message_type === 'image') return '🖼';
  if (lm.message_type === 'file') return '📎';
  return '';
}

async function selectConversation(convId: string, openOnMobile = true): Promise<void> {
  cancelLongPress();
  closeCtxMenu();
  const m = msgApi.value;
  if (!m) return;
  if (convId !== activeConvId.value) {
    voice.cancel();
    composerInputRef.value?.hideKeyboard();
    composerCollapsed.value = true;
  }
  activeConvId.value = convId;
  hasMoreOlder = true;
  membersOpen.value = false;
  if (openOnMobile) mobileShowChat.value = true;
  await m.openConversation(convId, 50);
  if (!isMobileViewport.value || mobileShowChat.value) {
    props.chat.markConversationRead(convId);
  }
  const conv = m.conversations.value.find((c) => c.conversation_id === convId);
  if (conv?.conversation_type === 'group') {
    const list = await m.loadMembers(convId).catch(() => []);
    for (const item of list) void ensureUserProfile(item.user_id);
  }
  await nextTick();
  scrollToLatest(false);
}

async function openDirectWithUser(targetUserId: string): Promise<void> {
  const m = msgApi.value;
  if (!m) return;
  try {
    const res = await m.client.createDirect(targetUserId, 'shared');
    await m.refreshConversations();
    const peer = await ensureUserProfile(targetUserId);
    if (peer) peerByConv[res.conversation_id] = peer;
    await selectConversation(res.conversation_id, true);
  } catch (err) {
    emit('error', err instanceof Error ? err.message : String(err));
  }
}

async function handleGroupCreated(created: GroupInfo): Promise<void> {
  const m = msgApi.value;
  createGroupOpen.value = false;
  if (m) await Promise.all([m.refreshConversations(), refreshGroupMeta()]);
  await selectConversation(created.conversation_id, true);
}

async function handleOpenMembers(): Promise<void> {
  const m = msgApi.value;
  if (!m || !activeConvId.value || !isActiveGroup.value) return;
  membersOpen.value = true;
  const list = await m.loadMembers(activeConvId.value).catch(() => []);
  for (const item of list) void ensureUserProfile(item.user_id);
}

async function handleAddMembers(userIds: string[]): Promise<void> {
  const m = msgApi.value;
  if (!m || !activeConvId.value) return;
  await m.addMembers(activeConvId.value, userIds);
  for (const uid of userIds) void ensureUserProfile(uid);
}

async function handleRemoveMember(userId: string): Promise<void> {
  const m = msgApi.value;
  if (!m || !activeConvId.value) return;
  await m.removeMember(activeConvId.value, userId);
}

async function handleUpdateRole(userId: string, role: MemberRole): Promise<void> {
  const m = msgApi.value;
  if (!m || !activeConvId.value) return;
  await m.updateMemberRole(activeConvId.value, userId, role);
}

async function handleLeaveGroup(): Promise<void> {
  const m = msgApi.value;
  if (!m || !activeConvId.value) return;
  const leavingId = activeConvId.value;
  await m.leaveConversation(leavingId);
  const nextId =
    chatConversations.value.find((c) => c.conversation_id !== leavingId)?.conversation_id ?? '';
  if (nextId) await selectConversation(nextId, false);
  else {
    activeConvId.value = '';
    mobileShowChat.value = false;
  }
}

async function handleDissolveGroup(): Promise<void> {
  const m = msgApi.value;
  if (!m || !activeConvId.value) return;
  const targetId = activeConvId.value;
  await props.api.dissolveGroup(targetId);
  await Promise.all([m.refreshConversations(), refreshGroupMeta()]);
  const nextId = chatConversations.value[0]?.conversation_id ?? '';
  if (nextId) await selectConversation(nextId, false);
  else {
    activeConvId.value = '';
    mobileShowChat.value = false;
  }
}

watch(activeConv, (conv) => {
  if (!conv) voice.cancel();
});

async function handleSend(): Promise<void> {
  if (voice.isActive.value) {
    await voice.sendLockedOrPreview();
    return;
  }
  const m = msgApi.value;
  await composerInputRef.value?.commitPending();
  const text = draft.value.trim();
  if (!m || !activeConvId.value || !text || sending.value) return;
  sending.value = true;
  try {
    await m.sendText(activeConvId.value, text);
    draft.value = '';
    await nextTick();
    scrollToLatest(true);
  } catch (err) {
    emit('error', err instanceof Error ? err.message : String(err));
  } finally {
    sending.value = false;
  }
}

function handleRetry(clientMessageId: string): void {
  void msgApi.value?.retryMessage(clientMessageId);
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

const RECALL_WINDOW_MS = 2 * 60 * 1000;
const LONG_PRESS_MS = 450;
const LONG_PRESS_MOVE_PX = 8;

interface MsgContextMenuState {
  msg: UIMessage;
  x: number;
  y: number;
  openedAt: number;
}

const ctxMenu = ref<MsgContextMenuState | null>(null);
const ctxMenuRef = ref<HTMLElement | null>(null);
const ctxMenuStyle = ref<Record<string, string>>({});
const recallBusy = ref(false);

let lpTimer = 0;
let lpPointerId: number | null = null;
let lpStartX = 0;
let lpStartY = 0;
let suppressNextClick = false;
let suppressClickResetTimer = 0;

function extractCopyableText(msg: UIMessage): string {
  if (msg.deleted_at || voiceAttachmentsOf(msg).length > 0) return '';
  const shared = parseSharedPost(msg);
  if (shared) return shared.excerpt.trim();
  return String(msg.content?.text || '').trim();
}

function canRecallMessage(msg: UIMessage, nowMs: number): boolean {
  if (msg.sender_id !== props.currentUser.user_id) return false;
  if (msg.deleted_at || msg.delivery_status !== 'sent') return false;
  if (!msg.message_id || msg.message_id.startsWith('local:')) return false;
  const createdMs = Date.parse(msg.created_at);
  if (Number.isNaN(createdMs)) return false;
  return nowMs - createdMs <= RECALL_WINDOW_MS;
}

const ctxCopyText = computed(() => (ctxMenu.value ? extractCopyableText(ctxMenu.value.msg) : ''));
const ctxCanRecall = computed(() =>
  ctxMenu.value ? canRecallMessage(ctxMenu.value.msg, ctxMenu.value.openedAt) : false,
);

function cancelLongPress(): void {
  window.clearTimeout(lpTimer);
  lpTimer = 0;
  lpPointerId = null;
}

function closeCtxMenu(): void {
  ctxMenu.value = null;
}

async function openCtxMenu(msg: UIMessage, clientX: number, clientY: number): Promise<void> {
  const nowMs = Date.now();
  const hasCopy = Boolean(extractCopyableText(msg));
  const hasRecall = canRecallMessage(msg, nowMs);
  if (!hasCopy && !hasRecall) return;

  ctxMenu.value = { msg, x: clientX, y: clientY, openedAt: nowMs };
  ctxMenuStyle.value = { left: `${Math.round(clientX)}px`, top: `${Math.round(clientY)}px` };

  await nextTick();
  const el = ctxMenuRef.value;
  if (!el || !ctxMenu.value) return;
  const rect = el.getBoundingClientRect();
  const vw = window.visualViewport?.width ?? window.innerWidth;
  const vh = window.visualViewport?.height ?? window.innerHeight;
  const pad = 12;
  const left = Math.max(pad, Math.min(vw - rect.width - pad, clientX - rect.width / 2));
  const top = Math.max(pad, Math.min(vh - rect.height - pad, clientY - rect.height - 10));
  ctxMenuStyle.value = {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
  };
}

function onCardPointerDown(e: PointerEvent, msg: UIMessage): void {
  if (e.pointerType === 'mouse' || msg.deleted_at) return;
  const target = e.target as HTMLElement | null;
  if (target?.closest('.mgl-voice-play, .mgl-voice-speed, .mgl-voice-wave, .zuno-dm-sender')) return;

  const nowMs = Date.now();
  if (!extractCopyableText(msg) && !canRecallMessage(msg, nowMs)) return;

  cancelLongPress();
  lpPointerId = e.pointerId;
  lpStartX = e.clientX;
  lpStartY = e.clientY;

  lpTimer = window.setTimeout(() => {
    lpTimer = 0;
    lpPointerId = null;
    suppressNextClick = true;
    window.clearTimeout(suppressClickResetTimer);
    suppressClickResetTimer = window.setTimeout(() => {
      suppressNextClick = false;
    }, 500);
    try {
      navigator.vibrate?.(12);
    } catch {
      // Ignore unsupported devices
    }
    void openCtxMenu(msg, lpStartX, lpStartY);
  }, LONG_PRESS_MS);
}

function onCardPointerMove(e: PointerEvent): void {
  if (!lpTimer || lpPointerId !== e.pointerId) return;
  if (Math.hypot(e.clientX - lpStartX, e.clientY - lpStartY) > LONG_PRESS_MOVE_PX) {
    cancelLongPress();
  }
}

function onCardPointerEnd(e: PointerEvent): void {
  if (lpPointerId === e.pointerId) {
    cancelLongPress();
  }
}

function onCardClickCapture(e: MouseEvent): void {
  if (!suppressNextClick) return;
  suppressNextClick = false;
  window.clearTimeout(suppressClickResetTimer);
  e.preventDefault();
  e.stopPropagation();
}

function onCardContextMenu(e: MouseEvent, msg: UIMessage): void {
  if (msg.deleted_at) return;
  const nowMs = Date.now();
  if (!extractCopyableText(msg) && !canRecallMessage(msg, nowMs)) return;
  e.preventDefault();
  cancelLongPress();
  if (ctxMenu.value?.msg.message_id === msg.message_id) return;
  void openCtxMenu(msg, e.clientX, e.clientY);
}

async function handleCtxCopy(): Promise<void> {
  const text = ctxCopyText.value;
  closeCtxMenu();
  if (!text) return;
  try {
    await copyText(text);
    emit('toast', 'ᠬᠠᠭᠤᠯᠠᠭᠳᠠᠪᠠ');
  } catch (err) {
    emit('error', err instanceof Error ? err.message : String(err));
  }
}

async function handleCtxRecall(): Promise<void> {
  const target = ctxMenu.value?.msg;
  const convId = activeConvId.value;
  const m = msgApi.value;
  if (!target || !convId || !m || recallBusy.value) return;

  recallBusy.value = true;
  try {
    await m.recallMessage(convId, target.message_id);
    closeCtxMenu();
    emit('toast', 'ᠪᠤᠴᠠᠭᠠᠭᠳᠠᠪᠠ');
  } catch (err) {
    closeCtxMenu();
    emit('error', err instanceof Error ? err.message : String(err));
  } finally {
    recallBusy.value = false;
  }
}

function onCtxKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape' && ctxMenu.value) {
    closeCtxMenu();
  }
}

watch(
  () => msgApi.value?.conversations.value ?? [],
  (list) => {
    for (const c of list) void resolveConversationPeer(c);
  },
  { immediate: true },
);

watch(
  () => [
    activeMessages.value.length,
    activeMessages.value[activeMessages.value.length - 1]?.message_id ?? '',
  ] as const,
  async ([nextLen, nextTail]) => {
    const prevLen = lastMsgLen;
    const prevTail = lastTailMsgId;
    lastMsgLen = nextLen;
    lastTailMsgId = nextTail;

    for (const item of activeMessages.value) {
      if (item.sender_id && !usersById[item.sender_id]) {
        void ensureUserProfile(item.sender_id);
      }
    }

    if (activeConvId.value && (!isMobileViewport.value || mobileShowChat.value)) {
      props.chat.markConversationRead(activeConvId.value);
    }

    const el = timelineRef.value;
    if (!el || nextLen === 0) return;
    if (prevLen === 0 || !prevTail) {
      await nextTick();
      scrollToLatest(false);
      return;
    }
    if (nextTail === prevTail) return;

    const newest = activeMessages.value[nextLen - 1];
    const nearEnd = el.scrollWidth - (el.scrollLeft + el.clientWidth) < 260;
    if (nearEnd || newest?.sender_id === props.currentUser.user_id) {
      await nextTick();
      scrollToLatest(true);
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
  window.addEventListener('keydown', onCtxKeydown);
  window.addEventListener('resize', onViewportResize);
  await Promise.all([props.chat.ensureStarted(), refreshGroupMeta()]);
  if (props.initialPeerUserId) {
    await openDirectWithUser(props.initialPeerUserId);
  } else if (chatConversations.value.length > 0 && !isMobileViewport.value) {
    await selectConversation(chatConversations.value[0].conversation_id, false);
  }
});
</script>

<template>
  <div class="zuno-dm-shell" :class="{ 'is-mobile-chat': mobileShowChat }">
    <!-- Pane 1: Fixed Left Conversation Sidebar -->
    <aside class="zuno-dm-sidebar" aria-label="Conversations">
      <div class="zuno-dm-filter-rail" role="tablist">
        <button
          type="button"
          role="tab"
          class="zuno-tab-btn mn-text"
          :class="{ active: convFilter === 'all' }"
          @click="convFilter = 'all'"
        >
          ᠪᠦᠭᠦᠳᠡ
        </button>
        <button
          type="button"
          role="tab"
          class="zuno-tab-btn mn-text"
          :class="{ active: convFilter === 'direct' }"
          @click="convFilter = 'direct'"
        >
          ᠵᠤᠷᠪᠤᠰ
        </button>
        <button
          type="button"
          role="tab"
          class="zuno-tab-btn mn-text"
          :class="{ active: convFilter === 'group' }"
          @click="convFilter = 'group'"
        >
          ᠪᠦᠯᠦᠭ
        </button>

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

      <div class="zuno-dm-conv-scroll" data-mn-scroll-x>
        <div v-if="chatConversations.length === 0" class="zuno-dm-sidebar-empty mn-text">
          ᠵᠤᠷᠪᠤᠰ ᠦᠭᠡᠢ
        </div>

        <button
          v-for="conv in chatConversations"
          :key="conv.conversation_id"
          type="button"
          class="zuno-dm-item"
          :class="{
            active: !isMobileViewport && conv.conversation_id === activeConvId,
            unread: (unreadByConv[conv.conversation_id] ?? 0) > 0,
          }"
          @click="selectConversation(conv.conversation_id, true)"
        >
          <div class="zuno-dm-item-head">
            <span
              class="zuno-dm-item-avatar"
              :style="{
                background:
                  conv.conversation_type === 'direct' && peerByConv[conv.conversation_id]?.avatar_url
                    ? 'transparent'
                    : avatarColor(
                        (conv.conversation_type === 'direct' && peerByConv[conv.conversation_id]?.user_id) ||
                          conv.conversation_id,
                      ),
              }"
            >
              <img
                v-if="conv.conversation_type === 'direct' && peerByConv[conv.conversation_id]?.avatar_url"
                :src="peerByConv[conv.conversation_id].avatar_url"
                alt=""
              />
              <AvatarInitial v-else :name="conversationLabel(conv)" />
            </span>

            <span v-if="conv.conversation_type === 'group'" class="zuno-ext-badge">GRP</span>

            <span
              class="zuno-dm-item-name"
              :class="isMongolian(conversationLabel(conv)) ? 'mn-text' : 'is-sideways'"
            >
              {{ conversationLabel(conv) }}
            </span>

            <span
              v-if="shouldShowPeerHandle(conv)"
              class="zuno-post-handle"
              :class="{ 'mn-text is-mn-handle': isMongolian(peerByConv[conv.conversation_id].username) }"
            >
              @{{ peerByConv[conv.conversation_id].username }}
            </span>

            <div class="zuno-dm-item-foot">
              <span
                v-if="(unreadByConv[conv.conversation_id] ?? 0) > 0"
                class="zuno-dm-unread-badge"
              >
                {{ unreadByConv[conv.conversation_id] > 99 ? '99+' : unreadByConv[conv.conversation_id] }}
              </span>
              <time
                class="zuno-dm-item-time"
                :datetime="conv.last_message?.created_at || conv.updated_at"
              >
                {{ formatConvTime(conv.last_message?.created_at || conv.updated_at) }}
              </time>
            </div>
          </div>

          <p
            v-if="conversationPreview(conv)"
            class="zuno-dm-item-preview"
            :class="isMongolian(conversationPreview(conv)) ? 'mn-text' : 'is-sideways'"
          >
            {{ conversationPreview(conv) }}
          </p>
        </button>
      </div>
    </aside>

    <!-- Pane 2 & 3: Active Chat Workspace (Vertical Header + Scrollable Timeline + Right-Docked Composer) -->
    <section class="zuno-dm-main">
      <template v-if="activeConv">
        <!-- Only floating back button on the mobile chat page, top-left -->
        <button
          type="button"
          class="zuno-dm-float-back"
          aria-label="Back to conversations"
          title="ᠪᠤᠴᠠᠬᠤ"
          @click="handleMobileBack"
        >
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="15 18 9 12 15 6" />
          </svg>
        </button>

        <!-- Compact group-members entry, bottom-left, group chats only -->
        <button
          v-if="isActiveGroup"
          type="button"
          class="zuno-dm-float-members"
          :title="`Members (${activeMembers.length})`"
          @click="handleOpenMembers"
        >
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" />
            <circle cx="9" cy="7" r="4" />
          </svg>
          <span>{{ activeMembers.length }}</span>
        </button>

        <!-- Vertical Chat Header Bar -->
        <header class="zuno-dm-chat-bar">
          <button
            type="button"
            class="zuno-icon-btn zuno-dm-back-btn"
            aria-label="Back to conversations"
            @click="handleMobileBack"
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="15 18 9 12 15 6" />
            </svg>
          </button>

          <span
            class="zuno-dm-conn-dot"
            :class="connectionState"
            :title="connectionState"
          />

          <button
            v-if="activePeer"
            type="button"
            class="zuno-dm-peer-btn"
            @click="emit('openProfile', activePeer.username)"
          >
            <span
              class="zuno-dm-item-avatar"
              :style="{ background: activePeer.avatar_url ? 'transparent' : avatarColor(activePeer.user_id) }"
            >
              <img v-if="activePeer.avatar_url" :src="activePeer.avatar_url" alt="" />
              <AvatarInitial v-else :name="activePeer.display_name || activePeer.username" />
            </span>
            <span
              class="zuno-dm-chat-title"
              :class="isMongolian(activePeer.display_name || activePeer.username) ? 'mn-text' : 'is-sideways'"
            >
              {{ activePeer.display_name || activePeer.username }}
            </span>
            <span
              class="zuno-post-handle"
              :class="{ 'mn-text is-mn-handle': isMongolian(activePeer.username) }"
            >
              @{{ activePeer.username }}
            </span>
          </button>

          <div v-else class="zuno-dm-peer-btn">
            <span v-if="isActiveGroup" class="zuno-ext-badge">GRP</span>
            <span
              class="zuno-dm-chat-title"
              :class="isMongolian(conversationLabel(activeConv)) ? 'mn-text' : 'is-sideways'"
            >
              {{ conversationLabel(activeConv) }}
            </span>
          </div>

          <button
            v-if="isActiveGroup"
            type="button"
            class="zuno-icon-btn bordered zuno-dm-members-btn"
            :title="`Members (${activeMembers.length})`"
            @click="handleOpenMembers"
          >
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2" />
              <circle cx="9" cy="7" r="4" />
              <path d="M23 21v-2a4 4 0 0 0-3-3.87" />
              <path d="M16 3.13a4 4 0 0 1 0 7.75" />
            </svg>
            <span>{{ activeMembers.length }}</span>
          </button>
        </header>

        <!-- Middle Independent Horizontal-Scrolling Message Timeline -->
        <div
          ref="timelineRef"
          class="mn-surface zuno-stream zuno-dm-timeline"
          data-mn-drag
          data-mn-scroll-x
          @scroll.passive="handleTimelineScroll"
        >
          <div class="mn-surface-inner mn-columns zuno-dm-timeline-inner">
            <div v-if="activeMessages.length === 0" class="zuno-empty-card mn-text">
              ᠶᠠᠷᠢᠯᠴᠠᠭ᠎ᠠ ᠡᠬᠢᠯᠡᠭᠦᠯᠬᠦ
            </div>

            <section v-for="group in dayGroups" :key="group.key" class="zuno-dm-day-group">
              <div v-if="group.label" class="zuno-dm-date-divider" role="separator">
                <span
                  class="zuno-dm-date-pill"
                  :class="isMongolian(group.label) ? 'mn-text' : 'is-sideways'"
                >
                  {{ group.label }}
                </span>
              </div>

              <article
                v-for="item in group.items"
                :key="item.msg.message_id"
                class="zuno-dm-msg"
                :class="{
                  'is-mine': item.isMine,
                  'is-grouped-prev': item.isGroupedPrev,
                  'has-tail': item.showAvatar,
                  'is-bare':
                    !item.msg.deleted_at &&
                    (voiceAttachmentsOf(item.msg).length > 0 ||
                      Boolean(parseSharedPost(item.msg))),
                  'is-recalled': Boolean(item.msg.deleted_at),
                }"
              >
                <div class="zuno-dm-avatar-slot">
                  <button
                    v-if="item.showAvatar"
                    type="button"
                    class="zuno-dm-msg-avatar"
                    :style="{
                      background: senderProfile(item.msg.sender_id)?.avatar_url
                        ? 'transparent'
                        : avatarColor(item.msg.sender_id),
                    }"
                    @click="
                      senderProfile(item.msg.sender_id)?.username &&
                        emit('openProfile', senderProfile(item.msg.sender_id)!.username)
                    "
                  >
                    <img
                      v-if="senderProfile(item.msg.sender_id)?.avatar_url"
                      :src="senderProfile(item.msg.sender_id)!.avatar_url"
                      alt=""
                    />
                    <AvatarInitial v-else :name="senderLabel(item.msg.sender_id)" />
                  </button>
                </div>

                <div
                  class="zuno-dm-card"
                  :class="{ 'is-menu-target': ctxMenu?.msg.message_id === item.msg.message_id }"
                  @pointerdown="onCardPointerDown($event, item.msg)"
                  @pointermove="onCardPointerMove"
                  @pointerup="onCardPointerEnd"
                  @pointercancel="onCardPointerEnd"
                  @click.capture="onCardClickCapture"
                  @contextmenu="onCardContextMenu($event, item.msg)"
                >
                  <!-- In group chats, show a lightweight sender-name column at the peer cluster start without affecting bubble edge alignment -->
                  <button
                    v-if="item.showSender"
                    type="button"
                    class="zuno-dm-sender"
                    :class="isMongolian(senderLabel(item.msg.sender_id)) ? 'mn-text' : 'is-sideways'"
                    @click="
                      senderProfile(item.msg.sender_id)?.username &&
                        emit('openProfile', senderProfile(item.msg.sender_id)!.username)
                    "
                  >
                    {{ senderLabel(item.msg.sender_id) }}
                  </button>

                  <p v-if="item.msg.deleted_at" class="zuno-dm-recalled mn-text">
                    〈 ᠪᠤᠴᠠᠭᠠᠭᠳᠠᠪᠠ 〉
                  </p>
                  <div
                    v-else-if="parseSharedPost(item.msg)"
                    class="zuno-quote-card"
                    @click="emit('openPostById', parseSharedPost(item.msg)!.postId)"
                  >
                    <span class="zuno-quote-author mn-text">
                      ↗ {{ parseSharedPost(item.msg)!.author }}
                    </span>
                    <p class="zuno-quote-text mn-text">{{ parseSharedPost(item.msg)!.excerpt }}</p>
                  </div>
                  <template v-else-if="voiceAttachmentsOf(item.msg).length > 0">
                    <VoiceMessageBubble
                      v-for="att in voiceAttachmentsOf(item.msg)"
                      :key="att.attachment_id || att.storage_file_id"
                      :message-id="item.msg.message_id"
                      :attachment-id="att.attachment_id"
                      :duration-ms="voiceMetaOf(item.msg, att).durationMs"
                      :waveform="voiceMetaOf(item.msg, att).waveform"
                      :is-mine="item.isMine"
                      :sending="item.msg.delivery_status !== 'sent' || !att.attachment_id"
                      :resolve-url="chat.resolveAttachmentUrl"
                    />
                  </template>
                  <p
                    v-else
                    class="zuno-dm-text"
                    :class="
                      isMongolian(String(item.msg.content?.text || ''))
                        ? 'mn-text'
                        : 'is-non-mongolian'
                    "
                  >
                    {{ String(item.msg.content?.text || '') }}
                  </p>
                </div>

                <div v-if="item.showTime" class="zuno-dm-meta">
                  <time class="zuno-dm-time" :datetime="item.msg.created_at">
                    {{ formatTime(item.msg.created_at) }}
                  </time>
                  <span
                    v-if="
                      item.msg.delivery_status === 'queued' ||
                      item.msg.delivery_status === 'sending'
                    "
                    class="zuno-dm-pending"
                  >
                    …
                  </span>
                  <button
                    v-else-if="item.msg.delivery_status === 'failed' && item.msg.client_message_id"
                    type="button"
                    class="zuno-icon-btn bordered zuno-dm-retry"
                    @click="handleRetry(item.msg.client_message_id)"
                  >
                    Retry
                  </button>
                </div>
              </article>
            </section>
          </div>
        </div>

        <!-- Fixed Right-Docked Vertical Composer -->
        <section
          class="zuno-dm-composer"
          :class="{ 'is-collapsed': composerCollapsed }"
        >
          <VerticalTextInput
            ref="composerInputRef"
            v-model="draft"
            :disabled="sending"
            :multiline="true"
            :placeholder="isActiveGroup ? 'ᠪᠦᠯᠦᠭ ᠲᠦ ᠪᠢᠴᠢᠬᠦ…' : 'ᠵᠤᠷᠪᠤᠰ ᠪᠢᠴᠢᠬᠦ…'"
            @submit="handleSend"
          />

          <div class="zuno-dm-composer-actions">
            <button
              type="button"
              class="zuno-dm-composer-collapse-btn"
              aria-label="Collapse composer"
              title="ᠬᠤᠷᠢᠶᠠᠬᠤ (Collapse)"
              @mousedown.prevent
              @click="collapseComposer"
            >
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                <polyline points="13 17 18 12 13 7" />
                <polyline points="6 17 11 12 6 7" />
              </svg>
            </button>

            <button
              type="button"
              class="zuno-icon-btn bordered zuno-dm-voice-btn mgl-voice-hold-btn"
              :class="{ 'is-holding': isVoiceHolding }"
              :disabled="sending"
              :title="voice.recorder.supported.value ? 'Hold to talk (max 60s)' : 'Voice recording unavailable'"
              @mousedown.prevent
              @contextmenu.prevent
              @touchstart.stop
              @pointerdown="voice.onTriggerPointerDown"
              @pointermove="voice.onTriggerPointerMove"
              @pointerup="voice.onTriggerPointerUp"
              @pointercancel="voice.onTriggerPointerCancel"
              @lostpointercapture="voice.onTriggerPointerCancel"
              @click="voice.onTriggerClick"
            >
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M12 1a3 3 0 0 0-3 3v8a3 3 0 0 0 6 0V4a3 3 0 0 0-3-3z" />
                <path d="M19 10v2a7 7 0 0 1-14 0v-2" />
                <line x1="12" y1="19" x2="12" y2="23" />
                <line x1="8" y1="23" x2="16" y2="23" />
              </svg>
            </button>

            <button
              type="button"
              class="zuno-vbtn primary mn-text"
              :disabled="sending || !draft.trim()"
              @mousedown.prevent
              @click="handleSend"
            >
              {{ sending ? '…' : 'ᠢᠯᠡᠭᠡᠬᠦ' }}
            </button>
          </div>
        </section>

        <!-- Quick hold-to-talk button stacked above the mobile expand button -->
        <button
          v-if="composerCollapsed && voice.recorder.supported.value"
          type="button"
          class="mgl-voice-quick-fab mgl-voice-hold-btn"
          :class="{ 'is-holding': isVoiceHolding }"
          aria-label="Hold to record voice message"
          title="ᠳᠠᠷᠤᠵᠤ ᠶᠠᠷᠢᠬᠤ (60s)"
          @contextmenu.prevent
          @touchstart.stop
          @pointerdown="voice.onTriggerPointerDown"
          @pointermove="voice.onTriggerPointerMove"
          @pointerup="voice.onTriggerPointerUp"
          @pointercancel="voice.onTriggerPointerCancel"
          @lostpointercapture="voice.onTriggerPointerCancel"
          @click="voice.onTriggerClick"
        >
          <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 1a3 3 0 0 0-3 3v8a3 3 0 0 0 6 0V4a3 3 0 0 0-3-3z" />
            <path d="M19 10v2a7 7 0 0 1-14 0v-2" />
            <line x1="12" y1="19" x2="12" y2="23" />
            <line x1="8" y1="23" x2="16" y2="23" />
          </svg>
        </button>

        <!-- Floating expand button at the bottom-right when the mobile composer is collapsed -->
        <button
          v-if="composerCollapsed"
          type="button"
          class="zuno-dm-composer-fab"
          aria-label="Open composer"
          title="ᠵᠤᠷᠪᠤᠰ ᠪᠢᠴᠢᠬᠦ"
          @click="expandComposer(true)"
        >
          <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 20h9" />
            <path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
          </svg>
          <span v-if="hasDraft" class="zuno-dm-composer-fab__dot" aria-hidden="true" />
        </button>
      </template>

      <div v-else class="zuno-dm-empty-stage">
        <div class="zuno-empty-card mn-text">
          ᠶᠠᠷᠢᠯᠴᠠᠭ᠎ᠠ ᠰᠣᠩᠭᠣᠬᠤ
        </div>
      </div>
    </section>
  </div>

  <VoiceRecordHud
    :mode="voice.gestureMode.value"
    :elapsed-ms="voice.recorder.elapsedMs.value"
    :max-duration-ms="voice.recorder.maxDurationMs"
    :remaining-sec="voice.recorder.remainingSec.value"
    :is-near-limit="voice.isNearLimit.value"
    :bars="voice.gestureMode.value === 'preview' ? (voice.recorder.recording.value?.waveform ?? []) : voice.recorder.liveBars.value"
    :preview-playing="voice.recorder.previewPlaying.value"
    :cancel-progress="voice.cancelProgress.value"
    :lock-progress="voice.lockProgress.value"
    :sending="voice.sending.value"
    :hint="voice.hint.value"
    @cancel="voice.cancel"
    @stop-to-preview="voice.stopToPreview"
    @toggle-preview="voice.recorder.togglePreview"
    @send="voice.sendLockedOrPreview"
  />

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

    <div
      v-if="ctxMenu"
      class="zuno-dm-ctx-backdrop"
      @click="closeCtxMenu"
      @contextmenu.prevent="closeCtxMenu"
    >
      <div
        ref="ctxMenuRef"
        class="zuno-dm-ctx-menu"
        :style="ctxMenuStyle"
        role="menu"
        aria-label="Message actions"
        @click.stop
      >
        <button
          v-if="ctxCopyText"
          type="button"
          role="menuitem"
          class="zuno-dm-ctx-item"
          :disabled="recallBusy"
          @click="handleCtxCopy"
        >
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
            <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
          </svg>
          <span class="mn-text">ᠬᠠᠭᠤᠯᠬᠤ</span>
        </button>

        <button
          v-if="ctxCanRecall"
          type="button"
          role="menuitem"
          class="zuno-dm-ctx-item is-danger"
          :disabled="recallBusy"
          @click="handleCtxRecall"
        >
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="9 14 4 9 9 4" />
            <path d="M20 20v-7a4 4 0 0 0-4-4H4" />
          </svg>
          <span class="mn-text">{{ recallBusy ? '…' : 'ᠪᠤᠴᠠᠭᠠᠬᠤ' }}</span>
        </button>
      </div>
    </div>
  </Teleport>
</template>
