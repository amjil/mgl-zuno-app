const IS_HTTPS = typeof window !== 'undefined' && window.location.protocol === 'https:';
const DEFAULT_HOST = typeof window !== 'undefined' ? window.location.hostname : '127.0.0.1';

export const NOTIFICATION_BASE = (
  import.meta.env.VITE_NOTIFICATION_BASE_URL ||
  (IS_HTTPS ? 'https://notification.amjil.net' : `http://${DEFAULT_HOST}:4005`)
).replace(/\/+$/, '');

export interface NotificationTarget {
  type: string;
  id: string;
}

export interface NotificationItem {
  notification_id: string;
  user_id: string;
  app_id: string;
  type: string;
  scope_key?: string;
  actor_id?: string;
  target?: NotificationTarget;
  title: string;
  body?: string;
  deep_link?: string;
  metadata?: Record<string, unknown>;
  is_read: boolean;
  read_at?: string;
  created_at: string;
}

export interface NotificationListResponse {
  items: NotificationItem[];
  next_cursor?: string;
}

export interface UnreadCountResponse {
  total: number;
  by_app: Record<string, number>;
  by_scope: Record<string, number>;
}

export interface NotificationPreference {
  user_id: string;
  app_id: string;
  notification_type: string;
  inbox_enabled: boolean;
  push_enabled: boolean;
  updated_at: string;
}

export interface PreferencesListResponse {
  items: NotificationPreference[];
  mandatory_types: string[];
}

export interface StreamHandlers {
  onCreated?: (payload: {
    notification_id: string;
    user_id: string;
    app_id: string;
    notification_type: string;
    scope_key?: string;
    title: string;
    body?: string;
    deep_link?: string;
    created_at: string;
  }) => void;
  onRead?: (payload: Record<string, unknown>) => void;
  onDeleted?: (payload: { notification_id?: string }) => void;
  onConnected?: () => void;
}

export class NotificationApiClient {
  private readonly getToken: () => Promise<string | null>;

  constructor(getToken: () => Promise<string | null>) {
    this.getToken = getToken;
  }

  private async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const token = await this.getToken();
    const headers: Record<string, string> = {};
    if (token) headers.Authorization = `Bearer ${token}`;
    if (body !== undefined) headers['Content-Type'] = 'application/json';

    const res = await fetch(`${NOTIFICATION_BASE}${path}`, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    if (res.status === 204) return undefined as T;

    const text = await res.text();
    const parsed = text ? JSON.parse(text) : null;
    if (!res.ok) {
      throw new Error(parsed?.error || `HTTP ${res.status}`);
    }
    return parsed as T;
  }

  list(params: {
    appId?: string;
    unreadOnly?: boolean;
    limit?: number;
    cursor?: string;
  } = {}): Promise<NotificationListResponse> {
    const q = new URLSearchParams();
    if (params.appId) q.set('app_id', params.appId);
    if (params.unreadOnly) q.set('unread_only', 'true');
    if (params.limit) q.set('limit', String(params.limit));
    if (params.cursor) q.set('cursor', params.cursor);
    const qs = q.toString();
    return this.request<NotificationListResponse>('GET', `/api/v1/notifications${qs ? `?${qs}` : ''}`);
  }

  unreadCount(params: {
    appId?: string;
    excludeScope?: string;
    excludeApp?: string;
  } = {}): Promise<UnreadCountResponse> {
    const q = new URLSearchParams();
    if (params.appId) q.set('app_id', params.appId);
    if (params.excludeScope) q.set('exclude_scope', params.excludeScope);
    if (params.excludeApp) q.set('exclude_app', params.excludeApp);
    const qs = q.toString();
    return this.request<UnreadCountResponse>('GET', `/api/v1/notifications/unread-count${qs ? `?${qs}` : ''}`);
  }

  markRead(notificationId: string): Promise<void> {
    return this.request<void>('POST', `/api/v1/notifications/${encodeURIComponent(notificationId)}/read`);
  }

  markReadAll(appId = ''): Promise<{ updated: number }> {
    return this.request<{ updated: number }>('POST', '/api/v1/notifications/read-all', appId ? { app_id: appId } : {});
  }

  markReadByScope(appId: string, scopeKey: string): Promise<{ updated: number }> {
    return this.request<{ updated: number }>('POST', '/api/v1/notifications/read-by-scope', {
      app_id: appId,
      scope_key: scopeKey,
    });
  }

  softDelete(notificationId: string): Promise<void> {
    return this.request<void>('DELETE', `/api/v1/notifications/${encodeURIComponent(notificationId)}`);
  }

  listPreferences(appId = ''): Promise<PreferencesListResponse> {
    const qs = appId ? `?app_id=${encodeURIComponent(appId)}` : '';
    return this.request<PreferencesListResponse>('GET', `/api/v1/preferences${qs}`);
  }

  upsertPreference(
    appId: string,
    notificationType: string,
    payload: { inbox_enabled: boolean; push_enabled: boolean },
  ): Promise<NotificationPreference> {
    return this.request<NotificationPreference>(
      'PUT',
      `/api/v1/preferences/${encodeURIComponent(appId)}/${encodeURIComponent(notificationType)}`,
      payload,
    );
  }

  connectStream(handlers: StreamHandlers): () => void {
    let closed = false;
    let controller: AbortController | null = null;
    let backoffMs = 1500;

    const sleep = (ms: number) =>
      new Promise<void>((resolve) => {
        const timer = window.setTimeout(resolve, ms);
        controller?.signal.addEventListener(
          'abort',
          () => {
            window.clearTimeout(timer);
            resolve();
          },
          { once: true },
        );
      });

    const dispatchFrame = (rawFrame: string) => {
      let eventName = 'message';
      const dataLines: string[] = [];
      for (const line of rawFrame.split(/\r?\n/)) {
        if (!line || line.startsWith(':')) continue;
        if (line.startsWith('event:')) {
          eventName = line.slice(6).trim();
        } else if (line.startsWith('data:')) {
          dataLines.push(line.slice(5).trim());
        }
      }
      if (!dataLines.length) return;
      try {
        const parsed = JSON.parse(dataLines.join('\n'));
        if (eventName === 'connected') handlers.onConnected?.();
        else if (eventName === 'notification.created') handlers.onCreated?.(parsed);
        else if (eventName === 'notification.read') handlers.onRead?.(parsed);
        else if (eventName === 'notification.deleted') handlers.onDeleted?.(parsed);
      } catch {
        // Ignore malformed frame
      }
    };

    const run = async () => {
      while (!closed) {
        controller = new AbortController();
        try {
          const token = await this.getToken();
          if (!token || closed) {
            await sleep(backoffMs);
            backoffMs = Math.min(backoffMs * 2, 30000);
            continue;
          }

          const res = await fetch(`${NOTIFICATION_BASE}/api/v1/notifications/stream`, {
            method: 'GET',
            headers: {
              Authorization: `Bearer ${token}`,
              Accept: 'text/event-stream',
            },
            signal: controller.signal,
          });
          if (!res.ok || !res.body) {
            throw new Error(`SSE HTTP ${res.status}`);
          }

          backoffMs = 1500;
          const reader = res.body.getReader();
          const decoder = new TextDecoder();
          let buffer = '';

          while (!closed) {
            const { value, done } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true });
            const frames = buffer.split(/\r?\n\r?\n/);
            buffer = frames.pop() ?? '';
            for (const frame of frames) {
              dispatchFrame(frame);
            }
          }
        } catch {
          if (closed) return;
        }

        if (!closed) {
          await sleep(backoffMs);
          backoffMs = Math.min(backoffMs * 2, 30000);
        }
      }
    };

    void run();

    return () => {
      closed = true;
      controller?.abort();
    };
  }
}
