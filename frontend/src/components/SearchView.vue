<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import type {
  HashtagItem,
  PaginatedResult,
  PostItem,
  SearchPostsFilters,
  UserSearchCard,
} from '../api/zuno';
import VerticalTextInput from './VerticalTextInput.vue';
import PostCard from './PostCard.vue';
import AvatarInitial from './AvatarInitial.vue';

export type SearchTab = 'posts' | 'users' | 'hashtags';
type InputHandle = InstanceType<typeof VerticalTextInput> | null;

const props = defineProps<{
  currentUserId?: string;
  trending: HashtagItem[];
  suggested: UserSearchCard[];
  searchPosts: (
    q: string,
    cursor: string,
    signal: AbortSignal,
    filters?: SearchPostsFilters,
  ) => Promise<PaginatedResult<PostItem>>;
  searchUsers: (q: string, cursor: string, signal: AbortSignal) => Promise<PaginatedResult<UserSearchCard>>;
  searchHashtags: (q: string, signal: AbortSignal) => Promise<HashtagItem[]>;
}>();

const emit = defineEmits<{
  openPost: [post: PostItem];
  openPostById: [postId: string];
  openProfile: [username: string];
  openHashtag: [name: string];
  toggleLike: [post: PostItem];
  toggleRepost: [post: PostItem];
  quote: [post: PostItem];
  reply: [post: PostItem];
  report: [post: PostItem];
  deletePost: [post: PostItem];
  share: [post: PostItem];
  toggleBookmark: [post: PostItem];
  edit: [post: PostItem];
  shareDm: [post: PostItem];
  openLightbox: [payload: { urls: string[]; index: number }];
}>();

const tab = ref<SearchTab>('posts');
const query = ref('');
const showAdvanced = ref(false);
const filterAuthor = ref('');
const filterHasMedia = ref(false);
const filterRange = ref<'' | '7d' | '30d'>('');
const queryInputRef = ref<InputHandle>(null);
const authorInputRef = ref<InputHandle>(null);
const loading = ref(false);
const loadingMore = ref(false);
const hasSearched = ref(false);
const error = ref('');

const postHits = ref<PostItem[]>([]);
const userHits = ref<UserSearchCard[]>([]);
const tagHits = ref<HashtagItem[]>([]);
const nextCursor = ref('');
const hasMore = ref(false);

let debounceTimer = 0;
let activeController: AbortController | null = null;

const hasPostFilters = computed(() =>
  Boolean(filterAuthor.value.trim() || filterHasMedia.value || filterRange.value),
);

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

function cancelPending(): void {
  window.clearTimeout(debounceTimer);
  activeController?.abort();
  activeController = null;
}

function resetResults(): void {
  postHits.value = [];
  userHits.value = [];
  tagHits.value = [];
  nextCursor.value = '';
  hasMore.value = false;
  hasSearched.value = false;
  error.value = '';
  loading.value = false;
  loadingMore.value = false;
}

async function runSearch(reset = true): Promise<void> {
  const q = query.value.trim();
  if (!q && !(tab.value === 'posts' && hasPostFilters.value)) {
    cancelPending();
    resetResults();
    return;
  }

  if (!reset && (!hasMore.value || loadingMore.value)) return;

  if (reset) {
    cancelPending();
    loading.value = true;
    error.value = '';
  } else {
    loadingMore.value = true;
    error.value = '';
  }

  const controller = new AbortController();
  activeController = controller;

  try {
    const cur = reset ? '' : nextCursor.value;
    if (tab.value === 'posts') {
      const afterIso =
        filterRange.value === '7d'
          ? new Date(Date.now() - 7 * 86_400_000).toISOString()
          : filterRange.value === '30d'
            ? new Date(Date.now() - 30 * 86_400_000).toISOString()
            : undefined;
      const res = await props.searchPosts(q, cur, controller.signal, {
        author: filterAuthor.value.trim() || undefined,
        hasMedia: filterHasMedia.value || undefined,
        after: afterIso,
      });
      if (controller.signal.aborted) return;
      postHits.value = reset ? res.items : [...postHits.value, ...res.items];
      nextCursor.value = res.nextCursor;
      hasMore.value = res.hasMore;
    } else if (tab.value === 'users') {
      const res = await props.searchUsers(q, cur, controller.signal);
      if (controller.signal.aborted) return;
      userHits.value = reset ? res.items : [...userHits.value, ...res.items];
      nextCursor.value = res.nextCursor;
      hasMore.value = res.hasMore;
    } else {
      const items = await props.searchHashtags(q, controller.signal);
      if (controller.signal.aborted) return;
      tagHits.value = items;
      nextCursor.value = '';
      hasMore.value = false;
    }
    hasSearched.value = true;
  } catch (err) {
    if (controller.signal.aborted || (err as { name?: string })?.name === 'AbortError') return;
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    if (activeController === controller) {
      activeController = null;
      loading.value = false;
      loadingMore.value = false;
    }
  }
}

async function submitSearch(): Promise<void> {
  await queryInputRef.value?.commitPending();
  await authorInputRef.value?.commitPending();
  await runSearch(true);
}

function selectTab(next: SearchTab): void {
  if (tab.value === next) return;
  cancelPending();
  tab.value = next;
  nextCursor.value = '';
  hasMore.value = false;
  error.value = '';
  if (query.value.trim() || (next === 'posts' && hasPostFilters.value)) {
    void runSearch(true);
  } else {
    hasSearched.value = false;
  }
}

function patchPost(postId: string, updater: (p: PostItem) => PostItem): void {
  postHits.value = postHits.value.map((p) => (p.post_id === postId ? updater(p) : p));
}

function removePost(postId: string): void {
  postHits.value = postHits.value.filter((p) => p.post_id !== postId);
}

function removeAuthorPosts(authorId: string): void {
  postHits.value = postHits.value.filter((p) => p.author_id !== authorId);
  userHits.value = userHits.value.filter((u) => u.user_id !== authorId);
}

defineExpose({ patchPost, removePost, removeAuthorPosts });

watch(query, () => {
  window.clearTimeout(debounceTimer);
  const q = query.value.trim();
  if (!q && !(tab.value === 'posts' && hasPostFilters.value)) {
    void runSearch(true);
    return;
  }
  if (tab.value === 'posts' && !hasPostFilters.value && Array.from(q).length < 2) {
    error.value = '';
    return;
  }
  debounceTimer = window.setTimeout(() => {
    void runSearch(true);
  }, 300);
});

watch([filterAuthor, filterHasMedia, filterRange], () => {
  if (tab.value !== 'posts') return;
  window.clearTimeout(debounceTimer);
  debounceTimer = window.setTimeout(() => {
    void runSearch(true);
  }, 300);
});

onBeforeUnmount(cancelPending);
</script>

<template>
  <!-- Search input & category tabs panel -->
  <section class="zuno-search-panel">
    <div class="zuno-profile-tabs" role="tablist">
      <button
        type="button"
        role="tab"
        class="zuno-tab-btn mn-text"
        :class="{ active: tab === 'posts' }"
        @click="selectTab('posts')"
      >
        ᠨᠡᠢᠲᠡᠯᠡᠯ
      </button>
      <button
        type="button"
        role="tab"
        class="zuno-tab-btn mn-text"
        :class="{ active: tab === 'users' }"
        @click="selectTab('users')"
      >
        ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ
      </button>
      <button
        type="button"
        role="tab"
        class="zuno-tab-btn mn-text"
        :class="{ active: tab === 'hashtags' }"
        @click="selectTab('hashtags')"
      >
        ᠰᠡᠳᠦᠪ
      </button>
    </div>

    <div class="zuno-search-input-box">
      <div class="zuno-search-col">
        <VerticalTextInput
          ref="queryInputRef"
          v-model="query"
          :autofocus="true"
          placeholder="ᠬᠠᠢᠬᠤ ᠦᠭᠡ…"
          @submit="submitSearch"
        />

        <div class="zuno-search-actions">
          <button
            type="button"
            class="zuno-vbtn primary mn-text"
            :disabled="loading"
            @mousedown.prevent
            @click="submitSearch"
          >
            ᠬᠠᠢᠬᠤ
          </button>
          <button
            v-if="tab === 'posts'"
            type="button"
            class="zuno-vbtn mn-text"
            :class="{ 'is-active-opt': showAdvanced || hasPostFilters }"
            @click="showAdvanced = !showAdvanced"
          >
            ᠰᠢᠭᠦᠭᠦᠷ
          </button>
        </div>
      </div>

      <div v-if="tab === 'posts' && showAdvanced" class="zuno-search-col is-advanced">
        <VerticalTextInput
          ref="authorInputRef"
          v-model="filterAuthor"
          placeholder="@author"
          @submit="submitSearch"
        />
        <div class="zuno-search-actions">
          <button
            type="button"
            class="zuno-vbtn mn-text"
            :class="{ 'is-active-opt': filterHasMedia }"
            @click="filterHasMedia = !filterHasMedia"
          >
            ᠵᠢᠷᠤᠭ
          </button>
          <button
            type="button"
            class="zuno-vbtn is-sideways"
            :class="{ 'is-active-opt': filterRange === '7d' }"
            @click="filterRange = filterRange === '7d' ? '' : '7d'"
          >
            7d
          </button>
          <button
            type="button"
            class="zuno-vbtn is-sideways"
            :class="{ 'is-active-opt': filterRange === '30d' }"
            @click="filterRange = filterRange === '30d' ? '' : '30d'"
          >
            30d
          </button>
        </div>
      </div>
    </div>
  </section>

  <!-- Error / Loading / Empty -->
  <p v-if="error" class="zuno-sheet-error zuno-stream-error" role="alert">{{ error }}</p>

  <div v-else-if="loading" class="zuno-empty-card mn-text">ᠬᠠᠢᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>

  <!-- Default discovery state before typing: Trending Hashtags & Suggested Users -->
  <template v-else-if="!hasSearched">
    <section v-if="trending.length > 0" class="zuno-trending-card">
      <h3 class="zuno-trending-title mn-text">ᠣᠨᠴᠠᠯᠠᠬᠤ ᠰᠡᠳᠦᠪ</h3>
      <div class="zuno-trending-list" data-mn-scroll-x>
        <button
          v-for="tag in trending"
          :key="tag.hashtag_id"
          type="button"
          class="zuno-tag-chip"
          @click="emit('openHashtag', tag.name)"
        >
          <span :class="isMongolian(tag.name) ? 'mn-text' : 'is-sideways'">#{{ tag.name }}</span>
          <span class="zuno-tag-count">{{ tag.post_count }}</span>
        </button>
      </div>
    </section>

    <section v-if="suggested.length > 0" class="zuno-trending-card">
      <h3 class="zuno-trending-title mn-text">ᠰᠠᠨᠠᠯ ᠪᠣᠯᠭᠠᠬᠤ</h3>
      <div class="zuno-trending-list" data-mn-scroll-x>
        <button
          v-for="u in suggested"
          :key="u.user_id"
          type="button"
          class="zuno-tag-chip is-user"
          @click="emit('openProfile', u.username)"
        >
          <span class="zuno-suggest-avatar">
            <img v-if="u.avatar_url" :src="u.avatar_url" alt="" />
            <AvatarInitial v-else :name="u.display_name || u.username" />
          </span>
          <span
            class="zuno-suggest-name"
            :class="isMongolian(u.display_name || u.username) ? 'mn-text' : 'is-sideways'"
          >
            {{ u.display_name || u.username }}
          </span>
          <span
            class="zuno-post-handle"
            :class="{ 'mn-text is-mn-handle': isMongolian(u.username) }"
          >
            @{{ u.username }}
          </span>
          <span class="zuno-tag-count">{{ u.follower_count }}</span>
        </button>
      </div>
    </section>

    <div
      v-if="trending.length === 0 && suggested.length === 0"
      class="zuno-empty-card mn-text"
    >
      ᠦᠭᠡ ᠪᠢᠴᠢᠵᠦ ᠬᠠᠢᠬᠤ
    </div>
  </template>

  <!-- Post search hits -->
  <template v-else-if="tab === 'posts'">
    <div v-if="postHits.length === 0" class="zuno-empty-card mn-text">ᠢᠯᠡᠷᠡᠭᠰᠡᠨ ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ</div>
    <PostCard
      v-for="p in postHits"
      :key="p.post_id"
      :post="p"
      :current-user-id="currentUserId"
      @open-post="emit('openPost', $event)"
      @open-post-by-id="emit('openPostById', $event)"
      @open-profile="emit('openProfile', $event)"
      @open-hashtag="emit('openHashtag', $event)"
      @toggle-like="emit('toggleLike', $event)"
      @toggle-repost="emit('toggleRepost', $event)"
      @quote="emit('quote', $event)"
      @reply="emit('reply', $event)"
      @report="emit('report', $event)"
      @delete="emit('deletePost', $event)"
      @share="emit('share', $event)"
      @toggle-bookmark="emit('toggleBookmark', $event)"
      @edit="emit('edit', $event)"
      @share-dm="emit('shareDm', $event)"
      @open-lightbox="emit('openLightbox', $event)"
    />
  </template>

  <!-- User search hits -->
  <template v-else-if="tab === 'users'">
    <div v-if="userHits.length === 0" class="zuno-empty-card mn-text">ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ ᠣᠯᠳᠠᠭᠰᠠᠨ ᠦᠭᠡᠢ</div>
    <article
      v-for="u in userHits"
      :key="u.user_id"
      class="zuno-user-card"
      @click="emit('openProfile', u.username)"
    >
      <div class="zuno-user-card__head">
        <div class="zuno-post-avatar">
          <img v-if="u.avatar_url" :src="u.avatar_url" alt="" />
          <AvatarInitial v-else :name="u.display_name || u.username" />
        </div>
        <span
          class="zuno-post-author"
          :class="isMongolian(u.display_name || u.username) ? 'mn-text' : 'is-sideways'"
        >
          {{ u.display_name || u.username }}
        </span>
        <span
          class="zuno-post-handle"
          :class="{ 'mn-text is-mn-handle': isMongolian(u.username) }"
        >
          @{{ u.username }}
        </span>
        <span class="zuno-tag-count zuno-user-card__stat">{{ u.follower_count }}</span>
      </div>
      <p
        v-if="u.bio"
        class="zuno-user-card__bio"
        :class="isMongolian(u.bio) ? 'mn-text' : 'is-non-mongolian'"
      >
        {{ u.bio }}
      </p>
    </article>
  </template>

  <!-- Hashtag search hits -->
  <template v-else>
    <div v-if="tagHits.length === 0" class="zuno-empty-card mn-text">ᠰᠡᠳᠦᠪ ᠣᠯᠳᠠᠭᠰᠠᠨ ᠦᠭᠡᠢ</div>
    <button
      v-for="tag in tagHits"
      :key="tag.hashtag_id"
      type="button"
      class="zuno-tag-card"
      @click="emit('openHashtag', tag.name)"
    >
      <span class="zuno-tag-card__name" :class="isMongolian(tag.name) ? 'mn-text' : 'is-sideways'">
        #{{ tag.name }}
      </span>
      <span class="zuno-tag-count">{{ tag.post_count }}</span>
    </button>
  </template>

  <button
    v-if="hasMore"
    type="button"
    class="zuno-vbtn zuno-load-more mn-text"
    :disabled="loadingMore"
    @click="runSearch(false)"
  >
    {{ loadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
  </button>
</template>
