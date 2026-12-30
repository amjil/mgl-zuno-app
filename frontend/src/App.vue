<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useWebPush } from './composables/useWebPush';
import { useAuth } from './composables/useAuth';
import { useNotifications } from './composables/useNotifications';
import { useZunoChat } from './composables/useZunoChat';
import type { NotificationItem } from './api/notifications';
import {
  ZunoApiClient,
  type BlockedUser,
  type ExternalRef,
  type HashtagItem,
  type MutedUser,
  type PostItem,
  type PostVisibility,
  type ReportReason,
  type ReportTargetType,
  type UpdateProfilePayload,
  type UserCard,
  type UserProfile,
  type UserSearchCard,
} from './api/zuno';
import NavRail, { type ConnectionStatus, type NavTab } from './components/NavRail.vue';
import PostCard from './components/PostCard.vue';
import ProfileView, { type ProfileTab } from './components/ProfileView.vue';
import ComposeSheet from './components/ComposeSheet.vue';
import EditProfileSheet from './components/EditProfileSheet.vue';
import SearchView from './components/SearchView.vue';
import ReportSheet from './components/ReportSheet.vue';
import BlocksSheet from './components/BlocksSheet.vue';
import MutesSheet from './components/MutesSheet.vue';
import SharePostSheet from './components/SharePostSheet.vue';
import AdminReportsView from './components/AdminReportsView.vue';
import SettingsView from './components/SettingsView.vue';
import MessagesView from './components/MessagesView.vue';
import NotificationDrawer from './components/NotificationDrawer.vue';
import { copyText } from './utils/clipboard';
import { attachPullRightRefresh } from 'mgl-common-ui';
import { usePwa } from './composables/usePwa';
import {
  clearAuthenticatedFeedCaches,
  loadFeedCache,
  saveFeedCache,
} from './utils/offlineCache';

type FeedTab = 'following' | 'latest' | 'popular';

const auth = useAuth();
const api = new ZunoApiClient(auth.getOptionalAccessToken);
const pwa = usePwa();
const webPush = useWebPush({ api, user: auth.user });
const composeInitialText = ref('');

const activeView = ref<NavTab>('feed');
const feedTab = ref<FeedTab>('latest');
const feedItems = ref<PostItem[]>([]);
const feedCursor = ref('');
const feedHasMore = ref(false);
const feedLoading = ref(false);
const feedLoadingMore = ref(false);

// Post detail & replies state
const detailPost = ref<PostItem | null>(null);
const detailReplies = ref<PostItem[]>([]);
const detailCursor = ref('');
const detailHasMore = ref(false);
const detailLoading = ref(false);
const detailLoadingMore = ref(false);

interface SubRepliesState {
  items: PostItem[];
  cursor: string;
  hasMore: boolean;
  loading: boolean;
  loadingMore: boolean;
  expanded: boolean;
}

const subRepliesByParent = ref<Record<string, SubRepliesState>>({});

// Profile state
const profileIdentifier = ref('');
const profileData = ref<UserProfile | null>(null);
const profileTab = ref<ProfileTab>('posts');
const profilePosts = ref<PostItem[]>([]);
const profileUsers = ref<UserCard[]>([]);
const profileCursor = ref('');
const profileHasMore = ref(false);
const profileLoading = ref(false);
const profileLoadingMore = ref(false);
const followBusy = ref(false);

// Trending hashtags & Hashtag timeline view
const trendingTags = ref<HashtagItem[]>([]);
const activeHashtagName = ref('');
const activeHashtagMeta = ref<HashtagItem | null>(null);
const hashtagPosts = ref<PostItem[]>([]);
const hashtagCursor = ref('');
const hashtagHasMore = ref(false);
const hashtagLoading = ref(false);
const hashtagLoadingMore = ref(false);

// Overlays
const composeOpen = ref(false);
const composeReplyTarget = ref<PostItem | null>(null);
const composeQuoteTarget = ref<PostItem | null>(null);
const composeEditTarget = ref<PostItem | null>(null);
const composeExternalRef = ref<ExternalRef | null>(null);
const shareDmPost = ref<PostItem | null>(null);
const editProfileOpen = ref(false);
const deleteCandidate = ref<PostItem | null>(null);
const deleteBusy = ref(false);
const lightbox = ref<{ urls: string[]; index: number } | null>(null);
const toast = ref<{ text: string; kind: 'info' | 'error' } | null>(null);
let toastTimer = 0;

// Quote / Report / Blocks overlays
const reportTarget = ref<{
  targetType: ReportTargetType;
  targetId: string;
  label: string;
} | null>(null);
const blocksOpen = ref(false);
const blockedUsers = ref<BlockedUser[]>([]);
const blocksLoading = ref(false);
const unblockingId = ref('');

const theme = ref<'light' | 'dark'>(
  typeof document !== 'undefined' && document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light',
);
const suggestedUsers = ref<UserSearchCard[]>([]);

const bookmarksItems = ref<PostItem[]>([]);
const bookmarksCursor = ref('');
const bookmarksHasMore = ref(false);
const bookmarksLoading = ref(false);
const bookmarksLoadingMore = ref(false);

const mutesOpen = ref(false);
const mutedUsers = ref<MutedUser[]>([]);
const mutesLoading = ref(false);
const unmutingId = ref('');

const searchViewRef = ref<{
  patchPost: (postId: string, updater: (p: PostItem) => PostItem) => void;
  removePost: (postId: string) => void;
  removeAuthorPosts: (authorId: string) => void;
} | null>(null);

function showToast(text: string, kind: 'info' | 'error' = 'info'): void {
  toast.value = { text, kind };
  window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    toast.value = null;
  }, 3600);
}

const notif = useNotifications({
  user: auth.user,
  getAccessToken: auth.getOptionalAccessToken,
  onIncoming: (title, body) => showToast(body ? `${title} — ${body}` : title),
});

const isOnMessagesPage = computed(() => activeView.value === 'messages');

const chat = useZunoChat({
  api,
  user: auth.user,
  getOptionalToken: auth.getOptionalAccessToken,
  isOnMessagesPage,
  onIncomingMessage: (msg) => {
    const content = msg.content as Record<string, unknown> | undefined;
    const isVoice =
      Boolean(content?.voice) ||
      (msg.attachments ?? []).some(
        (a) => a.metadata?.kind === 'voice' || a.attachment_type === 'audio',
      );
    if (isVoice) {
      showToast('ᠰᠢᠨ᠎ᠡ ᠵᠤᠷᠪᠤᠰ — 🎙 ᠳᠠᠭᠤᠨ ᠵᠤᠷᠪᠤᠰ');
      return;
    }
    const rawText = typeof content?.text === 'string' ? content.text.trim() : '';
    const preview = rawText ? Array.from(rawText).slice(0, 36).join('') : '';
    showToast(preview ? `ᠰᠢᠨ᠎ᠡ ᠵᠤᠷᠪᠤᠰ — ${preview}` : 'ᠰᠢᠨ᠎ᠡ ᠵᠤᠷᠪᠤᠰ');
  },
});

const connectionState = computed<ConnectionStatus>(() => {
  if (!pwa.isOnline.value) return 'disconnected';
  const raw = chat.messaging.value?.connectionState.value;
  if (raw === 'connected' || raw === 'connecting' || raw === 'reconnecting') {
    return raw;
  }
  return 'disconnected';
});

const messagePeerUserId = ref('');
let viewSeq = 0;

function showError(err: unknown): void {
  showToast(err instanceof Error ? err.message : String(err), 'error');
}

const showBackButton = computed(
  () =>
    activeView.value === 'post' ||
    activeView.value === 'hashtag' ||
    (activeView.value === 'profile' &&
      profileData.value?.user_id !== auth.user.value?.user_id),
);

function currentNavDepth(): number {
  const st = window.history.state as { zunoDepth?: unknown } | null;
  return typeof st?.zunoDepth === 'number' && st.zunoDepth >= 0 ? st.zunoDepth : 0;
}

function handleBack(): void {
  if (currentNavDepth() > 0) {
    window.history.back();
    return;
  }
  handleNavigate('feed');
}

const streamRef = ref<HTMLElement | null>(null);

const mobileNavOpen = ref(false);
const totalRailUnread = computed(() => notif.totalUnread.value + chat.totalUnread.value);

let edgeSwipeTracking = false;
let edgeSwipeMode: 'none' | 'open' | 'close' = 'none';
let edgeStartX = 0;
let edgeStartY = 0;

function hasOpenOverlay(): boolean {
  return Boolean(
    composeOpen.value ||
      editProfileOpen.value ||
      notif.drawerOpen.value ||
      blocksOpen.value ||
      mutesOpen.value ||
      reportTarget.value ||
      shareDmPost.value ||
      deleteCandidate.value ||
      lightbox.value,
  );
}

function onEdgeTouchStart(e: TouchEvent): void {
  if (window.innerWidth > 768 || e.touches.length !== 1) return;
  const root = document.documentElement;
  if (root.classList.contains('zuno-dm-chat-open') || root.classList.contains('zuno-kb-open')) {
    return;
  }
  const target = e.target instanceof HTMLElement ? e.target : null;
  if (target?.closest('input, textarea, [contenteditable="true"]')) return;

  const t = e.touches[0];
  if (mobileNavOpen.value) {
    edgeSwipeMode = 'close';
    edgeStartX = t.clientX;
    edgeStartY = t.clientY;
    return;
  }

  if (hasOpenOverlay()) return;
  if (t.clientX <= 32) {
    edgeSwipeTracking = true;
    edgeSwipeMode = 'open';
    edgeStartX = t.clientX;
    edgeStartY = t.clientY;
  }
}

function onEdgeTouchMove(e: TouchEvent): void {
  if (edgeSwipeMode === 'none' || e.touches.length !== 1) return;
  const dx = e.touches[0].clientX - edgeStartX;
  const dy = e.touches[0].clientY - edgeStartY;

  if (Math.abs(dy) > Math.abs(dx) && Math.abs(dy) > 12) {
    edgeSwipeMode = 'none';
    edgeSwipeTracking = false;
    return;
  }

  if (edgeSwipeMode === 'open' && dx >= 36 && dx > Math.abs(dy) * 1.35) {
    mobileNavOpen.value = true;
    edgeSwipeMode = 'none';
    edgeSwipeTracking = false;
  } else if (edgeSwipeMode === 'close' && dx <= -32 && Math.abs(dx) > Math.abs(dy) * 1.35) {
    mobileNavOpen.value = false;
    edgeSwipeMode = 'none';
    edgeSwipeTracking = false;
  }
}

function onEdgeTouchEnd(): void {
  edgeSwipeMode = 'none';
  edgeSwipeTracking = false;
}

const canPullRefresh = computed(
  () =>
    activeView.value === 'feed' ||
    activeView.value === 'hashtag' ||
    activeView.value === 'post' ||
    activeView.value === 'profile' ||
    activeView.value === 'bookmarks',
);

async function refreshCurrentView(): Promise<void> {
  if (activeView.value === 'feed') {
    await openFeedTab(feedTab.value, false);
  } else if (activeView.value === 'bookmarks') {
    await loadBookmarks(true);
  } else if (activeView.value === 'hashtag' && activeHashtagName.value) {
    await openHashtag(activeHashtagName.value, false);
  } else if (activeView.value === 'post' && detailPost.value) {
    await openPostDetail(detailPost.value.post_id, false);
  } else if (activeView.value === 'profile' && profileIdentifier.value) {
    if (profileTab.value === 'posts') {
      await openProfile(profileIdentifier.value, false);
    } else {
      await loadProfileTab(profileTab.value, true);
    }
  }
}

watch(
  streamRef,
  (el, _prev, onCleanup) => {
    if (!el) return;
    const ptr = attachPullRightRefresh(el, {
      enabled: () => canPullRefresh.value && !mobileNavOpen.value && !edgeSwipeTracking,
      onRefresh: refreshCurrentView,
    });
    onCleanup(() => ptr.destroy());
  },
  { flush: 'post' },
);

const LAST_PATH_KEY = 'zuno_last_path';

function saveLastPath(path: string): void {
  if (!path || path === '/' || path.startsWith('/admin')) return;
  try {
    localStorage.setItem(LAST_PATH_KEY, path);
  } catch {
    // Ignore storage errors
  }
}

function readLastPath(): string {
  try {
    const p = (localStorage.getItem(LAST_PATH_KEY) || '').trim();
    return p.startsWith('/') && !p.startsWith('//') ? p : '';
  } catch {
    return '';
  }
}

function pushPath(path: string): void {
  if (window.location.pathname !== path) {
    window.history.pushState({ zunoDepth: currentNavDepth() + 1 }, '', path);
  }
  saveLastPath(path);
}

async function refreshTrending(): Promise<void> {
  try {
    trendingTags.value = await api.getTrendingHashtags(10);
  } catch {
    // Non-fatal
  }
}

async function refreshSuggested(): Promise<void> {
  try {
    suggestedUsers.value = await api.getSuggestedUsers(6);
  } catch {
    // Non-fatal
  }
}

async function loadFeed(tab: FeedTab = feedTab.value, reset = true): Promise<void> {
  if (tab === 'following' && !auth.user.value) {
    auth.login();
    return;
  }

  let seq: number;
  let usedCache = false;
  const cacheKind = tab === 'following' ? 'following' : 'explore';
  const useCacheSlot = tab === 'following' || tab === 'latest';

  if (reset) {
    seq = ++viewSeq;
    activeView.value = 'feed';
    feedTab.value = tab;
    feedCursor.value = '';
    const cached = useCacheSlot ? loadFeedCache(auth.user.value?.user_id, cacheKind) : [];
    if (cached.length > 0) {
      feedItems.value = cached;
      feedLoading.value = false;
      usedCache = true;
    } else {
      feedItems.value = [];
      feedLoading.value = true;
    }
  } else {
    if (!feedHasMore.value || feedLoadingMore.value) return;
    seq = viewSeq;
    feedLoadingMore.value = true;
  }

  try {
    const res =
      tab === 'following'
        ? await api.getFollowingFeed(reset ? '' : feedCursor.value, 20)
        : await api.getExploreFeed(
            reset ? '' : feedCursor.value,
            20,
            tab === 'popular' ? 'popular' : 'latest',
            '30d',
          );
    if (seq !== viewSeq) return;

    feedItems.value = reset ? res.items : [...feedItems.value, ...res.items];
    feedCursor.value = res.nextCursor;
    feedHasMore.value = res.hasMore;
    if (reset && useCacheSlot) {
      saveFeedCache(auth.user.value?.user_id, cacheKind, res.items);
    }
  } catch (err) {
    if (seq !== viewSeq) return;
    if (reset && usedCache) {
      showToast('Offline: showing cached posts');
      return;
    }
    showError(err);
  } finally {
    if (seq === viewSeq) {
      feedLoading.value = false;
      feedLoadingMore.value = false;
    }
  }
}

async function openFeedTab(tab: FeedTab, pushUrl = true): Promise<void> {
  if (tab === 'following' && !auth.user.value) {
    auth.login();
    return;
  }
  if (pushUrl) {
    pushPath(tab === 'following' ? '/home' : '/explore');
  }
  await loadFeed(tab, true);
}

function selectFeedTab(tab: FeedTab): void {
  void openFeedTab(tab, true);
}

async function openPostDetail(postOrId: PostItem | string, pushUrl = true): Promise<void> {
  const seq = ++viewSeq;
  const postId = typeof postOrId === 'string' ? postOrId : postOrId.post_id;
  activeView.value = 'post';
  if (pushUrl) pushPath(`/post/${encodeURIComponent(postId)}`);
  detailLoading.value = true;
  detailPost.value = typeof postOrId === 'string' ? null : postOrId;
  detailReplies.value = [];
  detailCursor.value = '';
  detailHasMore.value = false;
  subRepliesByParent.value = {};

  try {
    const [freshPost, repliesRes] = await Promise.all([
      api.getPost(postId),
      api.listReplies(postId, '', 25),
    ]);
    if (seq !== viewSeq) return;
    detailPost.value = freshPost;
    detailReplies.value = repliesRes.items;
    detailCursor.value = repliesRes.nextCursor;
    detailHasMore.value = repliesRes.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) detailLoading.value = false;
  }
}

function ensureSubState(parentId: string): SubRepliesState {
  if (!subRepliesByParent.value[parentId]) {
    subRepliesByParent.value = {
      ...subRepliesByParent.value,
      [parentId]: {
        items: [],
        cursor: '',
        hasMore: false,
        loading: false,
        loadingMore: false,
        expanded: false,
      },
    };
  }
  return subRepliesByParent.value[parentId];
}

async function toggleSubReplies(parent: PostItem): Promise<void> {
  const st = ensureSubState(parent.post_id);
  if (st.expanded) {
    st.expanded = false;
    return;
  }
  st.expanded = true;
  if (st.loading) return;
  // Fetch the full server list on first expand, or when only locally inserted items exist (fewer than the real reply_count)
  if (st.items.length === 0 || (st.items.length < parent.reply_count && !st.cursor)) {
    const seq = viewSeq;
    st.loading = true;
    try {
      const res = await api.listReplies(parent.post_id, '', 20);
      if (seq !== viewSeq) return;
      st.items = res.items;
      st.cursor = res.nextCursor;
      st.hasMore = res.hasMore;
    } catch (err) {
      if (seq !== viewSeq) return;
      st.expanded = false;
      showError(err);
    } finally {
      if (seq === viewSeq) st.loading = false;
    }
  }
}

async function loadMoreSubReplies(parentId: string): Promise<void> {
  const st = subRepliesByParent.value[parentId];
  if (!st || !st.hasMore || st.loadingMore) return;
  const seq = viewSeq;
  st.loadingMore = true;
  try {
    const res = await api.listReplies(parentId, st.cursor, 20);
    if (seq !== viewSeq) return;
    const seen = new Set(st.items.map((p) => p.post_id));
    st.items = [...st.items, ...res.items.filter((p) => !seen.has(p.post_id))];
    st.cursor = res.nextCursor;
    st.hasMore = res.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) st.loadingMore = false;
  }
}

async function loadMoreReplies(): Promise<void> {
  if (!detailPost.value || !detailHasMore.value || detailLoadingMore.value) return;
  const seq = viewSeq;
  detailLoadingMore.value = true;
  try {
    const res = await api.listReplies(detailPost.value.post_id, detailCursor.value, 25);
    if (seq !== viewSeq) return;
    detailReplies.value = [...detailReplies.value, ...res.items];
    detailCursor.value = res.nextCursor;
    detailHasMore.value = res.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) detailLoadingMore.value = false;
  }
}

async function openProfile(identifier: string, pushUrl = true): Promise<void> {
  if (!identifier) return;
  const seq = ++viewSeq;
  activeView.value = 'profile';
  profileIdentifier.value = identifier;
  profileTab.value = 'posts';
  profileData.value = null;
  profilePosts.value = [];
  profileUsers.value = [];
  profileCursor.value = '';
  profileHasMore.value = false;
  if (pushUrl) pushPath(`/u/${encodeURIComponent(identifier)}`);

  profileLoading.value = true;
  try {
    const [prof, postsRes] = await Promise.all([
      api.getUser(identifier),
      api.listUserPosts(identifier, '', 20),
    ]);
    if (seq !== viewSeq) return;
    profileData.value = prof;
    profilePosts.value = postsRes.items;
    profileCursor.value = postsRes.nextCursor;
    profileHasMore.value = postsRes.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) profileLoading.value = false;
  }
}

async function loadProfileTab(tab: ProfileTab, reset = true): Promise<void> {
  if (!profileIdentifier.value) return;
  profileTab.value = tab;
  let seq: number;
  if (reset) {
    seq = ++viewSeq;
    profileLoading.value = true;
    profileCursor.value = '';
  } else {
    if (!profileHasMore.value || profileLoadingMore.value) return;
    seq = viewSeq;
    profileLoadingMore.value = true;
  }

  try {
    const cur = reset ? '' : profileCursor.value;
    if (tab === 'posts') {
      const res = await api.listUserPosts(profileIdentifier.value, cur, 20);
      if (seq !== viewSeq) return;
      profilePosts.value = reset ? res.items : [...profilePosts.value, ...res.items];
      profileCursor.value = res.nextCursor;
      profileHasMore.value = res.hasMore;
    } else if (tab === 'followers') {
      const res = await api.listFollowers(profileIdentifier.value, cur, 20);
      if (seq !== viewSeq) return;
      profileUsers.value = reset ? res.items : [...profileUsers.value, ...res.items];
      profileCursor.value = res.nextCursor;
      profileHasMore.value = res.hasMore;
    } else {
      const res = await api.listFollowing(profileIdentifier.value, cur, 20);
      if (seq !== viewSeq) return;
      profileUsers.value = reset ? res.items : [...profileUsers.value, ...res.items];
      profileCursor.value = res.nextCursor;
      profileHasMore.value = res.hasMore;
    }
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) {
      profileLoading.value = false;
      profileLoadingMore.value = false;
    }
  }
}

async function openHashtag(name: string, pushUrl = true): Promise<void> {
  const clean = name.replace(/^#/, '').trim();
  if (!clean) return;
  const seq = ++viewSeq;
  activeView.value = 'hashtag';
  activeHashtagName.value = clean;
  activeHashtagMeta.value = null;
  hashtagPosts.value = [];
  hashtagCursor.value = '';
  hashtagHasMore.value = false;
  if (pushUrl) pushPath(`/tag/${encodeURIComponent(clean)}`);

  hashtagLoading.value = true;
  try {
    const [meta, postsRes] = await Promise.all([
      api.getHashtag(clean).catch(() => null),
      api.listHashtagPosts(clean, '', 20),
    ]);
    if (seq !== viewSeq) return;
    activeHashtagMeta.value = meta;
    hashtagPosts.value = postsRes.items;
    hashtagCursor.value = postsRes.nextCursor;
    hashtagHasMore.value = postsRes.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) hashtagLoading.value = false;
  }
}

async function loadMoreHashtagPosts(): Promise<void> {
  if (!activeHashtagName.value || !hashtagHasMore.value || hashtagLoadingMore.value) return;
  const seq = viewSeq;
  hashtagLoadingMore.value = true;
  try {
    const res = await api.listHashtagPosts(activeHashtagName.value, hashtagCursor.value, 20);
    if (seq !== viewSeq) return;
    hashtagPosts.value = [...hashtagPosts.value, ...res.items];
    hashtagCursor.value = res.nextCursor;
    hashtagHasMore.value = res.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) hashtagLoadingMore.value = false;
  }
}

function toggleTheme(): void {
  theme.value = theme.value === 'dark' ? 'light' : 'dark';
  document.documentElement.dataset.theme = theme.value;
  document
    .querySelector('meta[name="theme-color"]')
    ?.setAttribute('content', theme.value === 'dark' ? '#0f192d' : '#e4edf8');
  try {
    localStorage.setItem('zuno_theme', theme.value);
  } catch {
    // Ignore storage access errors
  }
}

async function loadBookmarks(reset = true): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  let seq: number;
  if (reset) {
    seq = ++viewSeq;
    activeView.value = 'bookmarks';
    bookmarksLoading.value = true;
    bookmarksCursor.value = '';
  } else {
    if (!bookmarksHasMore.value || bookmarksLoadingMore.value) return;
    seq = viewSeq;
    bookmarksLoadingMore.value = true;
  }
  try {
    const res = await api.listBookmarks(reset ? '' : bookmarksCursor.value, 20);
    if (seq !== viewSeq) return;
    bookmarksItems.value = reset ? res.items : [...bookmarksItems.value, ...res.items];
    bookmarksCursor.value = res.nextCursor;
    bookmarksHasMore.value = res.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) {
      bookmarksLoading.value = false;
      bookmarksLoadingMore.value = false;
    }
  }
}

function handleNavigate(
  tab: 'feed' | 'search' | 'bookmarks' | 'settings' | 'admin' | 'profile' | 'messages',
): void {
  mobileNavOpen.value = false;
  if (tab === 'feed') {
    const targetTab: FeedTab =
      feedTab.value === 'following' && !auth.user.value ? 'latest' : feedTab.value;
    void openFeedTab(targetTab, true);
  } else if (tab === 'search') {
    activeView.value = 'search';
    pushPath('/search');
    void Promise.all([refreshTrending(), refreshSuggested()]);
  } else if (tab === 'profile') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    void openProfile(auth.user.value.username, true);
  } else if (tab === 'messages') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    messagePeerUserId.value = '';
    activeView.value = 'messages';
    pushPath('/messages');
  } else if (tab === 'bookmarks') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    ++viewSeq;
    pushPath('/bookmarks');
    void loadBookmarks(true);
  } else if (tab === 'settings') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    ++viewSeq;
    activeView.value = 'settings';
    pushPath('/settings');
    void webPush.refreshState();
  } else if (tab === 'admin') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    if (!auth.user.value.is_admin) return;
    ++viewSeq;
    activeView.value = 'admin';
    pushPath('/admin/reports');
  }
}

async function openMessages(peerUserId = ''): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  messagePeerUserId.value = peerUserId;
  activeView.value = 'messages';
  pushPath('/messages');
}

async function handleSharePost(post: PostItem): Promise<void> {
  const url = `${window.location.origin}/post/${post.post_id}`;
  try {
    await copyText(url);
    showToast('Link copied');
  } catch {
    showToast(url);
  }
}

function openNotifications(): void {
  mobileNavOpen.value = false;
  if (!auth.user.value) {
    auth.login();
    return;
  }
  if (notif.mode.value === 'preferences') {
    void webPush.refreshState();
  }
  void notif.openDrawer();
}

async function handleOpenNotification(item: NotificationItem): Promise<void> {
  await notif.markItemRead(item);
  notif.drawerOpen.value = false;
  const link = (item.deep_link || '').trim();
  const postMatch = link.match(/\/post\/([0-9a-fA-F-]{36})/);
  if (postMatch) {
    await openPostDetail(postMatch[1]);
    return;
  }
  const userMatch = link.match(/\/u\/([^/?#]+)/);
  if (userMatch) {
    await openProfile(decodeURIComponent(userMatch[1]));
    return;
  }
  if (/^https?:\/\//i.test(link) || /^zuno:\/\//i.test(link)) {
    window.open(link, '_blank', 'noopener,noreferrer');
  }
}

function openCompose(opts?: {
  replyTo?: PostItem | null;
  quotePost?: PostItem | null;
  editPost?: PostItem | null;
  externalRef?: ExternalRef | null;
  initialText?: string;
}): void {
  mobileNavOpen.value = false;
  if (!auth.user.value) {
    auth.login();
    return;
  }
  composeReplyTarget.value = opts?.replyTo ?? null;
  composeQuoteTarget.value = opts?.quotePost ?? null;
  composeEditTarget.value = opts?.editPost ?? null;
  composeExternalRef.value = opts?.externalRef ?? null;
  composeInitialText.value = opts?.initialText ?? '';
  composeOpen.value = true;
}

function closeCompose(): void {
  composeOpen.value = false;
  composeReplyTarget.value = null;
  composeQuoteTarget.value = null;
  composeEditTarget.value = null;
  composeExternalRef.value = null;
  composeInitialText.value = '';
}

function syncPostAcrossLists(postId: string, updater: (p: PostItem) => PostItem): void {
  feedItems.value = feedItems.value.map((p) => (p.post_id === postId ? updater(p) : p));
  profilePosts.value = profilePosts.value.map((p) => (p.post_id === postId ? updater(p) : p));
  hashtagPosts.value = hashtagPosts.value.map((p) => (p.post_id === postId ? updater(p) : p));
  detailReplies.value = detailReplies.value.map((p) => (p.post_id === postId ? updater(p) : p));
  if (detailPost.value?.post_id === postId) {
    detailPost.value = updater(detailPost.value);
  }
  searchViewRef.value?.patchPost(postId, updater);
  bookmarksItems.value = bookmarksItems.value.map((p) => (p.post_id === postId ? updater(p) : p));
  for (const st of Object.values(subRepliesByParent.value)) {
    if (st.items.some((p) => p.post_id === postId)) {
      st.items = st.items.map((p) => (p.post_id === postId ? updater(p) : p));
    }
  }
}

async function handleSubmitPost(payload: {
  content: string;
  visibility: PostVisibility;
  media: Array<{ file_id: string }>;
  replyToPostId?: string;
  quotePostId?: string;
  editPostId?: string;
  externalRef?: ExternalRef | null;
  idempotencyKey: string;
}): Promise<void> {
  if (payload.editPostId) {
    const updated = await api.updatePost(payload.editPostId, {
      content: payload.content,
      visibility: payload.visibility,
    });
    syncPostAcrossLists(payload.editPostId, () => updated);
    showToast('Post updated');
    return;
  }

  if (payload.replyToPostId) {
    const reply = await api.createReply(payload.replyToPostId, {
      content: payload.content,
      visibility: payload.visibility,
      media: payload.media,
      idempotencyKey: payload.idempotencyKey,
    });
    const rootPostId = reply.root_post_id || payload.replyToPostId;
    const rootReplyId = reply.root_reply_id || '';

    // Increment the top-level post's total reply count
    syncPostAcrossLists(rootPostId, (p) => ({
      ...p,
      reply_count: p.reply_count + 1,
    }));
    // If this is a second-level or deeper reply, increment the parent first-level comment's nested reply count
    if (rootReplyId && rootReplyId !== rootPostId) {
      syncPostAcrossLists(rootReplyId, (p) => ({
        ...p,
        reply_count: p.reply_count + 1,
      }));
    }

    if (detailPost.value?.post_id === payload.replyToPostId && !rootReplyId) {
      detailReplies.value = [...detailReplies.value, reply];
    } else if (rootReplyId && detailReplies.value.some((r) => r.post_id === rootReplyId)) {
      const st = ensureSubState(rootReplyId);
      const wasEmpty = st.items.length === 0 && !st.expanded;
      st.expanded = true;
      if (!st.items.some((p) => p.post_id === reply.post_id)) {
        st.items = [...st.items, reply];
      }
      // If not previously expanded and older nested replies still exist, silently fetch them to restore chronological order
      const parentItem = detailReplies.value.find((r) => r.post_id === rootReplyId);
      if (wasEmpty && parentItem && parentItem.reply_count > 1) {
        const seq = viewSeq;
        void api.listReplies(rootReplyId, '', 20).then((res) => {
          if (seq !== viewSeq) return;
          const merged = res.items.some((p) => p.post_id === reply.post_id)
            ? res.items
            : [...res.items, reply];
          st.items = merged;
          st.cursor = res.nextCursor;
          st.hasMore = res.hasMore;
        }).catch(() => {});
      }
    } else if (detailPost.value?.post_id === rootReplyId) {
      detailReplies.value = [...detailReplies.value, reply];
    }
    showToast('Reply published');
    return;
  }

  if (payload.quotePostId) {
    const created = await api.quotePost(payload.quotePostId, {
      content: payload.content,
      visibility: payload.visibility,
      media: payload.media,
      idempotencyKey: payload.idempotencyKey,
    });
    syncPostAcrossLists(payload.quotePostId, (p) => ({
      ...p,
      repost_count: p.repost_count + 1,
    }));
    if (activeView.value === 'feed' && (feedTab.value === 'following' || created.visibility === 'public')) {
      feedItems.value = [created, ...feedItems.value.filter((p) => p.post_id !== created.post_id)];
    }
    if (
      activeView.value === 'profile' &&
      profileData.value?.user_id === created.author_id &&
      profileTab.value === 'posts'
    ) {
      profilePosts.value = [created, ...profilePosts.value.filter((p) => p.post_id !== created.post_id)];
      profileData.value = { ...profileData.value, post_count: profileData.value.post_count + 1 };
    }
    showToast('Quote published');
    return;
  }

  const created = await api.createPost({
    content: payload.content,
    visibility: payload.visibility,
    media: payload.media,
    external_ref: payload.externalRef ?? undefined,
    idempotencyKey: payload.idempotencyKey,
  });

  if (activeView.value === 'feed' && (feedTab.value === 'following' || created.visibility === 'public')) {
    feedItems.value = [created, ...feedItems.value.filter((p) => p.post_id !== created.post_id)];
  }
  if (
    activeView.value === 'profile' &&
    profileData.value?.user_id === created.author_id &&
    profileTab.value === 'posts'
  ) {
    profilePosts.value = [created, ...profilePosts.value.filter((p) => p.post_id !== created.post_id)];
    profileData.value = { ...profileData.value, post_count: profileData.value.post_count + 1 };
  }
  showToast('Post published');
}

async function handleToggleLike(post: PostItem): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  const prevLiked = post.is_liked;
  const prevCount = post.like_count;
  const nextLiked = !prevLiked;
  const optimisticCount = Math.max(0, prevCount + (nextLiked ? 1 : -1));

  syncPostAcrossLists(post.post_id, (p) => ({
    ...p,
    is_liked: nextLiked,
    like_count: optimisticCount,
  }));

  try {
    const res = nextLiked ? await api.likePost(post.post_id) : await api.unlikePost(post.post_id);
    syncPostAcrossLists(post.post_id, (p) => ({
      ...p,
      is_liked: res.liked,
      like_count: res.like_count,
    }));
  } catch (err) {
    syncPostAcrossLists(post.post_id, (p) => ({
      ...p,
      is_liked: prevLiked,
      like_count: prevCount,
    }));
    showError(err);
  }
}

async function handleToggleRepost(post: PostItem): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  const prev = post.is_reposted;
  const prevCount = post.repost_count;
  const next = !prev;
  syncPostAcrossLists(post.post_id, (p) => ({
    ...p,
    is_reposted: next,
    repost_count: Math.max(0, prevCount + (next ? 1 : -1)),
  }));

  try {
    const res = next ? await api.repostPost(post.post_id) : await api.unrepostPost(post.post_id);
    syncPostAcrossLists(post.post_id, (p) => ({
      ...p,
      is_reposted: res.reposted,
      repost_count: res.repost_count,
    }));
  } catch (err) {
    syncPostAcrossLists(post.post_id, (p) => ({
      ...p,
      is_reposted: prev,
      repost_count: prevCount,
    }));
    showError(err);
  }
}

async function confirmDeletePost(): Promise<void> {
  const target = deleteCandidate.value;
  if (!target || deleteBusy.value) return;
  deleteBusy.value = true;
  try {
    await api.deletePost(target.post_id);
    feedItems.value = feedItems.value.filter((p) => p.post_id !== target.post_id);
    profilePosts.value = profilePosts.value.filter((p) => p.post_id !== target.post_id);
    hashtagPosts.value = hashtagPosts.value.filter((p) => p.post_id !== target.post_id);
    detailReplies.value = detailReplies.value.filter((p) => p.post_id !== target.post_id);
    searchViewRef.value?.removePost(target.post_id);
    bookmarksItems.value = bookmarksItems.value.filter((p) => p.post_id !== target.post_id);
    for (const st of Object.values(subRepliesByParent.value)) {
      st.items = st.items.filter((p) => p.post_id !== target.post_id);
    }
    const decIds = new Set<string>();
    if (target.root_post_id) decIds.add(target.root_post_id);
    if (target.root_reply_id) decIds.add(target.root_reply_id);
    if (decIds.size === 0 && target.reply_to_post_id) decIds.add(target.reply_to_post_id);
    for (const pid of decIds) {
      syncPostAcrossLists(pid, (p) => ({
        ...p,
        reply_count: Math.max(0, p.reply_count - 1),
      }));
    }
    if (detailPost.value?.post_id === target.post_id) {
      handleNavigate('feed');
    }
    deleteCandidate.value = null;
    showToast('Post deleted');
  } catch (err) {
    showError(err);
  } finally {
    deleteBusy.value = false;
  }
}

async function handleToggleFollow(): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  const prof = profileData.value;
  if (!prof || followBusy.value) return;

  const prev = Boolean(prof.is_following);
  const next = !prev;
  followBusy.value = true;
  profileData.value = {
    ...prof,
    is_following: next,
    follower_count: Math.max(0, prof.follower_count + (next ? 1 : -1)),
  };

  try {
    if (next) await api.followUser(prof.user_id);
    else await api.unfollowUser(prof.user_id);
    if (next) suggestedUsers.value = suggestedUsers.value.filter((u) => u.user_id !== prof.user_id);
  } catch (err) {
    profileData.value = prof;
    showError(err);
  } finally {
    followBusy.value = false;
  }
}

async function handleToggleBlock(): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  const prof = profileData.value;
  if (!prof || followBusy.value) return;

  const nextBlocked = !prof.is_blocked;
  followBusy.value = true;
  try {
    if (nextBlocked) {
      await api.blockUser(prof.user_id);
      profileData.value = {
        ...prof,
        is_blocked: true,
        is_following: false,
        follower_count: prof.is_following ? Math.max(0, prof.follower_count - 1) : prof.follower_count,
      };
      feedItems.value = feedItems.value.filter((p) => p.author_id !== prof.user_id);
      hashtagPosts.value = hashtagPosts.value.filter((p) => p.author_id !== prof.user_id);
      profilePosts.value = [];
      suggestedUsers.value = suggestedUsers.value.filter((u) => u.user_id !== prof.user_id);
      searchViewRef.value?.removeAuthorPosts(prof.user_id);
      showToast(`Blocked @${prof.username}`);
    } else {
      await api.unblockUser(prof.user_id);
      await openProfile(prof.username, false);
      showToast(`Unblocked @${prof.username}`);
    }
  } catch (err) {
    showError(err);
  } finally {
    followBusy.value = false;
  }
}

async function openBlocksSheet(): Promise<void> {
  mobileNavOpen.value = false;
  if (!auth.user.value) {
    auth.login();
    return;
  }
  blocksOpen.value = true;
  blocksLoading.value = true;
  try {
    const res = await api.listBlocks('', 50);
    blockedUsers.value = res.items;
  } catch (err) {
    showError(err);
  } finally {
    blocksLoading.value = false;
  }
}

async function handleUnblockFromSheet(u: BlockedUser): Promise<void> {
  unblockingId.value = u.user_id;
  try {
    await api.unblockUser(u.user_id);
    blockedUsers.value = blockedUsers.value.filter((b) => b.user_id !== u.user_id);
    if (profileData.value?.user_id === u.user_id) {
      profileData.value = { ...profileData.value, is_blocked: false };
    }
    showToast(`Unblocked @${u.username}`);
  } catch (err) {
    showError(err);
  } finally {
    unblockingId.value = '';
  }
}

function openReport(targetType: ReportTargetType, targetId: string, label: string): void {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  reportTarget.value = { targetType, targetId, label };
}

async function handleSubmitReport(payload: {
  target_type: ReportTargetType;
  target_id: string;
  reason: ReportReason;
  description: string;
}): Promise<void> {
  await api.createReport(payload);
  showToast('Report submitted');
}

async function handleToggleBookmark(post: PostItem): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  const prev = Boolean(post.is_bookmarked);
  const next = !prev;
  syncPostAcrossLists(post.post_id, (p) => ({ ...p, is_bookmarked: next }));
  try {
    if (next) await api.bookmarkPost(post.post_id);
    else {
      await api.unbookmarkPost(post.post_id);
      bookmarksItems.value = bookmarksItems.value.filter((p) => p.post_id !== post.post_id);
    }
  } catch (err) {
    syncPostAcrossLists(post.post_id, (p) => ({ ...p, is_bookmarked: prev }));
    showError(err);
  }
}

async function handleToggleMute(): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  const prof = profileData.value;
  if (!prof || followBusy.value) return;
  const nextMuted = !prof.is_muted;
  followBusy.value = true;
  try {
    if (nextMuted) {
      await api.muteUser(prof.user_id);
      profileData.value = { ...prof, is_muted: true };
      feedItems.value = feedItems.value.filter((p) => p.author_id !== prof.user_id);
      hashtagPosts.value = hashtagPosts.value.filter((p) => p.author_id !== prof.user_id);
      bookmarksItems.value = bookmarksItems.value.filter((p) => p.author_id !== prof.user_id);
      suggestedUsers.value = suggestedUsers.value.filter((u) => u.user_id !== prof.user_id);
      searchViewRef.value?.removeAuthorPosts(prof.user_id);
      showToast(`Muted @${prof.username}`);
    } else {
      await api.unmuteUser(prof.user_id);
      profileData.value = { ...prof, is_muted: false };
      showToast(`Unmuted @${prof.username}`);
    }
  } catch (err) {
    showError(err);
  } finally {
    followBusy.value = false;
  }
}

async function openMutesSheet(): Promise<void> {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  mutesOpen.value = true;
  mutesLoading.value = true;
  try {
    const res = await api.listMutes('', 50);
    mutedUsers.value = res.items;
  } catch (err) {
    showError(err);
  } finally {
    mutesLoading.value = false;
  }
}

async function handleUnmuteFromSheet(u: MutedUser): Promise<void> {
  unmutingId.value = u.user_id;
  try {
    await api.unmuteUser(u.user_id);
    mutedUsers.value = mutedUsers.value.filter((m) => m.user_id !== u.user_id);
    if (profileData.value?.user_id === u.user_id) {
      profileData.value = { ...profileData.value, is_muted: false };
    }
    showToast(`Unmuted @${u.username}`);
  } catch (err) {
    showError(err);
  } finally {
    unmutingId.value = '';
  }
}

function openShareDm(post: PostItem): void {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  shareDmPost.value = post;
}

async function handleSaveProfile(payload: UpdateProfilePayload): Promise<void> {
  const updated = await api.updateMe(payload);
  auth.setUser({ ...updated, is_admin: auth.user.value?.is_admin });
  if (profileData.value?.user_id === updated.user_id) {
    profileData.value = updated;
    profileIdentifier.value = updated.username;
    pushPath(`/u/${encodeURIComponent(updated.username)}`);
  }
  showToast('Profile updated');
}

async function navigateByPath(rawPath: string): Promise<void> {
  const path = (rawPath || '/').split('?')[0].split('#')[0];
  const postMatch = path.match(/^\/post\/([0-9a-fA-F-]{36})$/);
  if (postMatch) {
    await openPostDetail(postMatch[1], true);
    return;
  }
  const userMatch = path.match(/^\/u\/([^/]+)$/);
  if (userMatch) {
    await openProfile(decodeURIComponent(userMatch[1]), true);
    return;
  }
  const tagMatch = path.match(/^\/tag\/([^/]+)$/);
  if (tagMatch) {
    await openHashtag(decodeURIComponent(tagMatch[1]), true);
    return;
  }
  if (path === '/messages') {
    handleNavigate('messages');
  } else if (path === '/bookmarks') {
    handleNavigate('bookmarks');
  } else if (path === '/settings') {
    handleNavigate('settings');
  } else if (path === '/search') {
    handleNavigate('search');
  } else if (path === '/home') {
    await openFeedTab(auth.user.value ? 'following' : 'latest', true);
  } else {
    await openFeedTab('latest', true);
  }
}

function postToServiceWorker(msg: Record<string, unknown>): void {
  if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return;
  if (navigator.serviceWorker.controller) {
    navigator.serviceWorker.controller.postMessage(msg);
    return;
  }
  void navigator.serviceWorker.getRegistration()
    .then((reg) => reg?.active?.postMessage(msg))
    .catch(() => {});
}

function onServiceWorkerMessage(event: MessageEvent): void {
  const data = event.data as {
    type?: string;
    url?: string;
    notificationId?: string;
  } | undefined;
  if (data?.type !== 'ZUNO_NAVIGATE') return;

  if (data.notificationId) {
    void notif.markIdRead(data.notificationId);
  }
  void navigateByPath(data.url || '/');
}

// Keep OS PWA app icon badge synchronized with notifications + unread chat messages
watch(
  () => notif.totalUnread.value + chat.totalUnread.value,
  (count) => {
    postToServiceWorker({ type: count > 0 ? 'SET_BADGE' : 'CLEAR_BADGE', count });
  },
  { immediate: true },
);

async function handleLogout(): Promise<void> {
  mobileNavOpen.value = false;
  notif.drawerOpen.value = false;
  closeCompose();
  editProfileOpen.value = false;
  reportTarget.value = null;
  blocksOpen.value = false;
  mutesOpen.value = false;
  shareDmPost.value = null;
  deleteCandidate.value = null;
  lightbox.value = null;
  messagePeerUserId.value = '';
  await webPush.disablePush(true);
  postToServiceWorker({ type: 'CLEAR_BADGE' });
  clearAuthenticatedFeedCaches();
  await auth.logout();
  suggestedUsers.value = [];
  try {
    localStorage.removeItem(LAST_PATH_KEY);
  } catch {}
  await openFeedTab('latest', true);
}

async function routeFromLocation(): Promise<void> {
  const path = window.location.pathname;
  const userMatch = path.match(/^\/u\/([^/]+)$/);
  if (userMatch) {
    await openProfile(decodeURIComponent(userMatch[1]), false);
    return;
  }
  const postMatch = path.match(/^\/post\/([^/]+)$/);
  if (postMatch) {
    await openPostDetail(decodeURIComponent(postMatch[1]), false);
    return;
  }
  const tagMatch = path.match(/^\/tag\/([^/]+)$/);
  if (tagMatch) {
    await openHashtag(decodeURIComponent(tagMatch[1]), false);
    return;
  }
  if (path === '/search') {
    activeView.value = 'search';
    await Promise.all([refreshTrending(), refreshSuggested()]);
    return;
  }
  if (path === '/bookmarks') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    await loadBookmarks(true);
    return;
  }
  if (path === '/settings') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    activeView.value = 'settings';
    void webPush.refreshState();
    return;
  }
  if (path === '/admin/reports') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    if (!auth.user.value.is_admin) {
      await openFeedTab('latest', false);
      return;
    }
    activeView.value = 'admin';
    return;
  }
  if (path === '/messages') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    activeView.value = 'messages';
    return;
  }
  if ((path === '/home' || path === '/') && auth.user.value) {
    await openFeedTab('following', false);
    return;
  }
  await openFeedTab('latest', false);
}

function onGlobalKeydown(e: KeyboardEvent): void {
  if (lightbox.value) {
    if (e.key === 'Escape') lightbox.value = null;
    else if (e.key === 'ArrowLeft' && lightbox.value.index > 0) lightbox.value.index -= 1;
    else if (e.key === 'ArrowRight' && lightbox.value.index < lightbox.value.urls.length - 1) {
      lightbox.value.index += 1;
    }
    return;
  }
  if (e.key !== 'Escape') return;
  if (notif.drawerOpen.value) notif.drawerOpen.value = false;
  else if (deleteCandidate.value && !deleteBusy.value) deleteCandidate.value = null;
  else if (composeOpen.value) closeCompose();
  else if (editProfileOpen.value) editProfileOpen.value = false;
  else if (reportTarget.value) reportTarget.value = null;
  else if (blocksOpen.value) blocksOpen.value = false;
  else if (mutesOpen.value) mutesOpen.value = false;
  else if (shareDmPost.value) shareDmPost.value = null;
  else if (mobileNavOpen.value) mobileNavOpen.value = false;
}

onMounted(async () => {
  window.addEventListener('popstate', routeFromLocation);
  window.addEventListener('keydown', onGlobalKeydown);
  window.addEventListener('touchstart', onEdgeTouchStart, { capture: true, passive: true });
  window.addEventListener('touchmove', onEdgeTouchMove, { passive: true });
  window.addEventListener('touchend', onEdgeTouchEnd, { passive: true });
  window.addEventListener('touchcancel', onEdgeTouchEnd, { passive: true });
  if ('serviceWorker' in navigator) {
    navigator.serviceWorker.addEventListener('message', onServiceWorkerMessage);
  }
  await auth.init();
  const params = new URLSearchParams(window.location.search);
  const shareApp = params.get('share_app');
  const shareUrl = params.get('share_url')?.trim() || '';
  const shareTitle = params.get('share_title')?.trim() || '';
  const shareText = params.get('share_text')?.trim() || '';
  const wantCompose = params.get('compose') === '1';

  if (
    pwa.isStandalone.value &&
    window.location.pathname === '/' &&
    !window.location.search
  ) {
    const last = readLastPath();
    if (last && last !== '/') {
      window.history.replaceState({ zunoDepth: 0 }, '', last);
    }
  }

  await routeFromLocation();

  if (shareApp === 'nomio' && shareUrl) {
    openCompose({
      externalRef: {
        source_app: 'nomio',
        source_content_id: params.get('share_id') || '',
        source_url: shareUrl,
        title: shareTitle || undefined,
        excerpt: params.get('share_excerpt') || undefined,
      },
    });
    window.history.replaceState({ zunoDepth: currentNavDepth() }, '', window.location.pathname);
  } else if (shareUrl || shareText || shareTitle) {
    const isNomioUrl = /^https?:\/\/[^/]*nomio\.amjil\.net\//i.test(shareUrl);
    if (isNomioUrl) {
      openCompose({
        initialText: shareText,
        externalRef: {
          source_app: 'nomio',
          source_content_id: '',
          source_url: shareUrl,
          title: shareTitle || undefined,
        },
      });
    } else {
      const merged = [shareTitle, shareText, shareUrl].filter(Boolean).join('\n');
      openCompose({ initialText: merged });
    }
    window.history.replaceState({ zunoDepth: currentNavDepth() }, '', window.location.pathname);
  } else if (wantCompose && auth.user.value) {
    openCompose();
    window.history.replaceState({ zunoDepth: currentNavDepth() }, '', window.location.pathname);
  }
});

onBeforeUnmount(() => {
  window.removeEventListener('popstate', routeFromLocation);
  window.removeEventListener('keydown', onGlobalKeydown);
  window.removeEventListener('touchstart', onEdgeTouchStart, true);
  window.removeEventListener('touchmove', onEdgeTouchMove);
  window.removeEventListener('touchend', onEdgeTouchEnd);
  window.removeEventListener('touchcancel', onEdgeTouchEnd);
  if ('serviceWorker' in navigator) {
    navigator.serviceWorker.removeEventListener('message', onServiceWorkerMessage);
  }
  window.clearTimeout(toastTimer);
});
</script>

<template>
  <div v-if="auth.loading.value" class="mn-shell zuno-shell zuno-loading-screen">
    <div class="zuno-loading-card">
      <span class="zuno-spinner" aria-hidden="true" />
      <span class="mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</span>
    </div>
  </div>

  <div v-else class="mn-shell zuno-shell">
    <div
      v-if="mobileNavOpen"
      class="zuno-nav-backdrop"
      @click="mobileNavOpen = false"
    />

    <NavRail
      :class="{ 'is-mobile-open': mobileNavOpen }"
      :active-tab="activeView"
      :user="auth.user.value"
      :unread-count="notif.totalUnread.value"
      :unread-messages="chat.totalUnread.value"
      :connection-state="connectionState"
      @navigate="handleNavigate"
      @compose="openCompose()"
      @open-notifications="openNotifications"
      @open-blocks="openBlocksSheet"
      @login="mobileNavOpen = false; auth.login()"
      @logout="handleLogout"
    />

    <button
      v-if="!mobileNavOpen"
      type="button"
      class="zuno-nav-fab"
      aria-label="Open navigation"
      title="ᠴᠡᠰ (Menu)"
      @click="mobileNavOpen = true"
    >
      <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round">
        <line x1="4" y1="7" x2="20" y2="7" />
        <line x1="4" y1="12" x2="20" y2="12" />
        <line x1="4" y1="17" x2="20" y2="17" />
      </svg>
      <span v-if="totalRailUnread > 0" class="zuno-rail-badge">
        {{ totalRailUnread > 99 ? '99+' : totalRailUnread }}
      </span>
    </button>

    <button
      v-if="showBackButton"
      type="button"
      class="zuno-float-back"
      title="Back"
      aria-label="Back"
      @click="handleBack"
    >
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
        <polyline points="15 18 9 12 15 6" />
      </svg>
    </button>

    <!-- Dedicated 3-pane Messages workspace (outside .zuno-stream to avoid nested scrollers) -->
    <MessagesView
      v-if="activeView === 'messages' && auth.user.value"
      :api="api"
      :chat="chat"
      :current-user="auth.user.value"
      :initial-peer-user-id="messagePeerUserId"
      @open-post-by-id="openPostDetail($event)"
      @open-profile="openProfile($event)"
      @toast="(text, kind) => showToast(text, kind || 'info')"
      @error="showError"
    />

    <!-- Main vertical-lr horizontal scrolling reading surface -->
    <main
      v-else
      ref="streamRef"
      class="mn-surface zuno-stream"
      :class="{ 'has-float-back': showBackButton }"
      data-mn-drag
    >
      <div class="mn-surface-inner mn-columns zuno-stream-inner">
        <!-- Unified Home / Explore 3-Tab Feed -->
        <template v-if="activeView === 'feed'">
          <section v-if="!auth.user.value" class="zuno-hero-card">
            <div class="zuno-hero-badge mn-text">ᠵ</div>
            <h2 class="zuno-hero-title mn-text">ᠵᠦᠨᠣ · Zuno</h2>
            <p class="zuno-hero-sub">Таны дуу хоолой. Таны ертөнц.</p>
            <button type="button" class="zuno-vbtn primary mn-text" @click="auth.login">
              ᠨᠡᠪᠲᠡᠷᠡᠬᠦ
            </button>
          </section>

          <section class="zuno-explore-sort" role="tablist">
            <button
              type="button"
              role="tab"
              class="zuno-tab-btn mn-text"
              :class="{ active: feedTab === 'following' }"
              @click="selectFeedTab('following')"
            >
              ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠭ᠎ᠠ
            </button>
            <button
              type="button"
              role="tab"
              class="zuno-tab-btn mn-text"
              :class="{ active: feedTab === 'latest' }"
              @click="selectFeedTab('latest')"
            >
              ᠰᠢᠨ᠎ᠡ
            </button>
            <button
              type="button"
              role="tab"
              class="zuno-tab-btn mn-text"
              :class="{ active: feedTab === 'popular' }"
              @click="selectFeedTab('popular')"
            >
              ᠬᠠᠯᠠᠮᠰᠢᠯ
            </button>
          </section>

          <div v-if="feedLoading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>

          <div v-else-if="feedItems.length === 0" class="zuno-empty-card">
            <span class="mn-text">
              {{
                feedTab === 'following'
                  ? 'ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠭ᠎ᠠ ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ ᠶᠢᠨ ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ'
                  : 'ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ'
              }}
            </span>
            <button
              v-if="feedTab === 'following'"
              type="button"
              class="zuno-vbtn primary mn-text"
              @click="selectFeedTab('latest')"
            >
              ᠨᠡᠭᠡᠭᠡᠬᠦ
            </button>
          </div>

          <PostCard
            v-for="item in feedItems"
            :key="item.post_id"
            :post="item"
            :current-user-id="auth.user.value?.user_id"
            @open-post="openPostDetail($event)"
            @open-post-by-id="openPostDetail($event)"
            @open-profile="openProfile($event)"
            @open-hashtag="openHashtag($event)"
            @toggle-like="handleToggleLike"
            @toggle-repost="handleToggleRepost"
            @quote="openCompose({ quotePost: $event })"
            @reply="openCompose({ replyTo: $event })"
            @report="openReport('post', $event.post_id, '@' + $event.author.username)"
            @delete="deleteCandidate = $event"
            @share="handleSharePost"
            @toggle-bookmark="handleToggleBookmark"
            @edit="openCompose({ editPost: $event })"
            @share-dm="openShareDm"
            @open-lightbox="lightbox = $event"
          />

          <button
            v-if="feedHasMore"
            type="button"
            class="zuno-vbtn zuno-load-more mn-text"
            :disabled="feedLoadingMore"
            @click="loadFeed(feedTab, false)"
          >
            {{ feedLoadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
          </button>
        </template>

        <!-- Search -->
        <SearchView
          v-else-if="activeView === 'search'"
          ref="searchViewRef"
          :current-user-id="auth.user.value?.user_id"
          :trending="trendingTags"
          :suggested="suggestedUsers"
          :search-posts="(q, c, s, f) => api.searchPosts(q, c, 20, s, f)"
          :search-users="(q, c, s) => api.searchUsers(q, c, 20, s)"
          :search-hashtags="(q, s) => api.searchHashtags(q, 20, s)"
          @open-post="openPostDetail($event)"
          @open-post-by-id="openPostDetail($event)"
          @open-profile="openProfile($event)"
          @open-hashtag="openHashtag($event)"
          @toggle-like="handleToggleLike"
          @toggle-repost="handleToggleRepost"
          @quote="openCompose({ quotePost: $event })"
          @reply="openCompose({ replyTo: $event })"
          @report="openReport('post', $event.post_id, '@' + $event.author.username)"
          @delete-post="deleteCandidate = $event"
          @share="handleSharePost"
          @toggle-bookmark="handleToggleBookmark"
          @edit="openCompose({ editPost: $event })"
          @share-dm="openShareDm"
          @open-lightbox="lightbox = $event"
        />

        <!-- Hashtag timeline -->
        <template v-else-if="activeView === 'hashtag'">
          <section class="zuno-hashtag-header">
            <h3
              class="zuno-trending-title"
              :class="/[\u1800-\u18AF]/.test(activeHashtagMeta?.name || activeHashtagName) ? 'mn-text' : 'is-sideways'"
            >
              #{{ activeHashtagMeta?.name || activeHashtagName }}
            </h3>
            <span class="zuno-tag-count">{{ activeHashtagMeta?.post_count ?? hashtagPosts.length }}</span>
          </section>

          <div v-if="hashtagLoading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
          <div v-else-if="hashtagPosts.length === 0" class="zuno-empty-card mn-text">ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ</div>

          <PostCard
            v-for="p in hashtagPosts"
            :key="p.post_id"
            :post="p"
            :current-user-id="auth.user.value?.user_id"
            @open-post="openPostDetail($event)"
            @open-post-by-id="openPostDetail($event)"
            @open-profile="openProfile($event)"
            @open-hashtag="openHashtag($event)"
            @toggle-like="handleToggleLike"
            @toggle-repost="handleToggleRepost"
            @quote="openCompose({ quotePost: $event })"
            @reply="openCompose({ replyTo: $event })"
            @report="openReport('post', $event.post_id, '@' + $event.author.username)"
            @delete="deleteCandidate = $event"
            @share="handleSharePost"
            @toggle-bookmark="handleToggleBookmark"
            @edit="openCompose({ editPost: $event })"
            @share-dm="openShareDm"
            @open-lightbox="lightbox = $event"
          />

          <button
            v-if="hashtagHasMore"
            type="button"
            class="zuno-vbtn zuno-load-more mn-text"
            :disabled="hashtagLoadingMore"
            @click="loadMoreHashtagPosts"
          >
            {{ hashtagLoadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
          </button>
        </template>

        <!-- Post Detail & Replies -->
        <template v-else-if="activeView === 'post'">
          <div v-if="detailLoading && !detailPost" class="zuno-empty-card mn-text">
            ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…
          </div>

          <template v-else-if="detailPost">
            <!-- When opening a reply from a notification, offer a one-click jump back to the original post -->
            <button
              v-if="detailPost.reply_to_post_id"
              type="button"
              class="zuno-thread-parent-bar"
              @click="openPostDetail(detailPost.root_post_id || detailPost.reply_to_post_id)"
            >
              <span>↑</span>
              <span class="mn-text">ᠡᠬᠢ ᠨᠡᠢᠲᠡᠯᠡᠯ</span>
            </button>

            <PostCard
              :post="detailPost"
              :current-user-id="auth.user.value?.user_id"
              :is-detail="true"
              @open-post-by-id="openPostDetail($event)"
              @open-profile="openProfile($event)"
              @open-hashtag="openHashtag($event)"
              @toggle-like="handleToggleLike"
              @toggle-repost="handleToggleRepost"
              @quote="openCompose({ quotePost: $event })"
              @reply="openCompose({ replyTo: $event })"
              @report="openReport('post', $event.post_id, '@' + $event.author.username)"
              @delete="deleteCandidate = $event"
              @share="handleSharePost"
              @toggle-bookmark="handleToggleBookmark"
              @edit="openCompose({ editPost: $event })"
              @share-dm="openShareDm"
              @open-lightbox="lightbox = $event"
            />

            <div class="zuno-replies-divider">
              <span class="zuno-replies-label mn-text">
                ᠬᠠᠷᠢᠭᠤ ({{ detailPost.reply_count }})
              </span>
              <button
                type="button"
                class="zuno-vbtn primary mn-text"
                @click="openCompose({ replyTo: detailPost })"
              >
                ᠬᠠᠷᠢᠭᠤᠯᠬᠤ
              </button>
            </div>

            <div v-if="!detailLoading && detailReplies.length === 0" class="zuno-empty-card mn-text">
              ᠬᠠᠷᠢᠭᠤ ᠦᠭᠡᠢ
            </div>

            <template v-for="rep in detailReplies" :key="rep.post_id">
              <PostCard
                :post="rep"
                :current-user-id="auth.user.value?.user_id"
                :is-reply-item="true"
                @open-post-by-id="openPostDetail($event)"
                @open-profile="openProfile($event)"
                @open-hashtag="openHashtag($event)"
                @toggle-like="handleToggleLike"
                @toggle-repost="handleToggleRepost"
                @quote="openCompose({ quotePost: $event })"
                @reply="openCompose({ replyTo: $event })"
                @report="openReport('post', $event.post_id, '@' + $event.author.username)"
                @delete="deleteCandidate = $event"
                @share="handleSharePost"
                @toggle-bookmark="handleToggleBookmark"
                @edit="openCompose({ editPost: $event })"
                @share-dm="openShareDm"
                @open-lightbox="lightbox = $event"
              />

              <!-- To the right of a first-level comment: expand / collapse nested replies in place -->
              <template
                v-if="
                  !detailPost.reply_to_post_id &&
                  (rep.reply_count > 0 || (subRepliesByParent[rep.post_id]?.items.length ?? 0) > 0)
                "
              >
                <button
                  v-if="!subRepliesByParent[rep.post_id]?.expanded"
                  type="button"
                  class="zuno-subreply-toggle"
                  @click="toggleSubReplies(rep)"
                >
                  <span class="zuno-subreply-toggle__ico">↳</span>
                  <span class="mn-text">
                    {{ rep.reply_count }} ᠬᠠᠷᠢᠭᠤ ᠦᠵᠡᠬᠦ
                  </span>
                </button>

                <section v-else class="zuno-subreply-group">
                  <div v-if="subRepliesByParent[rep.post_id]?.loading" class="zuno-subreply-loading mn-text">
                    ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…
                  </div>

                  <PostCard
                    v-for="sub in subRepliesByParent[rep.post_id]?.items ?? []"
                    :key="sub.post_id"
                    :post="sub"
                    :current-user-id="auth.user.value?.user_id"
                    :is-sub-reply="true"
                    :parent-comment-id="rep.post_id"
                    @open-post-by-id="openPostDetail($event)"
                    @open-profile="openProfile($event)"
                    @open-hashtag="openHashtag($event)"
                    @toggle-like="handleToggleLike"
                    @toggle-repost="handleToggleRepost"
                    @quote="openCompose({ quotePost: $event })"
                    @reply="openCompose({ replyTo: $event })"
                    @report="openReport('post', $event.post_id, '@' + $event.author.username)"
                    @delete="deleteCandidate = $event"
                    @share="handleSharePost"
                    @toggle-bookmark="handleToggleBookmark"
                    @edit="openCompose({ editPost: $event })"
                    @share-dm="openShareDm"
                    @open-lightbox="lightbox = $event"
                  />

                  <div class="zuno-subreply-controls">
                    <button
                      v-if="subRepliesByParent[rep.post_id]?.hasMore"
                      type="button"
                      class="zuno-vbtn mn-text"
                      :disabled="subRepliesByParent[rep.post_id]?.loadingMore"
                      @click="loadMoreSubReplies(rep.post_id)"
                    >
                      {{ subRepliesByParent[rep.post_id]?.loadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
                    </button>
                    <button
                      type="button"
                      class="zuno-vbtn mn-text"
                      @click="toggleSubReplies(rep)"
                    >
                      ᠬᠤᠷᠢᠶᠠᠬᠤ
                    </button>
                  </div>
                </section>
              </template>
            </template>

            <button
              v-if="detailHasMore"
              type="button"
              class="zuno-vbtn zuno-load-more mn-text"
              :disabled="detailLoadingMore"
              @click="loadMoreReplies"
            >
              {{ detailLoadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
            </button>
          </template>
        </template>

        <!-- User Profile -->
        <ProfileView
          v-else-if="activeView === 'profile'"
          :profile="profileData"
          :current-user-id="auth.user.value?.user_id"
          :active-tab="profileTab"
          :posts="profilePosts"
          :users="profileUsers"
          :loading="profileLoading"
          :has-more="profileHasMore"
          :loading-more="profileLoadingMore"
          :follow-busy="followBusy"
          @select-tab="loadProfileTab($event, true)"
          @toggle-follow="handleToggleFollow"
          @toggle-block="handleToggleBlock"
          @toggle-mute="handleToggleMute"
          @open-blocks="openBlocksSheet"
          @report-user="profileData && openReport('user', profileData.user_id, '@' + profileData.username)"
          @edit-profile="editProfileOpen = true"
          @message-user="profileData && openMessages(profileData.user_id)"
          @share-post="handleSharePost"
          @open-profile="openProfile($event)"
          @open-post="openPostDetail($event)"
          @open-post-by-id="openPostDetail($event)"
          @open-hashtag="openHashtag($event)"
          @toggle-like="handleToggleLike"
          @toggle-repost="handleToggleRepost"
          @quote-post="openCompose({ quotePost: $event })"
          @reply="openCompose({ replyTo: $event })"
          @report-post="openReport('post', $event.post_id, '@' + $event.author.username)"
          @delete-post="deleteCandidate = $event"
          @toggle-bookmark="handleToggleBookmark"
          @edit-post="openCompose({ editPost: $event })"
          @share-dm="openShareDm"
          @load-more="loadProfileTab(profileTab, false)"
          @open-lightbox="lightbox = $event"
        />

        <!-- Bookmarks -->
        <template v-else-if="activeView === 'bookmarks'">
          <div v-if="bookmarksLoading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
          <div v-else-if="bookmarksItems.length === 0" class="zuno-empty-card mn-text">ᠬᠠᠳᠠᠭᠠᠯᠠᠭᠰᠠᠨ ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ</div>
          <PostCard
            v-for="item in bookmarksItems"
            :key="item.post_id"
            :post="item"
            :current-user-id="auth.user.value?.user_id"
            @open-post="openPostDetail($event)"
            @open-post-by-id="openPostDetail($event)"
            @open-profile="openProfile($event)"
            @open-hashtag="openHashtag($event)"
            @toggle-like="handleToggleLike"
            @toggle-repost="handleToggleRepost"
            @quote="openCompose({ quotePost: $event })"
            @reply="openCompose({ replyTo: $event })"
            @report="openReport('post', $event.post_id, '@' + $event.author.username)"
            @delete="deleteCandidate = $event"
            @share="handleSharePost"
            @toggle-bookmark="handleToggleBookmark"
            @edit="openCompose({ editPost: $event })"
            @share-dm="openShareDm"
            @open-lightbox="lightbox = $event"
          />
          <button
            v-if="bookmarksHasMore"
            type="button"
            class="zuno-vbtn zuno-load-more mn-text"
            :disabled="bookmarksLoadingMore"
            @click="loadBookmarks(false)"
          >
            {{ bookmarksLoadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
          </button>
        </template>

        <SettingsView
          v-else-if="activeView === 'settings' && auth.user.value"
          :user="auth.user.value"
          :theme="theme"
          :can-install="pwa.canInstall.value"
          :is-standalone="pwa.isStandalone.value"
          :is-ios-safari="pwa.isIosSafari.value"
          :push-supported="webPush.supported.value"
          :push-server-enabled="webPush.serverEnabled.value"
          :push-permission="webPush.permission.value"
          :push-subscribed="webPush.subscribed.value"
          :push-busy="webPush.busy.value"
          :push-error="webPush.error.value"
          @toggle-theme="toggleTheme"
          @install-app="pwa.installApp"
          @toggle-push="webPush.togglePush"
          @edit-profile="editProfileOpen = true"
          @open-blocks="openBlocksSheet"
          @open-mutes="openMutesSheet"
          @open-bookmarks="handleNavigate('bookmarks')"
          @open-admin="handleNavigate('admin')"
          @logout="handleLogout"
        />

        <AdminReportsView
          v-else-if="activeView === 'admin' && auth.user.value?.is_admin"
          :api="api"
          @open-post-by-id="openPostDetail($event)"
          @open-profile="openProfile($event)"
          @toast="(text, kind) => showToast(text, kind || 'info')"
        />
      </div>
    </main>
  </div>

  <!-- Sheets & Overlays -->
  <Teleport to="body">
    <ComposeSheet
      v-if="composeOpen"
      :reply-to="composeReplyTarget"
      :quote-post="composeQuoteTarget"
      :edit-post="composeEditTarget"
      :initial-external-ref="composeExternalRef"
      :initial-text="composeInitialText"
      :get-optional-token="auth.getOptionalAccessToken"
      :submit-post="handleSubmitPost"
      @close="closeCompose"
    />

    <EditProfileSheet
      v-if="editProfileOpen && auth.user.value"
      :profile="auth.user.value"
      :get-optional-token="auth.getOptionalAccessToken"
      :save-profile="handleSaveProfile"
      @close="editProfileOpen = false"
    />

    <ReportSheet
      v-if="reportTarget"
      :target-type="reportTarget.targetType"
      :target-id="reportTarget.targetId"
      :target-label="reportTarget.label"
      :submit-report="handleSubmitReport"
      @close="reportTarget = null"
    />

    <NotificationDrawer
      v-if="notif.drawerOpen.value"
      :mode="notif.mode.value"
      :items="notif.items.value"
      :total-unread="notif.totalUnread.value"
      :loading="notif.loading.value"
      :loading-more="notif.loadingMore.value"
      :has-more="Boolean(notif.nextCursor.value)"
      :prefs-loading="notif.prefsLoading.value"
      :prefs-error="notif.prefsError.value"
      :saving-pref-keys="notif.savingPrefKeys.value"
      :resolve-preference="notif.resolvePreference"
      :is-standalone="pwa.isStandalone.value"
      :is-ios-safari="pwa.isIosSafari.value"
      :can-install-pwa="pwa.canInstall.value"
      :push-supported="webPush.supported.value"
      :push-server-enabled="webPush.serverEnabled.value"
      :push-permission="webPush.permission.value"
      :push-subscribed="webPush.subscribed.value"
      :push-busy="webPush.busy.value"
      :push-error="webPush.error.value"
      @close="notif.drawerOpen.value = false"
      @set-mode="(m) => { notif.setDrawerMode(m); if (m === 'preferences') void webPush.refreshState(); }"
      @open-item="handleOpenNotification"
      @delete-item="notif.deleteItem"
      @mark-all-read="notif.markAllRead"
      @load-more="notif.loadInbox(false)"
      @update-preference="notif.updatePreference"
      @toggle-push="webPush.togglePush"
      @install-app="pwa.installApp"
    />

    <BlocksSheet
      v-if="blocksOpen"
      :items="blockedUsers"
      :loading="blocksLoading"
      :busy-id="unblockingId"
      @unblock="handleUnblockFromSheet"
      @close="blocksOpen = false"
    />

    <MutesSheet
      v-if="mutesOpen"
      :items="mutedUsers"
      :loading="mutesLoading"
      :busy-id="unmutingId"
      @unmute="handleUnmuteFromSheet"
      @close="mutesOpen = false"
    />

    <SharePostSheet
      v-if="shareDmPost && auth.user.value"
      :post="shareDmPost"
      :api="api"
      :current-user-id="auth.user.value.user_id"
      :get-optional-token="auth.getOptionalAccessToken"
      @sent="(label) => showToast(`Sent to ${label}`)"
      @close="shareDmPost = null"
    />

    <!-- Vertical delete confirm dialog -->
    <div
      v-if="deleteCandidate"
      class="zuno-confirm-backdrop"
      @click.self="!deleteBusy && (deleteCandidate = null)"
    >
      <div class="zuno-confirm-card" role="alertdialog" aria-modal="true">
        <h4 class="zuno-sheet-title mn-text">ᠨᠡᠢᠲᠡᠯᠡᠯ ᠤᠰᠠᠳᠬᠠᠬᠤ</h4>
        <div class="zuno-confirm-actions">
          <button
            type="button"
            class="zuno-sheet-btn danger-solid mn-text"
            :disabled="deleteBusy"
            @click="confirmDeletePost"
          >
            ᠤᠰᠠᠳᠬᠠᠬᠤ
          </button>
          <button
            type="button"
            class="zuno-sheet-btn mn-text"
            :disabled="deleteBusy"
            @click="deleteCandidate = null"
          >
            ᠪᠣᠯᠢᠬᠤ
          </button>
        </div>
      </div>
    </div>

    <!-- Toast -->
    <div v-if="toast" class="zuno-toast" :class="`is-${toast.kind}`" role="status">
      {{ toast.text }}
    </div>

    <!-- Image Lightbox -->
    <div v-if="lightbox" class="zuno-lightbox" @click.self="lightbox = null">
      <button type="button" class="zuno-lightbox__close" aria-label="Close" @click="lightbox = null">
        ×
      </button>
      <button
        v-if="lightbox.urls.length > 1 && lightbox.index > 0"
        type="button"
        class="zuno-lightbox__nav zuno-lightbox__nav--prev"
        @click="lightbox.index -= 1"
      >
        ‹
      </button>
      <img :src="lightbox.urls[lightbox.index]" class="zuno-lightbox__img" alt="" />
      <button
        v-if="lightbox.urls.length > 1 && lightbox.index < lightbox.urls.length - 1"
        type="button"
        class="zuno-lightbox__nav zuno-lightbox__nav--next"
        @click="lightbox.index += 1"
      >
        ›
      </button>
    </div>

    <!-- Offline indicator -->
    <div v-if="!pwa.isOnline.value" class="zuno-pwa-banner is-offline" role="status">
      <span>Offline · ᠰᠦᠯᠵᠢᠶ᠎ᠡ ᠲᠠᠰᠤᠷᠠᠭᠰᠠᠨ</span>
    </div>

    <!-- New Service Worker version available -->
    <div v-else-if="pwa.needRefresh.value" class="zuno-pwa-banner" role="status">
      <span>New version ready</span>
      <button type="button" class="zuno-pwa-btn primary" @click="pwa.applyUpdate">
        Reload
      </button>
      <button type="button" class="zuno-pwa-btn" @click="pwa.dismissUpdate">
        ×
      </button>
    </div>
  </Teleport>
</template>
