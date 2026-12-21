<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { useAuth } from './composables/useAuth';
import { useNotifications } from './composables/useNotifications';
import type { NotificationItem } from './api/notifications';
import {
  ZunoApiClient,
  type BlockedUser,
  type HashtagItem,
  type PostItem,
  type PostVisibility,
  type ReportReason,
  type ReportTargetType,
  type UpdateProfilePayload,
  type UserCard,
  type UserProfile,
} from './api/zuno';
import NavRail, { type NavTab } from './components/NavRail.vue';
import PostCard from './components/PostCard.vue';
import ProfileView, { type ProfileTab } from './components/ProfileView.vue';
import ComposeSheet from './components/ComposeSheet.vue';
import EditProfileSheet from './components/EditProfileSheet.vue';
import SearchView from './components/SearchView.vue';
import ReportSheet from './components/ReportSheet.vue';
import BlocksSheet from './components/BlocksSheet.vue';
import MessagesView from './components/MessagesView.vue';
import NotificationDrawer from './components/NotificationDrawer.vue';
import { copyText } from './utils/clipboard';

const auth = useAuth();
const api = new ZunoApiClient(auth.getOptionalAccessToken);

const activeView = ref<NavTab>('explore');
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
const messagePeerUserId = ref('');
let viewSeq = 0;

function showError(err: unknown): void {
  showToast(err instanceof Error ? err.message : String(err), 'error');
}

const headerTitle = computed(() => {
  if (activeView.value === 'following') return 'ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠭ᠎ᠠ';
  if (activeView.value === 'explore') return 'ᠨᠡᠭᠡᠭᠡᠬᠦ';
  if (activeView.value === 'search') return 'ᠬᠠᠢᠯᠲᠠ';
  if (activeView.value === 'hashtag') return `#${activeHashtagMeta.value?.name || activeHashtagName.value}`;
  if (activeView.value === 'post') return 'ᠨᠡᠢᠲᠡᠯᠡᠯ';
  if (activeView.value === 'messages') return 'ᠵᠤᠷᠪᠤᠰ';
  return profileData.value?.display_name || profileData.value?.username || 'ᠨᠢᠭᠤᠷ';
});

function pushPath(path: string): void {
  if (window.location.pathname !== path) {
    window.history.pushState({}, '', path);
  }
}

async function refreshTrending(): Promise<void> {
  try {
    trendingTags.value = await api.getTrendingHashtags(10);
  } catch {
    // Non-fatal
  }
}

async function loadFeed(kind: 'explore' | 'following', reset = true): Promise<void> {
  let seq: number;
  if (reset) {
    seq = ++viewSeq;
    activeView.value = kind;
    feedLoading.value = true;
    feedCursor.value = '';
  } else {
    if (!feedHasMore.value || feedLoadingMore.value) return;
    seq = viewSeq;
    feedLoadingMore.value = true;
  }

  try {
    const res =
      kind === 'following'
        ? await api.getFollowingFeed(reset ? '' : feedCursor.value, 20)
        : await api.getExploreFeed(reset ? '' : feedCursor.value, 20);
    if (seq !== viewSeq) return;

    feedItems.value = reset ? res.items : [...feedItems.value, ...res.items];
    feedCursor.value = res.nextCursor;
    feedHasMore.value = res.hasMore;
  } catch (err) {
    if (seq !== viewSeq) return;
    showError(err);
  } finally {
    if (seq === viewSeq) {
      feedLoading.value = false;
      feedLoadingMore.value = false;
    }
  }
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

function handleNavigate(tab: 'explore' | 'following' | 'search' | 'profile' | 'messages'): void {
  if (tab === 'explore') {
    pushPath('/explore');
    void Promise.all([loadFeed('explore', true), refreshTrending()]);
  } else if (tab === 'following') {
    if (!auth.user.value) {
      auth.login();
      return;
    }
    pushPath('/home');
    void loadFeed('following', true);
  } else if (tab === 'search') {
    activeView.value = 'search';
    pushPath('/search');
    void refreshTrending();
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
  if (!auth.user.value) {
    auth.login();
    return;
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

function openCompose(opts?: { replyTo?: PostItem | null; quotePost?: PostItem | null }): void {
  if (!auth.user.value) {
    auth.login();
    return;
  }
  composeReplyTarget.value = opts?.replyTo ?? null;
  composeQuoteTarget.value = opts?.quotePost ?? null;
  composeOpen.value = true;
}

function closeCompose(): void {
  composeOpen.value = false;
  composeReplyTarget.value = null;
  composeQuoteTarget.value = null;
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
}

async function handleSubmitPost(payload: {
  content: string;
  visibility: PostVisibility;
  media: Array<{ file_id: string }>;
  replyToPostId?: string;
  quotePostId?: string;
  idempotencyKey: string;
}): Promise<void> {
  if (payload.replyToPostId) {
    const reply = await api.createReply(payload.replyToPostId, {
      content: payload.content,
      visibility: payload.visibility,
      media: payload.media,
      idempotencyKey: payload.idempotencyKey,
    });
    syncPostAcrossLists(payload.replyToPostId, (p) => ({
      ...p,
      reply_count: p.reply_count + 1,
    }));
    if (detailPost.value?.post_id === payload.replyToPostId) {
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
    if (activeView.value === 'following' || (activeView.value === 'explore' && created.visibility === 'public')) {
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
    idempotencyKey: payload.idempotencyKey,
  });

  if (activeView.value === 'following' || (activeView.value === 'explore' && created.visibility === 'public')) {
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
    if (target.reply_to_post_id) {
      syncPostAcrossLists(target.reply_to_post_id, (p) => ({
        ...p,
        reply_count: Math.max(0, p.reply_count - 1),
      }));
    }
    if (detailPost.value?.post_id === target.post_id) {
      handleNavigate(auth.user.value ? 'following' : 'explore');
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

async function handleSaveProfile(payload: UpdateProfilePayload): Promise<void> {
  const updated = await api.updateMe(payload);
  auth.setUser(updated);
  if (profileData.value?.user_id === updated.user_id) {
    profileData.value = updated;
    profileIdentifier.value = updated.username;
    pushPath(`/u/${encodeURIComponent(updated.username)}`);
  }
  showToast('Profile updated');
}

async function handleLogout(): Promise<void> {
  notif.drawerOpen.value = false;
  closeCompose();
  editProfileOpen.value = false;
  reportTarget.value = null;
  blocksOpen.value = false;
  deleteCandidate.value = null;
  lightbox.value = null;
  messagePeerUserId.value = '';
  await auth.logout();
  pushPath('/explore');
  await Promise.all([loadFeed('explore', true), refreshTrending()]);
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
    await refreshTrending();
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
  if (path === '/home' && auth.user.value) {
    await loadFeed('following', true);
    return;
  }
  if (path === '/' && auth.user.value) {
    await loadFeed('following', true);
    return;
  }
  await Promise.all([loadFeed('explore', true), refreshTrending()]);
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
}

onMounted(async () => {
  window.addEventListener('popstate', routeFromLocation);
  window.addEventListener('keydown', onGlobalKeydown);
  await auth.init();
  await routeFromLocation();
});

onBeforeUnmount(() => {
  window.removeEventListener('popstate', routeFromLocation);
  window.removeEventListener('keydown', onGlobalKeydown);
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
    <NavRail
      :active-tab="activeView"
      :user="auth.user.value"
      :unread-count="notif.totalUnread.value"
      @navigate="handleNavigate"
      @compose="openCompose()"
      @open-notifications="openNotifications"
      @open-blocks="openBlocksSheet"
      @login="auth.login"
      @logout="handleLogout"
    />

    <!-- Vertical view title spine -->
    <aside class="zuno-view-spine">
      <button
        v-if="activeView === 'post' || activeView === 'hashtag' || (activeView === 'profile' && profileData?.user_id !== auth.user.value?.user_id)"
        type="button"
        class="zuno-icon-btn"
        title="Back"
        @click="handleNavigate(auth.user.value ? 'following' : 'explore')"
      >
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <polyline points="15 18 9 12 15 6" />
        </svg>
      </button>

      <h1 class="zuno-view-title mn-text">{{ headerTitle }}</h1>

      <div class="zuno-spine-tools">
        <button
          v-if="activeView === 'explore' || activeView === 'following'"
          type="button"
          class="zuno-icon-btn"
          title="Refresh"
          @click="loadFeed(activeView, true)"
        >
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="23 4 23 10 17 10" />
            <path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" />
          </svg>
        </button>
      </div>
    </aside>

    <!-- Main vertical-lr horizontal scrolling reading surface -->
    <main class="mn-surface zuno-stream" data-mn-drag>
      <div class="mn-surface-inner mn-columns zuno-stream-inner">
        <!-- Explore / Following Feed -->
        <template v-if="activeView === 'explore' || activeView === 'following'">
          <section v-if="!auth.user.value && activeView === 'explore'" class="zuno-hero-card">
            <div class="zuno-hero-badge mn-text">ᠵ</div>
            <h2 class="zuno-hero-title mn-text">ᠵᠦᠨᠣ · Zuno</h2>
            <p class="zuno-hero-sub">Таны дуу хоолой. Таны ертөнц.</p>
            <button type="button" class="zuno-vbtn primary mn-text" @click="auth.login">
              ᠨᠡᠪᠲᠡᠷᠡᠬᠦ
            </button>
          </section>

          <section
            v-if="activeView === 'explore' && trendingTags.length > 0"
            class="zuno-trending-card"
          >
            <h3 class="zuno-trending-title mn-text">ᠣᠨᠴᠠᠯᠠᠬᠤ ᠰᠡᠳᠦᠪ</h3>
            <div class="zuno-trending-list">
              <button
                v-for="tag in trendingTags"
                :key="tag.hashtag_id"
                type="button"
                class="zuno-tag-chip"
                @click="openHashtag(tag.name)"
              >
                <span :class="/[\u1800-\u18AF]/.test(tag.name) ? 'mn-text' : 'is-sideways'">#{{ tag.name }}</span>
                <span class="zuno-tag-count">{{ tag.post_count }}</span>
              </button>
            </div>
          </section>

          <div v-if="feedLoading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>

          <div v-else-if="feedItems.length === 0" class="zuno-empty-card">
            <span class="mn-text">
              {{
                activeView === 'following'
                  ? 'ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠭ᠎ᠠ ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ\u202Fᠶᠢᠨ ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ'
                  : 'ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ'
              }}
            </span>
            <button
              v-if="activeView === 'following'"
              type="button"
              class="zuno-vbtn primary mn-text"
              @click="handleNavigate('explore')"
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
            @open-lightbox="lightbox = $event"
          />

          <button
            v-if="feedHasMore"
            type="button"
            class="zuno-vbtn zuno-load-more mn-text"
            :disabled="feedLoadingMore"
            @click="loadFeed(activeView, false)"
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
          :search-posts="(q, c, s) => api.searchPosts(q, c, 20, s)"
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
          @open-lightbox="lightbox = $event"
        />

        <!-- Hashtag timeline -->
        <template v-else-if="activeView === 'hashtag'">
          <section class="zuno-hashtag-header">
            <h3 class="zuno-trending-title mn-text">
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

            <PostCard
              v-for="rep in detailReplies"
              :key="rep.post_id"
              :post="rep"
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
              @open-lightbox="lightbox = $event"
            />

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
          @load-more="loadProfileTab(profileTab, false)"
          @open-lightbox="lightbox = $event"
        />

        <MessagesView
          v-else-if="activeView === 'messages' && auth.user.value"
          :api="api"
          :current-user="auth.user.value"
          :get-optional-token="auth.getOptionalAccessToken"
          :initial-peer-user-id="messagePeerUserId"
          @open-post-by-id="openPostDetail($event)"
          @open-profile="openProfile($event)"
          @error="showError"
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
      :app-filter="notif.appFilter.value"
      :total-unread="notif.totalUnread.value"
      :loading="notif.loading.value"
      :loading-more="notif.loadingMore.value"
      :has-more="Boolean(notif.nextCursor.value)"
      :prefs-loading="notif.prefsLoading.value"
      :prefs-error="notif.prefsError.value"
      :saving-key="notif.savingKey.value"
      :mandatory-types="notif.mandatoryTypes.value"
      :resolve-pref="notif.resolvePref"
      @close="notif.drawerOpen.value = false"
      @set-mode="(m) => { notif.mode.value = m; m === 'preferences' ? notif.loadPreferences() : notif.loadInbox(true); }"
      @select-app="(id) => { notif.appFilter.value = id; }"
      @open-item="handleOpenNotification"
      @delete-item="notif.deleteItem"
      @mark-all-read="notif.markAllRead"
      @load-more="notif.loadInbox(false)"
      @toggle-pref="(p) => notif.togglePref(p.notifType, p.field)"
    />

    <BlocksSheet
      v-if="blocksOpen"
      :items="blockedUsers"
      :loading="blocksLoading"
      :busy-id="unblockingId"
      @unblock="handleUnblockFromSheet"
      @close="blocksOpen = false"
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
  </Teleport>
</template>
