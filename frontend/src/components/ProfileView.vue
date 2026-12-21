<script setup lang="ts">
import { computed } from 'vue';
import type { PostItem, UserCard, UserProfile } from '../api/zuno';
import PostCard from './PostCard.vue';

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
  editProfile: [];
  openProfile: [username: string];
  openPost: [post: PostItem];
  toggleLike: [post: PostItem];
  reply: [post: PostItem];
  deletePost: [post: PostItem];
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
      <div class="zuno-profile-top">
        <div class="zuno-profile-avatar">
          <img v-if="profile.avatar_url" :src="profile.avatar_url" alt="" />
          <span v-else>{{ Array.from((profile.display_name || profile.username || 'Z').trim())[0]?.toUpperCase() || 'Z' }}</span>
        </div>

        <button
          v-if="isOwnProfile"
          type="button"
          class="zuno-vbtn mn-text"
          @click="emit('editProfile')"
        >
          ᠵᠠᠰᠠᠬᠤ
        </button>

        <button
          v-else
          type="button"
          class="zuno-vbtn mn-text"
          :class="{ primary: !profile.is_following }"
          :disabled="followBusy"
          @click="emit('toggleFollow')"
        >
          {{ profile.is_following ? 'ᠳᠠᠭᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ' : 'ᠳᠠᠭᠠᠬᠤ' }}
        </button>
      </div>

      <div class="zuno-profile-identity">
        <h2
          class="zuno-profile-name"
          :class="isMongolian(profile.display_name || profile.username) ? 'mn-text' : 'is-sideways'"
        >
          {{ profile.display_name || profile.username }}
        </h2>
        <span class="zuno-post-handle">@{{ profile.username }}</span>
      </div>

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
        @open-profile="emit('openProfile', $event)"
        @toggle-like="emit('toggleLike', $event)"
        @reply="emit('reply', $event)"
        @delete="emit('deletePost', $event)"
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
        <div class="zuno-post-avatar">
          <img v-if="u.avatar_url" :src="u.avatar_url" alt="" />
          <span v-else>{{ Array.from((u.display_name || u.username || 'Z').trim())[0]?.toUpperCase() || 'Z' }}</span>
        </div>
        <div class="zuno-user-card__info">
          <span
            class="zuno-post-author"
            :class="isMongolian(u.display_name || u.username) ? 'mn-text' : 'is-sideways'"
          >
            {{ u.display_name || u.username }}
          </span>
          <span class="zuno-post-handle">@{{ u.username }}</span>
          <p v-if="u.bio" class="zuno-user-card__bio mn-text">{{ u.bio }}</p>
        </div>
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
