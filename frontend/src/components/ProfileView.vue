<script setup lang="ts">
import { computed } from 'vue';
import type { PostItem, UserCard, UserProfile } from '../api/zuno';
import PostCard from './PostCard.vue';
import AvatarInitial from './AvatarInitial.vue';

export type ProfileTab = 'posts' | 'followers' | 'following';

const props = defineProps<{
  profile: UserProfile | null;
  currentUserId?: string;
  activeTab: ProfileTab;
  posts: PostItem[];
  users: UserCard[];
  loading: boolean;
  hasMore: boolean;
  loadingMore: boolean;
  followBusy: boolean;
}>();

const emit = defineEmits<{
  selectTab: [tab: ProfileTab];
  toggleFollow: [];
  toggleBlock: [];
  toggleMute: [];
  openBlocks: [];
  reportUser: [];
  editProfile: [];
  messageUser: [];
  openProfile: [username: string];
  openPost: [post: PostItem];
  openPostById: [postId: string];
  openHashtag: [name: string];
  toggleLike: [post: PostItem];
  toggleRepost: [post: PostItem];
  quotePost: [post: PostItem];
  reply: [post: PostItem];
  reportPost: [post: PostItem];
  deletePost: [post: PostItem];
  sharePost: [post: PostItem];
  editPost: [post: PostItem];
  toggleBookmark: [post: PostItem];
  shareDm: [post: PostItem];
  loadMore: [];
  openLightbox: [payload: { urls: string[]; index: number }];
}>();

const isOwnProfile = computed(
  () => Boolean(props.currentUserId && props.profile && props.currentUserId === props.profile.user_id),
);

function isMongolian(text: string): boolean {
  return /[\u1800-\u18AF]/.test(text);
}
</script>

<template>
  <div v-if="loading && !profile" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>

  <template v-else-if="profile">
    <!-- Profile bio & stats column -->
    <section class="zuno-profile-card">
      <div v-if="profile.cover_url" class="zuno-profile-cover">
        <img :src="profile.cover_url" alt="" />
      </div>
      <div class="zuno-profile-top">
        <div class="zuno-profile-avatar">
          <img v-if="profile.avatar_url" :src="profile.avatar_url" alt="" />
          <AvatarInitial v-else :name="profile.display_name || profile.username" />
        </div>

        <div class="zuno-profile-top-actions">
          <template v-if="isOwnProfile">
            <button type="button" class="zuno-vbtn mn-text" @click="emit('editProfile')">
              ᠵᠠᠰᠠᠬᠤ
            </button>
            <button
              type="button"
              class="zuno-icon-btn bordered"
              title="ᠬᠣᠷᠢᠭᠯᠠᠭᠰᠠᠨ (Blocked users)"
              aria-label="Blocked users"
              @click="emit('openBlocks')"
            >
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <circle cx="12" cy="12" r="10" />
                <line x1="4.93" y1="4.93" x2="19.07" y2="19.07" />
              </svg>
            </button>
          </template>

          <template v-else>
            <button
              v-if="!profile.is_blocked"
              type="button"
              class="zuno-vbtn mn-text"
              :class="{ primary: !profile.is_following }"
              :disabled="followBusy"
              @click="emit('toggleFollow')"
            >
              {{ profile.is_following ? 'ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ' : 'ᠳᠠᠭᠠᠬᠤ' }}
            </button>

            <button
              v-if="!profile.is_blocked"
              type="button"
              class="zuno-vbtn mn-text"
              @click="emit('messageUser')"
            >
              ᠵᠤᠷᠪᠤᠰ
            </button>

            <button
              type="button"
              class="zuno-vbtn mn-text"
              :class="{ danger: !profile.is_blocked }"
              :disabled="followBusy"
              @click="emit('toggleBlock')"
            >
              {{ profile.is_blocked ? 'ᠬᠣᠷᠢᠭ ᠲᠠᠢᠯᠬᠤ' : 'ᠬᠣᠷᠢᠭᠯᠠᠬᠤ' }}
            </button>

            <button
              v-if="!profile.is_blocked"
              type="button"
              class="zuno-vbtn mn-text"
              :class="{ 'is-active-opt': profile.is_muted }"
              :disabled="followBusy"
              @click="emit('toggleMute')"
            >
              {{ profile.is_muted ? 'ᠳᠠᠭᠤ ᠨᠡᠭᠡᠭᠡᠬᠦ' : 'ᠳᠠᠭᠤ ᠬᠠᠭᠠᠬᠤ' }}
            </button>

            <button
              type="button"
              class="zuno-icon-btn bordered"
              title="ᠮᠡᠳᠡᠭᠳᠡᠬᠦ (Report user)"
              aria-label="Report user"
              @click="emit('reportUser')"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z" />
                <line x1="4" y1="22" x2="4" y2="15" />
              </svg>
            </button>
          </template>
        </div>
      </div>

      <div class="zuno-profile-identity">
        <h2
          class="zuno-profile-name"
          :class="isMongolian(profile.display_name || profile.username) ? 'mn-text' : 'is-sideways'"
        >
          {{ profile.display_name || profile.username }}
        </h2>
        <span
          class="zuno-post-handle"
          :class="{ 'mn-text is-mn-handle': isMongolian(profile.username) }"
        >
          @{{ profile.username }}
        </span>
        <span v-if="profile.is_private" class="zuno-vis-badge" title="Private account">🔒</span>
      </div>

      <p v-if="profile.is_blocked && !isOwnProfile" class="zuno-profile-bio mn-text">
        ᠡᠨᠡ ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ ᠶᠢ ᠬᠣᠷᠢᠭᠯᠠᠭᠰᠠᠨ
      </p>

      <p
        v-if="profile.bio"
        class="zuno-profile-bio"
        :class="isMongolian(profile.bio) ? 'mn-text' : 'is-non-mongolian'"
      >
        {{ profile.bio }}
      </p>

      <div v-if="profile.location || profile.website" class="zuno-profile-extras">
        <span
          v-if="profile.location"
          class="zuno-profile-extra"
          :class="isMongolian(profile.location) ? 'mn-text' : 'is-sideways'"
        >
          📍 {{ profile.location }}
        </span>
        <a
          v-if="profile.website"
          :href="profile.website"
          target="_blank"
          rel="noopener noreferrer"
          class="zuno-profile-link"
        >
          {{ profile.website.replace(/^https?:\/\//i, '') }}
        </a>
      </div>

      <div class="zuno-profile-stats">
        <button type="button" class="zuno-stat-pill" @click="emit('selectTab', 'following')">
          <strong>{{ profile.following_count }}</strong>
          <span class="mn-text">ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠭ᠎ᠠ</span>
        </button>
        <button type="button" class="zuno-stat-pill" @click="emit('selectTab', 'followers')">
          <strong>{{ profile.follower_count }}</strong>
          <span class="mn-text">ᠳᠠᠭᠠᠭᠴᠢ</span>
        </button>
        <button type="button" class="zuno-stat-pill" @click="emit('selectTab', 'posts')">
          <strong>{{ profile.post_count }}</strong>
          <span class="mn-text">ᠨᠡᠢᠲᠡᠯᠡᠯ</span>
        </button>
      </div>
    </section>

    <!-- Sub-tabs column -->
    <div class="zuno-profile-tabs" role="tablist">
      <button
        type="button"
        role="tab"
        class="zuno-tab-btn mn-text"
        :class="{ active: activeTab === 'posts' }"
        @click="emit('selectTab', 'posts')"
      >
        ᠨᠡᠢᠲᠡᠯᠡᠯ
      </button>
      <button
        type="button"
        role="tab"
        class="zuno-tab-btn mn-text"
        :class="{ active: activeTab === 'followers' }"
        @click="emit('selectTab', 'followers')"
      >
        ᠳᠠᠭᠠᠭᠴᠢ
      </button>
      <button
        type="button"
        role="tab"
        class="zuno-tab-btn mn-text"
        :class="{ active: activeTab === 'following' }"
        @click="emit('selectTab', 'following')"
      >
        ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠭ᠎ᠠ
      </button>
    </div>

    <!-- Posts tab -->
    <template v-if="activeTab === 'posts'">
      <div v-if="loading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
      <div v-else-if="posts.length === 0" class="zuno-empty-card mn-text">ᠨᠡᠢᠲᠡᠯᠡᠯ ᠦᠭᠡᠢ</div>

      <PostCard
        v-for="p in posts"
        :key="p.post_id"
        :post="p"
        :current-user-id="currentUserId"
        @open-post="emit('openPost', $event)"
        @open-post-by-id="emit('openPostById', $event)"
        @open-profile="emit('openProfile', $event)"
        @open-hashtag="emit('openHashtag', $event)"
        @toggle-like="emit('toggleLike', $event)"
        @toggle-repost="emit('toggleRepost', $event)"
        @quote="emit('quotePost', $event)"
        @reply="emit('reply', $event)"
        @report="emit('reportPost', $event)"
        @delete="emit('deletePost', $event)"
        @share="emit('sharePost', $event)"
        @toggle-bookmark="emit('toggleBookmark', $event)"
        @edit="emit('editPost', $event)"
        @share-dm="emit('shareDm', $event)"
        @open-lightbox="emit('openLightbox', $event)"
      />
    </template>

    <!-- Followers / Following user cards -->
    <template v-else>
      <div v-if="loading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
      <div v-else-if="users.length === 0" class="zuno-empty-card mn-text">ᠬᠡᠷᠡᠭᠯᠡᠭᠴᠢ ᠦᠭᠡᠢ</div>

      <article
        v-for="u in users"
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

    <button
      v-if="hasMore"
      type="button"
      class="zuno-vbtn zuno-load-more mn-text"
      :disabled="loadingMore"
      @click="emit('loadMore')"
    >
      {{ loadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
    </button>
  </template>
</template>
