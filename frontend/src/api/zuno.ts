export interface UserProfile {
  user_id: string;
  username: string;
  display_name: string;
  bio: string;
  avatar_file_id?: string;
  avatar_url?: string;
  cover_file_id?: string;
  cover_url?: string;
  website?: string;
  location?: string;
  is_private: boolean;
  status: string;
  follower_count: number;
  following_count: number;
  post_count: number;
  created_at: string;
  is_following?: boolean;
  is_followed_by?: boolean;
  is_blocked?: boolean;
  is_muted?: boolean;
  is_admin?: boolean;
}

export interface SessionInfo {
  user: UserProfile;
  access_token: string;
  expires_at: string;
}

export interface AuthorSummary {
  user_id: string;
  username: string;
  display_name: string;
  avatar_file_id?: string;
  avatar_url?: string;
}

export interface PostMedia {
  id: string;
  file_id: string;
  display_order: number;
  alt_text?: string;
  url?: string;
  thumbnail_url?: string;
  unavailable?: boolean;
  metadata?: Record<string, unknown>;
}

export type PostVisibility = 'public' | 'followers';

export interface PostItem {
  post_id: string;
  author_id: string;
  author: AuthorSummary;
  content: string;
  visibility: PostVisibility;
  reply_to_post_id?: string;
  quote_post_id?: string;
  quote_post?: QuotedPost;
  quote_unavailable?: boolean;
  media: PostMedia[];
  external_ref?: {
    source_app: string;
    source_content_id: string;
    source_url: string;
    title?: string;
    excerpt?: string;
  };
  reply_count: number;
  like_count: number;
  repost_count: number;
  is_liked: boolean;
  is_reposted: boolean;
  is_bookmarked: boolean;
  created_at: string;
  updated_at: string;
}

export interface QuotedPost {
  post_id: string;
  author_id: string;
  author: AuthorSummary;
  content: string;
  visibility: PostVisibility;
  media: PostMedia[];
  created_at: string;
}

export interface HashtagItem {
  hashtag_id: string;
  name: string;
  normalized_name: string;
  post_count: number;
  recent_count?: number;
  created_at: string;
}

export interface UserSearchCard {
  user_id: string;
  username: string;
  display_name: string;
  bio: string;
  avatar_file_id?: string;
  avatar_url?: string;
  follower_count: number;
  following_count: number;
  is_following?: boolean;
  created_at: string;
}

export interface BlockedUser {
  user_id: string;
  username: string;
  display_name: string;
  avatar_url?: string;
  blocked_at: string;
}

export interface ExternalRef {
  source_app: string;
  source_content_id: string;
  source_url: string;
  title?: string;
  excerpt?: string;
}

export interface MutedUser {
  user_id: string;
  username: string;
  display_name: string;
  avatar_url?: string;
  muted_at: string;
}

export interface AdminReportItem extends ReportItem {
  reporter_username?: string;
  reporter_display_name?: string;
  target_preview?: string;
  target_inactive?: boolean;
}

export interface SearchPostsFilters {
  author?: string;
  hasMedia?: boolean;
  after?: string;
  before?: string;
}

export type ExploreSort = 'latest' | 'popular';
export type ExploreWindow = '7d' | '30d' | 'all';

export type ReportTargetType = 'post' | 'user' | 'media';
export type ReportReason = 'spam' | 'harassment' | 'misinformation' | 'illegal' | 'other';

export interface GroupQuota {
  max_groups: number;
  used: number;
  remaining: number;
  can_create: boolean;
}

export interface GroupInfo {
  group_id: string;
  conversation_id: string;
  creator_id: string;
  title: string;
  created_at: string;
}

export interface ReportItem {
  report_id: string;
  reporter_id: string;
  target_type: ReportTargetType;
  target_id: string;
  reason: ReportReason;
  description?: string;
  status: string;
  created_at: string;
  updated_at: string;
}

export interface UserCard {
  user_id: string;
  username: string;
  display_name: string;
  bio: string;
  avatar_file_id?: string;
  avatar_url?: string;
  follower_count: number;
  following_count: number;
  is_following?: boolean;
  followed_at: string;
}

export interface PaginatedResult<T> {
  items: T[];
  nextCursor: string;
  hasMore: boolean;
}

export interface CreatePostPayload {
  content: string;
  visibility: PostVisibility;
  media?: Array<{ file_id: string; alt_text?: string }>;
  external_ref?: ExternalRef;
  idempotencyKey?: string;
}

export interface WebPushSubscriptionPayload {
  endpoint: string;
  p256dh: string;
  auth: string;
  expiration_time?: number | null;
}

export interface UpdateProfilePayload {
  username?: string;
  display_name?: string;
  bio?: string;
  website?: string;
  location?: string;
  avatar_file_id?: string;
  clear_avatar?: boolean;
  cover_file_id?: string;
  clear_cover?: boolean;
  is_private?: boolean;
}

interface Envelope<T> {
  data: T;
  pagination?: {
    next_cursor?: string;
    has_more?: boolean;
  };
  error: {
    code: string;
    message: string;
  } | null;
}

const IS_HTTPS = typeof window !== 'undefined' && window.location.protocol === 'https:';
const DEFAULT_HOST = typeof window !== 'undefined' ? window.location.hostname : '127.0.0.1';
export const ZUNO_API_BASE = (
  import.meta.env.VITE_ZUNO_API_URL ||
  (IS_HTTPS ? 'https://zuno.amjil.net' : `http://${DEFAULT_HOST}:4006`)
).replace(/\/+$/, '');

export function getLoginRedirectUrl(next = '/'): string {
  return `${ZUNO_API_BASE}/auth/login?next=${encodeURIComponent(next)}`;
}

export async function fetchSession(): Promise<SessionInfo | null> {
  const res = await fetch(`${ZUNO_API_BASE}/api/v1/auth/session`, {
    method: 'GET',
    credentials: 'include',
  });
  if (res.status === 401) return null;
  if (!res.ok) throw new Error(`Session check failed: HTTP ${res.status}`);
  const env = (await res.json()) as Envelope<SessionInfo>;
  return env.data ?? null;
}

export async function logoutSession(): Promise<void> {
  await fetch(`${ZUNO_API_BASE}/api/v1/auth/logout`, {
    method: 'POST',
    credentials: 'include',
  });
}

export class ZunoApiClient {
  constructor(private readonly getOptionalToken: () => Promise<string | null>) {}

  private async requestEnvelope<T>(
    method: string,
    path: string,
    opts?: {
      body?: unknown;
      requireAuth?: boolean;
      idempotencyKey?: string;
      signal?: AbortSignal;
    },
  ): Promise<Envelope<T>> {
    const token = await this.getOptionalToken();
    if (opts?.requireAuth && !token) {
      throw new Error('Authentication required');
    }

    const headers: Record<string, string> = {};
    if (token) headers.Authorization = `Bearer ${token}`;
    if (opts?.body !== undefined) headers['Content-Type'] = 'application/json';
    if (opts?.idempotencyKey) headers['Idempotency-Key'] = opts.idempotencyKey;

    const res = await fetch(`${ZUNO_API_BASE}${path}`, {
      method,
      headers,
      body: opts?.body !== undefined ? JSON.stringify(opts.body) : undefined,
      signal: opts?.signal,
    });

    if (res.status === 204) {
      return { data: undefined as T, error: null };
    }

    const text = await res.text();
    let parsed: Envelope<T> | null = null;
    try {
      parsed = text ? (JSON.parse(text) as Envelope<T>) : null;
    } catch {
      parsed = null;
    }

    if (!res.ok || parsed?.error) {
      throw new Error(parsed?.error?.message || `HTTP ${res.status}`);
    }
    return parsed as Envelope<T>;
  }

  private buildPageQuery(limit = 20, cursor = ''): string {
    const q = new URLSearchParams();
    q.set('limit', String(limit));
    if (cursor) q.set('cursor', cursor);
    return `?${q.toString()}`;
  }

  // ---- Users ----

  async getMe(): Promise<UserProfile> {
    const env = await this.requestEnvelope<UserProfile>('GET', '/api/v1/users/me', {
      requireAuth: true,
    });
    return env.data;
  }

  async updateMe(payload: UpdateProfilePayload): Promise<UserProfile> {
    const env = await this.requestEnvelope<UserProfile>('PATCH', '/api/v1/users/me', {
      body: payload,
      requireAuth: true,
    });
    return env.data;
  }

  async getUser(identifier: string): Promise<UserProfile> {
    const env = await this.requestEnvelope<UserProfile>(
      'GET',
      `/api/v1/users/${encodeURIComponent(identifier)}`,
    );
    return env.data;
  }

  async listUserPosts(identifier: string, cursor = '', limit = 20): Promise<PaginatedResult<PostItem>> {
    const env = await this.requestEnvelope<PostItem[]>(
      'GET',
      `/api/v1/users/${encodeURIComponent(identifier)}/posts${this.buildPageQuery(limit, cursor)}`,
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async listFollowers(identifier: string, cursor = '', limit = 20): Promise<PaginatedResult<UserCard>> {
    const env = await this.requestEnvelope<UserCard[]>(
      'GET',
      `/api/v1/users/${encodeURIComponent(identifier)}/followers${this.buildPageQuery(limit, cursor)}`,
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async listFollowing(identifier: string, cursor = '', limit = 20): Promise<PaginatedResult<UserCard>> {
    const env = await this.requestEnvelope<UserCard[]>(
      'GET',
      `/api/v1/users/${encodeURIComponent(identifier)}/following${this.buildPageQuery(limit, cursor)}`,
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async followUser(identifier: string): Promise<void> {
    await this.requestEnvelope('POST', `/api/v1/users/${encodeURIComponent(identifier)}/follow`, {
      requireAuth: true,
    });
  }

  async unfollowUser(identifier: string): Promise<void> {
    await this.requestEnvelope('DELETE', `/api/v1/users/${encodeURIComponent(identifier)}/follow`, {
      requireAuth: true,
    });
  }

  // ---- Feeds & Posts ----

  async getFollowingFeed(cursor = '', limit = 20): Promise<PaginatedResult<PostItem>> {
    const env = await this.requestEnvelope<PostItem[]>(
      'GET',
      `/api/v1/feeds/following${this.buildPageQuery(limit, cursor)}`,
      { requireAuth: true },
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async getExploreFeed(
    cursor = '',
    limit = 20,
    sort: ExploreSort = 'latest',
    window: ExploreWindow = '30d',
  ): Promise<PaginatedResult<PostItem>> {
    const q = new URLSearchParams({ limit: String(limit) });
    if (cursor) q.set('cursor', cursor);
    if (sort === 'popular') {
      q.set('sort', 'popular');
      q.set('window', window);
    }
    const env = await this.requestEnvelope<PostItem[]>('GET', `/api/v1/feeds/explore?${q.toString()}`);
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async getPost(postId: string): Promise<PostItem> {
    const env = await this.requestEnvelope<PostItem>(
      'GET',
      `/api/v1/posts/${encodeURIComponent(postId)}`,
    );
    return env.data;
  }

  async createPost(payload: CreatePostPayload): Promise<PostItem> {
    const env = await this.requestEnvelope<PostItem>('POST', '/api/v1/posts', {
      body: {
        content: payload.content,
        visibility: payload.visibility,
        media: payload.media ?? [],
        ...(payload.external_ref ? { external_ref: payload.external_ref } : {}),
      },
      requireAuth: true,
      idempotencyKey: payload.idempotencyKey,
    });
    return env.data;
  }

  async updatePost(
    postId: string,
    payload: { content?: string; visibility?: PostVisibility },
  ): Promise<PostItem> {
    const env = await this.requestEnvelope<PostItem>(
      'PATCH',
      `/api/v1/posts/${encodeURIComponent(postId)}`,
      { body: payload, requireAuth: true },
    );
    return env.data;
  }

  async deletePost(postId: string): Promise<void> {
    await this.requestEnvelope('DELETE', `/api/v1/posts/${encodeURIComponent(postId)}`, {
      requireAuth: true,
    });
  }

  async listReplies(postId: string, cursor = '', limit = 20): Promise<PaginatedResult<PostItem>> {
    const env = await this.requestEnvelope<PostItem[]>(
      'GET',
      `/api/v1/posts/${encodeURIComponent(postId)}/replies${this.buildPageQuery(limit, cursor)}`,
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async createReply(postId: string, payload: CreatePostPayload): Promise<PostItem> {
    const env = await this.requestEnvelope<PostItem>(
      'POST',
      `/api/v1/posts/${encodeURIComponent(postId)}/replies`,
      {
        body: {
          content: payload.content,
          visibility: payload.visibility,
          media: payload.media ?? [],
        },
        requireAuth: true,
        idempotencyKey: payload.idempotencyKey,
      },
    );
    return env.data;
  }

  async likePost(postId: string): Promise<{ liked: boolean; like_count: number }> {
    const env = await this.requestEnvelope<{ liked: boolean; like_count: number }>(
      'POST',
      `/api/v1/posts/${encodeURIComponent(postId)}/like`,
      { requireAuth: true },
    );
    return env.data;
  }

  async unlikePost(postId: string): Promise<{ liked: boolean; like_count: number }> {
    const env = await this.requestEnvelope<{ liked: boolean; like_count: number }>(
      'DELETE',
      `/api/v1/posts/${encodeURIComponent(postId)}/like`,
      { requireAuth: true },
    );
    return env.data;
  }

  // ---- Repost & Quote ----

  async repostPost(postId: string): Promise<{ reposted: boolean; repost_count: number }> {
    const env = await this.requestEnvelope<{ reposted: boolean; repost_count: number }>(
      'POST',
      `/api/v1/posts/${encodeURIComponent(postId)}/repost`,
      { requireAuth: true },
    );
    return env.data;
  }

  async unrepostPost(postId: string): Promise<{ reposted: boolean; repost_count: number }> {
    const env = await this.requestEnvelope<{ reposted: boolean; repost_count: number }>(
      'DELETE',
      `/api/v1/posts/${encodeURIComponent(postId)}/repost`,
      { requireAuth: true },
    );
    return env.data;
  }

  async quotePost(postId: string, payload: CreatePostPayload): Promise<PostItem> {
    const env = await this.requestEnvelope<PostItem>(
      'POST',
      `/api/v1/posts/${encodeURIComponent(postId)}/quote`,
      {
        body: {
          content: payload.content,
          visibility: payload.visibility,
          media: payload.media ?? [],
        },
        requireAuth: true,
        idempotencyKey: payload.idempotencyKey,
      },
    );
    return env.data;
  }

  // ---- Hashtags ----

  async getTrendingHashtags(limit = 10): Promise<HashtagItem[]> {
    const env = await this.requestEnvelope<HashtagItem[]>(
      'GET',
      `/api/v1/hashtags/trending?limit=${limit}`,
    );
    return env.data ?? [];
  }

  async getHashtag(name: string): Promise<HashtagItem> {
    const env = await this.requestEnvelope<HashtagItem>(
      'GET',
      `/api/v1/hashtags/${encodeURIComponent(name)}`,
    );
    return env.data;
  }

  async listHashtagPosts(name: string, cursor = '', limit = 20): Promise<PaginatedResult<PostItem>> {
    const env = await this.requestEnvelope<PostItem[]>(
      'GET',
      `/api/v1/hashtags/${encodeURIComponent(name)}/posts${this.buildPageQuery(limit, cursor)}`,
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  // ---- Search (with AbortSignal cancellation) ----

  async searchPosts(
    q: string,
    cursor = '',
    limit = 20,
    signal?: AbortSignal,
    filters?: SearchPostsFilters,
  ): Promise<PaginatedResult<PostItem>> {
    const qs = new URLSearchParams({ limit: String(limit) });
    if (q) qs.set('q', q);
    if (cursor) qs.set('cursor', cursor);
    if (filters?.author) qs.set('author', filters.author);
    if (filters?.hasMedia) qs.set('has_media', 'true');
    if (filters?.after) qs.set('after', filters.after);
    if (filters?.before) qs.set('before', filters.before);
    const env = await this.requestEnvelope<PostItem[]>(
      'GET',
      `/api/v1/search/posts?${qs.toString()}`,
      { signal },
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async searchUsers(
    q: string,
    cursor = '',
    limit = 20,
    signal?: AbortSignal,
  ): Promise<PaginatedResult<UserSearchCard>> {
    const qs = new URLSearchParams({ q, limit: String(limit) });
    if (cursor) qs.set('cursor', cursor);
    const env = await this.requestEnvelope<UserSearchCard[]>(
      'GET',
      `/api/v1/search/users?${qs.toString()}`,
      { signal },
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async searchHashtags(q: string, limit = 20, signal?: AbortSignal): Promise<HashtagItem[]> {
    const qs = new URLSearchParams({ q, limit: String(limit) });
    const env = await this.requestEnvelope<HashtagItem[]>(
      'GET',
      `/api/v1/search/hashtags?${qs.toString()}`,
      { signal },
    );
    return env.data ?? [];
  }

  // ---- Blocks & Reports ----

  async blockUser(identifier: string): Promise<void> {
    await this.requestEnvelope('POST', `/api/v1/users/${encodeURIComponent(identifier)}/block`, {
      requireAuth: true,
    });
  }

  async unblockUser(identifier: string): Promise<void> {
    await this.requestEnvelope('DELETE', `/api/v1/users/${encodeURIComponent(identifier)}/block`, {
      requireAuth: true,
    });
  }

  async listBlocks(cursor = '', limit = 20): Promise<PaginatedResult<BlockedUser>> {
    const env = await this.requestEnvelope<BlockedUser[]>(
      'GET',
      `/api/v1/users/me/blocks${this.buildPageQuery(limit, cursor)}`,
      { requireAuth: true },
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async createReport(payload: {
    target_type: ReportTargetType;
    target_id: string;
    reason: ReportReason;
    description?: string;
  }): Promise<ReportItem> {
    const env = await this.requestEnvelope<ReportItem>('POST', '/api/v1/reports', {
      body: payload,
      requireAuth: true,
    });
    return env.data;
  }

  async mintMessagingAuthz(payload: {
    action: 'direct.create' | 'direct.send' | 'message.send';
    target_user_id?: string;
    conversation_id?: string;
  }): Promise<{ token: string; expires_at: string }> {
    const env = await this.requestEnvelope<{ token: string; expires_at: string }>(
      'POST',
      '/api/v1/messages/authz',
      { body: payload, requireAuth: true },
    );
    return env.data;
  }

  // ---- Group Chat & Quotas ----

  async getGroupQuota(): Promise<GroupQuota> {
    const env = await this.requestEnvelope<GroupQuota>('GET', '/api/v1/groups/quota', {
      requireAuth: true,
    });
    return env.data;
  }

  async listMyGroups(): Promise<GroupInfo[]> {
    const env = await this.requestEnvelope<GroupInfo[]>('GET', '/api/v1/groups', {
      requireAuth: true,
    });
    return env.data ?? [];
  }

  async createGroup(payload: { title: string; member_ids: string[] }): Promise<GroupInfo> {
    const env = await this.requestEnvelope<GroupInfo>('POST', '/api/v1/groups', {
      body: payload,
      requireAuth: true,
    });
    return env.data;
  }

  async dissolveGroup(conversationId: string): Promise<void> {
    await this.requestEnvelope('DELETE', `/api/v1/groups/${encodeURIComponent(conversationId)}`, {
      requireAuth: true,
    });
  }

  // ---- Bookmarks ----

  async bookmarkPost(postId: string): Promise<void> {
    await this.requestEnvelope('POST', `/api/v1/posts/${encodeURIComponent(postId)}/bookmark`, {
      requireAuth: true,
    });
  }

  async unbookmarkPost(postId: string): Promise<void> {
    await this.requestEnvelope('DELETE', `/api/v1/posts/${encodeURIComponent(postId)}/bookmark`, {
      requireAuth: true,
    });
  }

  async listBookmarks(cursor = '', limit = 20): Promise<PaginatedResult<PostItem>> {
    const env = await this.requestEnvelope<PostItem[]>(
      'GET',
      `/api/v1/bookmarks${this.buildPageQuery(limit, cursor)}`,
      { requireAuth: true },
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  // ---- Mutes & Suggested Users ----

  async muteUser(identifier: string): Promise<void> {
    await this.requestEnvelope('POST', `/api/v1/users/${encodeURIComponent(identifier)}/mute`, {
      requireAuth: true,
    });
  }

  async unmuteUser(identifier: string): Promise<void> {
    await this.requestEnvelope('DELETE', `/api/v1/users/${encodeURIComponent(identifier)}/mute`, {
      requireAuth: true,
    });
  }

  async listMutes(cursor = '', limit = 20): Promise<PaginatedResult<MutedUser>> {
    const env = await this.requestEnvelope<MutedUser[]>(
      'GET',
      `/api/v1/users/me/mutes${this.buildPageQuery(limit, cursor)}`,
      { requireAuth: true },
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async getSuggestedUsers(limit = 6): Promise<UserSearchCard[]> {
    const env = await this.requestEnvelope<UserSearchCard[]>(
      'GET',
      `/api/v1/users/suggested?limit=${limit}`,
    );
    return env.data ?? [];
  }

  // ---- Admin Moderation ----

  async adminListReports(
    status = '',
    cursor = '',
    limit = 20,
  ): Promise<PaginatedResult<AdminReportItem>> {
    const q = new URLSearchParams({ limit: String(limit) });
    if (status) q.set('status', status);
    if (cursor) q.set('cursor', cursor);
    const env = await this.requestEnvelope<AdminReportItem[]>(
      'GET',
      `/api/v1/admin/reports?${q.toString()}`,
      { requireAuth: true },
    );
    return {
      items: env.data ?? [],
      nextCursor: env.pagination?.next_cursor ?? '',
      hasMore: Boolean(env.pagination?.has_more),
    };
  }

  async adminResolveReport(
    reportId: string,
    payload: { status: 'reviewed' | 'resolved' | 'dismissed'; action?: '' | 'hide_post' | 'disable_user' },
  ): Promise<AdminReportItem> {
    const env = await this.requestEnvelope<AdminReportItem>(
      'PATCH',
      `/api/v1/admin/reports/${encodeURIComponent(reportId)}`,
      { body: payload, requireAuth: true },
    );
    return env.data;
  }

  // ---- Web Push ----

  async getVapidKey(): Promise<{ enabled: boolean; public_key: string }> {
    const env = await this.requestEnvelope<{ enabled: boolean; public_key: string }>(
      'GET',
      '/api/v1/push/vapid-key',
    );
    return env.data;
  }

  async savePushSubscription(payload: WebPushSubscriptionPayload): Promise<void> {
    await this.requestEnvelope('POST', '/api/v1/push/subscriptions', {
      body: payload,
      requireAuth: true,
    });
  }

  async deletePushSubscription(endpoint: string): Promise<void> {
    await this.requestEnvelope('DELETE', '/api/v1/push/subscriptions', {
      body: { endpoint },
      requireAuth: true,
    });
  }
}
