import type { PostItem, PostMedia, QuotedPost } from '../api/zuno';

const KEY_PREFIX = 'zuno_feed_cache_v1:';
const MAX_CACHED_POSTS = 30;
const CACHE_TTL_MS = 24 * 60 * 60 * 1000;

function makeKey(userId: string | undefined, feedKind: 'explore' | 'following'): string {
  return `${KEY_PREFIX}${userId || 'guest'}:${feedKind}`;
}

function hasGrantToken(url?: string): boolean {
  return Boolean(url && /[?&]grant=/.test(url));
}

function stripGrantUrl(url?: string): string | undefined {
  return hasGrantToken(url) ? undefined : url;
}

function sanitizeMedia(media: PostMedia): PostMedia {
  const hadGrant = hasGrantToken(media.url) || hasGrantToken(media.thumbnail_url);
  const url = stripGrantUrl(media.url);
  const thumbnail_url = stripGrantUrl(media.thumbnail_url);
  return {
    ...media,
    url,
    thumbnail_url,
    unavailable: media.unavailable || (hadGrant && !url && !thumbnail_url),
  };
}

function sanitizeQuotedPost(post: QuotedPost): QuotedPost {
  return {
    ...post,
    author: {
      ...post.author,
      avatar_url: stripGrantUrl(post.author?.avatar_url),
    },
    media: (post.media || []).map(sanitizeMedia),
  };
}

function sanitizePost(post: PostItem): PostItem {
  return {
    ...post,
    author: {
      ...post.author,
      avatar_url: stripGrantUrl(post.author?.avatar_url),
    },
    media: (post.media || []).map(sanitizeMedia),
    quote_post: post.quote_post ? sanitizeQuotedPost(post.quote_post) : post.quote_post,
  };
}

export function saveFeedCache(
  userId: string | undefined,
  feedKind: 'explore' | 'following',
  items: PostItem[],
): void {
  try {
    const trimmed = items.slice(0, MAX_CACHED_POSTS).map(sanitizePost);
    localStorage.setItem(
      makeKey(userId, feedKind),
      JSON.stringify({ savedAt: Date.now(), items: trimmed }),
    );
  } catch {
    // Ignore storage quota errors
  }
}

export function loadFeedCache(
  userId: string | undefined,
  feedKind: 'explore' | 'following',
): PostItem[] {
  try {
    const raw = localStorage.getItem(makeKey(userId, feedKind));
    if (!raw) return [];
    const parsed = JSON.parse(raw) as { savedAt?: number; items?: PostItem[] };
    if (!Array.isArray(parsed.items)) return [];
    // Expire snapshots older than 24h
    if (parsed.savedAt && Date.now() - parsed.savedAt > CACHE_TTL_MS) return [];
    return parsed.items.map(sanitizePost);
  } catch {
    return [];
  }
}

export function clearAuthenticatedFeedCaches(): void {
  try {
    const toRemove: string[] = [];
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (k && k.startsWith(KEY_PREFIX) && !k.startsWith(`${KEY_PREFIX}guest:`)) {
        toRemove.push(k);
      }
    }
    for (const k of toRemove) localStorage.removeItem(k);
  } catch {
    // Ignore storage access errors
  }
}
