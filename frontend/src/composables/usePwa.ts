import { onBeforeUnmount, onMounted, ref } from 'vue';
import { registerSW } from 'virtual:pwa-register';

interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>;
  readonly userChoice: Promise<{ outcome: 'accepted' | 'dismissed'; platform: string }>;
}

const UPDATE_CHECK_INTERVAL_MS = 60 * 60 * 1000;

function detectStandalone(): boolean {
  if (typeof window === 'undefined') return false;
  const nav = window.navigator as Navigator & { standalone?: boolean };
  return (
    window.matchMedia?.('(display-mode: standalone)').matches === true ||
    nav.standalone === true
  );
}

function detectIosSafari(): boolean {
  if (typeof window === 'undefined') return false;
  const ua = window.navigator.userAgent;
  const isIOS = /iPhone|iPad|iPod/i.test(ua) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  const isSafari = /Safari/i.test(ua) && !/CriOS|FxiOS|EdgiOS/i.test(ua);
  return isIOS && isSafari;
}

export function usePwa() {
  const isOnline = ref(typeof navigator !== 'undefined' ? navigator.onLine : true);
  const needRefresh = ref(false);
  const offlineReady = ref(false);
  const canInstall = ref(false);
  const isStandalone = ref(detectStandalone());
  const isIosSafari = ref(detectIosSafari());

  let deferredPrompt: BeforeInstallPromptEvent | null = null;
  let updateSwFn: ((reloadPage?: boolean) => Promise<void>) | null = null;
  let updateTimer = 0;

  function onOnline(): void {
    isOnline.value = true;
  }

  function onOffline(): void {
    isOnline.value = false;
  }

  function onBeforeInstallPrompt(e: Event): void {
    e.preventDefault();
    deferredPrompt = e as BeforeInstallPromptEvent;
    canInstall.value = true;
  }

  function onAppInstalled(): void {
    deferredPrompt = null;
    canInstall.value = false;
    isStandalone.value = true;
  }

  async function installApp(): Promise<'accepted' | 'dismissed' | 'unavailable'> {
    if (!deferredPrompt) return 'unavailable';
    await deferredPrompt.prompt();
    const { outcome } = await deferredPrompt.userChoice;
    deferredPrompt = null;
    canInstall.value = false;
    return outcome;
  }

  async function applyUpdate(): Promise<void> {
    if (!updateSwFn) return;
    needRefresh.value = false;
    await updateSwFn(true);
  }

  function dismissUpdate(): void {
    needRefresh.value = false;
  }

  onMounted(() => {
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);
    window.addEventListener('beforeinstallprompt', onBeforeInstallPrompt);
    window.addEventListener('appinstalled', onAppInstalled);

    updateSwFn = registerSW({
      immediate: true,
      onNeedRefresh() {
        needRefresh.value = true;
      },
      onOfflineReady() {
        offlineReady.value = true;
      },
      onRegisteredSW(_swUrl, registration) {
        if (!registration) return;
        updateTimer = window.setInterval(() => {
          if (document.visibilityState === 'visible' && navigator.onLine) {
            void registration.update();
          }
        }, UPDATE_CHECK_INTERVAL_MS);
      },
    });
  });

  onBeforeUnmount(() => {
    window.removeEventListener('online', onOnline);
    window.removeEventListener('offline', onOffline);
    window.removeEventListener('beforeinstallprompt', onBeforeInstallPrompt);
    window.removeEventListener('appinstalled', onAppInstalled);
    window.clearInterval(updateTimer);
  });

  return {
    isOnline,
    needRefresh,
    offlineReady,
    canInstall,
    isStandalone,
    isIosSafari,
    installApp,
    applyUpdate,
    dismissUpdate,
  };
}
