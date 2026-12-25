import { ref } from 'vue';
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
  const isIOS =
    /iPhone|iPad|iPod/i.test(ua) ||
    (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  const isSafari = /Safari/i.test(ua) && !/CriOS|FxiOS|EdgiOS/i.test(ua);
  return isIOS && isSafari;
}

let sharedPwa: ReturnType<typeof createPwa> | null = null;

function createPwa() {
  const isOnline = ref(typeof navigator !== 'undefined' ? navigator.onLine : true);
  const needRefresh = ref(false);
  const offlineReady = ref(false);
  const canInstall = ref(false);
  const isStandalone = ref(detectStandalone());
  const isIosSafari = ref(detectIosSafari());

  let deferredPrompt: BeforeInstallPromptEvent | null = null;
  let updateSwFn: ((reloadPage?: boolean) => Promise<void>) | null = null;

  if (typeof window !== 'undefined') {
    window.addEventListener('online', () => {
      isOnline.value = true;
    });
    window.addEventListener('offline', () => {
      isOnline.value = false;
    });
    window.addEventListener('beforeinstallprompt', (e: Event) => {
      e.preventDefault();
      deferredPrompt = e as BeforeInstallPromptEvent;
      canInstall.value = true;
    });
    window.addEventListener('appinstalled', () => {
      deferredPrompt = null;
      canInstall.value = false;
      isStandalone.value = true;
    });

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
        window.setInterval(() => {
          if (document.visibilityState === 'visible' && navigator.onLine) {
            void registration.update();
          }
        }, UPDATE_CHECK_INTERVAL_MS);
      },
    });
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

export function usePwa() {
  if (!sharedPwa) sharedPwa = createPwa();
  return sharedPwa;
}
