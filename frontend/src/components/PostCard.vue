<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref } from 'vue';
import type { PostItem } from '../api/zuno';
import { tokenizePostText } from '../utils/postText';
import AvatarInitial from './AvatarInitial.vue';

const AVATAR_PALETTE = ['#2563eb', '#4f46e5', '#0284c7', '#7c3aed', '#0d9488'];

const props = defineProps<{
  post: PostItem;
  currentUserId?: string;
  isDetail?: boolean;
  isReplyItem?: boolean;
  isSubReply?: boolean;
  parentCommentId?: string;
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
  delete: [post: PostItem];
  share: [post: PostItem];
  toggleBookmark: [post: PostItem];
  edit: [post: PostItem];
  shareDm: [post: PostItem];
  openLightbox: [payload: { urls: string[]; index: number }];
}>();

const isMine = computed(
  () => Boolean(props.currentUserId && props.currentUserId === props.post.author_id),
);

const authorName = computed(
  () => props.post.author?.display_name || props.post.author?.username || 'user',
);

const avatarBg = computed(() => {
  const id = props.post.author_id || '0';
  let h = 0;
  for (let i = 0; i < id.length; i++) h = (h * 31 + id.charCodeAt(i)) >>> 0;
  return AVATAR_PALETTE[h % AVATAR_PALETTE.length];
});

const hasMongolian = computed(() => /[\u1800-\u18AF]/.test(props.post.content));
const isAuthorMongolian = computed(() => /[\u1800-\u18AF]/.test(authorName.value));
const contentTokens = computed(() => tokenizePostText(props.post.content));

const quoteHasMongolian = computed(() =>
  props.post.quote_post ? /[\u1800-\u18AF]/.test(props.post.quote_post.content) : false,
);

const quoteThumbs = computed(() =>
  (props.post.quote_post?.media ?? [])
    .filter((qm) => !qm.unavailable && (qm.thumbnail_url || qm.url))
    .slice(0, 2),
);

const timeLabel = computed(() => formatRelativeTime(props.post.created_at));

const showReplyTarget = computed(() => {
  if (!props.post.reply_to_author) return false;
  if (props.isSubReply) {
    return Boolean(
      props.parentCommentId && props.post.reply_to_post_id !== props.parentCommentId,
    );
  }
  return Boolean(props.isDetail && props.post.reply_to_post_id);
});

const cardClickable = computed(() => !props.isDetail && !props.isReplyItem && !props.isSubReply);

function handleReplyBtnClick(): void {
  // On feed cards, tapping the comment icon with existing replies opens the post detail; in detail/reply views always open the reply box
  if (cardClickable.value && props.post.reply_count > 0) {
    emit('openPost', props.post);
    return;
  }
  emit('reply', props.post);
}

function formatRelativeTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const diffSec = Math.floor((Date.now() - d.getTime()) / 1000);
  if (diffSec < 60) return 'now';
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h`;
  return `${d.getMonth() + 1}/${d.getDate()}`;
}

function formatCompactCount(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '';
  if (n < 1_000) return String(Math.floor(n));
  if (n < 10_000) {
    const k = Math.floor(n / 100) / 10;
    return Number.isInteger(k) ? `${k}K` : `${k.toFixed(1)}K`;
  }
  if (n < 1_000_000) return `${Math.floor(n / 1_000)}K`;
  if (n < 10_000_000) {
    const m = Math.floor(n / 100_000) / 10;
    return Number.isInteger(m) ? `${m}M` : `${m.toFixed(1)}M`;
  }
  if (n < 1_000_000_000) return `${Math.floor(n / 1_000_000)}M`;
  const b = Math.floor(n / 100_000_000) / 10;
  return Number.isInteger(b) ? `${b}B` : `${b.toFixed(1)}B`;
}

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}

function openImage(index: number): void {
  const valid = props.post.media.filter((m) => !m.unavailable && (m.url || m.thumbnail_url));
  const target = props.post.media[index];
  if (!target || target.unavailable) return;
  const urls = valid.map((m) => m.url || m.thumbnail_url || '').filter(Boolean);
  const mappedIdx = valid.findIndex((m) => m.id === target.id);
  if (urls.length > 0 && mappedIdx >= 0) {
    emit('openLightbox', { urls, index: mappedIdx });
  }
}

const moreOpen = ref(false);
const moreBtnRef = ref<HTMLElement | null>(null);
const moreMenuRef = ref<HTMLElement | null>(null);
const moreMenuStyle = ref<Record<string, string>>({});

function positionMoreMenu(): void {
  const anchor = moreBtnRef.value;
  const menu = moreMenuRef.value;
  if (!anchor || !menu) return;

  const aRect = anchor.getBoundingClientRect();
  const mRect = menu.getBoundingClientRect();
  const vw = window.visualViewport?.width ?? window.innerWidth;
  const vh = window.visualViewport?.height ?? window.innerHeight;
  const pad = 10;

  let left = aRect.left - mRect.width - 8;
  if (left < pad) {
    left = Math.min(vw - mRect.width - pad, aRect.right + 8);
  }
  left = Math.max(pad, Math.min(vw - mRect.width - pad, left));

  const top = Math.max(pad, Math.min(vh - mRect.height - pad, aRect.bottom - mRect.height));
  moreMenuStyle.value = {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
  };
}

function onMoreKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape') closeMoreMenu();
}

function onMoreScrollOrResize(): void {
  closeMoreMenu();
}

function bindMoreListeners(): void {
  window.addEventListener('keydown', onMoreKeydown);
  window.addEventListener('scroll', onMoreScrollOrResize, true);
  window.addEventListener('resize', onMoreScrollOrResize);
}

function unbindMoreListeners(): void {
  window.removeEventListener('keydown', onMoreKeydown);
  window.removeEventListener('scroll', onMoreScrollOrResize, true);
  window.removeEventListener('resize', onMoreScrollOrResize);
}

function closeMoreMenu(): void {
  if (!moreOpen.value) return;
  moreOpen.value = false;
  unbindMoreListeners();
}

async function toggleMoreMenu(): Promise<void> {
  if (moreOpen.value) {
    closeMoreMenu();
    return;
  }
  moreOpen.value = true;
  bindMoreListeners();
  await nextTick();
  positionMoreMenu();
}

function runMoreAction(action: 'share' | 'shareDm' | 'edit' | 'delete' | 'report'): void {
  closeMoreMenu();
  if (action === 'share') emit('share', props.post);
  else if (action === 'shareDm') emit('shareDm', props.post);
  else if (action === 'edit') emit('edit', props.post);
  else if (action === 'delete') emit('delete', props.post);
  else emit('report', props.post);
}

onBeforeUnmount(unbindMoreListeners);
</script>

<template>
  <article
    class="zuno-post-card"
    :class="{
      'is-detail': isDetail,
      'is-reply-item': isReplyItem,
      'is-subreply': isSubReply,
    }"
    @click="cardClickable && emit('openPost', post)"
  >
    <!-- Top-left author avatar & metadata column -->
    <header class="zuno-post-head">
      <button
        type="button"
        class="zuno-post-avatar"
        :style="{ background: post.author?.avatar_url ? 'transparent' : avatarBg }"
        @click.stop="emit('openProfile', post.author.username)"
      >
        <img v-if="post.author?.avatar_url" :src="post.author.avatar_url" alt="" />
        <AvatarInitial v-else :name="authorName" />
      </button>

      <button
        type="button"
        class="zuno-post-author"
        :class="isAuthorMongolian ? 'mn-text' : 'is-sideways'"
        @click.stop="emit('openProfile', post.author.username)"
      >
        {{ authorName }}
      </button>

      <span
        class="zuno-post-handle"
        :class="{ 'mn-text is-mn-handle': isMongolian(post.author.username) }"
      >
        @{{ post.author.username }}
      </span>
      <time class="zuno-post-time" :datetime="post.created_at">{{ timeLabel }}</time>

      <span v-if="post.visibility === 'followers'" class="zuno-vis-badge" title="Followers only">
        🔒
      </span>
    </header>

    <!-- Tokenized content, media & optional nested quote card -->
    <div class="zuno-post-body-col">
      <button
        v-if="showReplyTarget && post.reply_to_author"
        type="button"
        class="zuno-reply-target-tag"
        @click.stop="emit('openProfile', post.reply_to_author.username)"
      >
        <span>↳</span>
        <span
          :class="
            isMongolian(post.reply_to_author.display_name || post.reply_to_author.username)
              ? 'mn-text'
              : 'is-sideways'
          "
        >
          {{ post.reply_to_author.display_name || post.reply_to_author.username }}
        </span>
      </button>

      <p
        v-if="contentTokens.length > 0"
        class="zuno-post-content"
        :class="hasMongolian ? 'mn-text' : 'is-non-mongolian'"
      >
        <template v-for="(tok, idx) in contentTokens" :key="idx">
          <button
            v-if="tok.kind === 'hashtag'"
            type="button"
            class="zuno-token-tag"
            @click.stop="emit('openHashtag', tok.value)"
          >
            {{ tok.text }}
          </button>
          <button
            v-else-if="tok.kind === 'mention'"
            type="button"
            class="zuno-token-mention"
            @click.stop="emit('openProfile', tok.value)"
          >
            {{ tok.text }}
          </button>
          <a
            v-else-if="tok.kind === 'link'"
            class="zuno-token-link"
            :href="tok.value"
            target="_blank"
            rel="noopener noreferrer"
            @click.stop
          >
            {{ tok.text }}
          </a>
          <template v-else>{{ tok.text }}</template>
        </template>
      </p>

      <div
        v-if="post.media.length > 0"
        class="zuno-media-grid"
        :data-count="Math.min(4, post.media.length)"
        @click.stop
      >
        <template v-for="(m, idx) in post.media.slice(0, 4)" :key="m.id">
          <div v-if="m.unavailable || (!m.thumbnail_url && !m.url)" class="zuno-media-cell is-unavailable mn-text">
            〈 ᠵᠢᠷᠤᠭ ᠦᠭᠡᠢ 〉
          </div>
          <button
            v-else
            type="button"
            class="zuno-media-cell"
            @click="openImage(idx)"
          >
            <img :src="m.thumbnail_url || m.url" :alt="m.alt_text || 'image'" loading="lazy" />
          </button>
        </template>
      </div>

      <!-- Nested quoted post card (1-level) -->
      <div
        v-if="post.quote_post"
        class="zuno-quote-card"
        @click.stop="emit('openPostById', post.quote_post.post_id)"
      >
        <div class="zuno-quote-head">
          <span
            class="zuno-quote-author"
            :class="isMongolian(post.quote_post.author.display_name || post.quote_post.author.username) ? 'mn-text' : 'is-sideways'"
          >
            {{ post.quote_post.author.display_name || post.quote_post.author.username }}
          </span>
          <span
            class="zuno-post-handle"
            :class="{ 'mn-text is-mn-handle': isMongolian(post.quote_post.author.username) }"
          >
            @{{ post.quote_post.author.username }}
          </span>
          <time class="zuno-post-time">{{ formatRelativeTime(post.quote_post.created_at) }}</time>
        </div>

        <p
          v-if="post.quote_post.content"
          class="zuno-quote-text"
          :class="quoteHasMongolian ? 'mn-text' : 'is-non-mongolian'"
        >
          {{ post.quote_post.content }}
        </p>

        <div v-if="quoteThumbs.length > 0" class="zuno-quote-thumbs">
          <img
            v-for="qm in quoteThumbs"
            :key="qm.id"
            :src="qm.thumbnail_url || qm.url"
            alt=""
            loading="lazy"
          />
        </div>
      </div>

      <div v-else-if="post.quote_unavailable" class="zuno-quote-unavailable mn-text">
        〈 ᠡᠬᠢ ᠨᠡᠢᠲᠡᠯᠡᠯ ᠪᠠᠢᠬᠤ ᠦᠭᠡᠢ 〉
      </div>

      <a
        v-if="post.external_ref && /^https?:\/\//i.test(post.external_ref.source_url)"
        class="zuno-ext-card"
        :href="post.external_ref.source_url"
        target="_blank"
        rel="noopener noreferrer"
        @click.stop
      >
        <span class="zuno-ext-badge">{{ post.external_ref.source_app.toUpperCase() }}</span>
        <strong v-if="post.external_ref.title" class="zuno-ext-title mn-text">
          {{ post.external_ref.title }}
        </strong>
        <p v-if="post.external_ref.excerpt" class="zuno-ext-excerpt mn-text">
          {{ post.external_ref.excerpt }}
        </p>
        <span class="zuno-ext-open">↗</span>
      </a>
    </div>

    <!-- Right-edge engagement bar -->
    <footer class="zuno-post-actions" @click.stop>
      <button
        type="button"
        class="zuno-act-btn"
        :title="post.reply_count > 0 ? `ᠬᠠᠷᠢᠭᠤᠯᠬᠤ (${post.reply_count})` : 'ᠬᠠᠷᠢᠭᠤᠯᠬᠤ (Reply)'"
        @click="handleReplyBtnClick"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z" />
        </svg>
        <span v-if="!isSubReply && post.reply_count > 0" class="zuno-act-count">
          {{ formatCompactCount(post.reply_count) }}
        </span>
      </button>

      <button
        type="button"
        class="zuno-act-btn"
        :class="{ 'is-reposted': post.is_reposted }"
        :title="post.repost_count > 0 ? `ᠳᠠᠮᠵᠢᠭᠤᠯᠬᠤ (${post.repost_count})` : 'ᠳᠠᠮᠵᠢᠭᠤᠯᠬᠤ (Repost)'"
        @click="emit('toggleRepost', post)"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polyline points="17 1 21 5 17 9" />
          <path d="M3 11V9a4 4 0 0 1 4-4h14" />
          <polyline points="7 23 3 19 7 15" />
          <path d="M21 13v2a4 4 0 0 1-4 4H3" />
        </svg>
        <span v-if="post.repost_count > 0" class="zuno-act-count">
          {{ formatCompactCount(post.repost_count) }}
        </span>
      </button>

      <button
        type="button"
        class="zuno-act-btn"
        title="ᠡᠰᠢᠯᠡᠵᠦ ᠳᠠᠮᠵᠢᠭᠤᠯᠬᠤ (Quote)"
        @click="emit('quote', post)"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M10 11H6a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h3a1 1 0 0 1 1 1v7a4 4 0 0 1-4 4" />
          <path d="M20 11h-4a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h3a1 1 0 0 1 1 1v7a4 4 0 0 1-4 4" />
        </svg>
      </button>

      <button
        type="button"
        class="zuno-act-btn"
        :class="{ 'is-liked': post.is_liked }"
        :title="post.like_count > 0 ? `ᠲᠠᠭᠠᠯᠠᠬᠤ (${post.like_count})` : 'ᠲᠠᠭᠠᠯᠠᠬᠤ (Like)'"
        @click="emit('toggleLike', post)"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" :fill="post.is_liked ? 'currentColor' : 'none'" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z" />
        </svg>
        <span v-if="post.like_count > 0" class="zuno-act-count">
          {{ formatCompactCount(post.like_count) }}
        </span>
      </button>

      <button
        type="button"
        class="zuno-act-btn"
        :class="{ 'is-bookmarked': post.is_bookmarked }"
        title="ᠬᠠᠳᠠᠭᠠᠯᠠᠬᠤ (Bookmark)"
        @click="emit('toggleBookmark', post)"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" :fill="post.is_bookmarked ? 'currentColor' : 'none'" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
        </svg>
      </button>

      <button
        ref="moreBtnRef"
        type="button"
        class="zuno-act-btn is-more"
        :class="{ active: moreOpen }"
        title="ᠪᠤᠰᠤᠳ (More)"
        aria-haspopup="menu"
        :aria-expanded="moreOpen"
        @click="toggleMoreMenu"
      >
        <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor">
          <circle cx="5" cy="12" r="1.8" />
          <circle cx="12" cy="12" r="1.8" />
          <circle cx="19" cy="12" r="1.8" />
        </svg>
      </button>
    </footer>

    <Teleport to="body">
      <div
        v-if="moreOpen"
        class="zuno-post-menu-backdrop"
        @click.stop="closeMoreMenu"
        @contextmenu.prevent="closeMoreMenu"
      >
        <div
          ref="moreMenuRef"
          class="zuno-post-menu"
          :style="moreMenuStyle"
          role="menu"
          aria-label="Post actions"
          @click.stop
        >
          <button
            type="button"
            role="menuitem"
            class="zuno-post-menu__item"
            @click="runMoreAction('share')"
          >
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
              <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
            </svg>
            <span class="mn-text">ᠬᠤᠪᠢᠶᠠᠬᠤ</span>
          </button>

          <button
            v-if="currentUserId"
            type="button"
            role="menuitem"
            class="zuno-post-menu__item"
            @click="runMoreAction('shareDm')"
          >
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <line x1="22" y1="2" x2="11" y2="13" />
              <polygon points="22 2 15 22 11 13 2 9 22 2" />
            </svg>
            <span class="mn-text">ᠵᠤᠷᠪᠤᠰ ᠲᠤ ᠢᠯᠡᠭᠡᠬᠦ</span>
          </button>

          <button
            v-if="isMine"
            type="button"
            role="menuitem"
            class="zuno-post-menu__item"
            @click="runMoreAction('edit')"
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 20h9" />
              <path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
            </svg>
            <span class="mn-text">ᠵᠠᠰᠠᠬᠤ</span>
          </button>

          <button
            v-if="isMine"
            type="button"
            role="menuitem"
            class="zuno-post-menu__item is-danger"
            @click="runMoreAction('delete')"
          >
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="3 6 5 6 21 6" />
              <path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
              <path d="M10 11v6M14 11v6" />
            </svg>
            <span class="mn-text">ᠤᠰᠠᠳᠬᠠᠬᠤ</span>
          </button>

          <button
            v-else
            type="button"
            role="menuitem"
            class="zuno-post-menu__item is-danger"
            @click="runMoreAction('report')"
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z" />
              <line x1="4" y1="22" x2="4" y2="15" />
            </svg>
            <span class="mn-text">ᠮᠡᠳᠡᠭᠳᠡᠬᠦ</span>
          </button>
        </div>
      </div>
    </Teleport>
  </article>
</template>
