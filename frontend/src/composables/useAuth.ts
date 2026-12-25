import { ref } from 'vue';
import {
  fetchSession,
  getLoginRedirectUrl,
  logoutSession,
  type SessionInfo,
  type UserProfile,
} from '../api/zuno';

export function useAuth() {
  const user = ref<UserProfile | null>(null);
  const loading = ref(true);

  let accessToken = '';
  let expiresAtMs = 0;
  let inflightRefresh: Promise<string | null> | null = null;

  async function init(): Promise<boolean> {
    loading.value = true;
    try {
      let sess: SessionInfo | null = null;
      try {
        sess = await fetchSession();
      } catch {
        await new Promise((r) => window.setTimeout(r, 600));
        sess = await fetchSession();
      }
      if (!sess) {
        user.value = null;
        accessToken = '';
        expiresAtMs = 0;
        return false;
      }
      user.value = sess.user;
      accessToken = sess.access_token;
      expiresAtMs = Date.parse(sess.expires_at);
      return true;
    } catch {
      user.value = null;
      accessToken = '';
      expiresAtMs = 0;
      return false;
    } finally {
      loading.value = false;
    }
  }

  async function getOptionalAccessToken(): Promise<string | null> {
    if (!user.value) return null;
    if (accessToken && Date.now() < expiresAtMs - 60_000) {
      return accessToken;
    }
    if (!inflightRefresh) {
      inflightRefresh = fetchSession()
        .then((sess) => {
          if (!sess) {
            user.value = null;
            accessToken = '';
            expiresAtMs = 0;
            return null;
          }
          user.value = sess.user;
          accessToken = sess.access_token;
          expiresAtMs = Date.parse(sess.expires_at);
          return accessToken;
        })
        .catch(() => null)
        .finally(() => {
          inflightRefresh = null;
        });
    }
    return inflightRefresh;
  }

  function setUser(updated: UserProfile): void {
    user.value = updated;
  }

  function login(): void {
    const next = window.location.pathname + window.location.search;
    window.location.href = getLoginRedirectUrl(next || '/');
  }

  async function logout(): Promise<void> {
    await logoutSession();
    user.value = null;
    accessToken = '';
    expiresAtMs = 0;
  }

  return {
    user,
    loading,
    init,
    getOptionalAccessToken,
    setUser,
    login,
    logout,
  };
}
