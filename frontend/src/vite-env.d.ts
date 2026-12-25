/// <reference types="vite/client" />
/// <reference types="vite-plugin-pwa/client" />

declare module '*.vue' {
  import type { DefineComponent } from 'vue';
  const component: DefineComponent<object, object, unknown>;
  export default component;
}

declare module 'mgl-common-ui' {
  export interface MnSelectApi {
    destroy(): void;
    sync(): void;
    open(): void;
    close(): void;
  }
  export function initVisualViewport(): void;
  export function install(options?: Record<string, unknown>): void;
  export function wrapEmoji(text: string): string;
  export function enhanceSelect(
    select: HTMLSelectElement,
    options?: { portal?: boolean },
  ): MnSelectApi;

  export interface MnPullRefreshApi {
    setEnabled(enabled: boolean): void;
    destroy(): void;
  }

  export interface MnPullRefreshOptions {
    onRefresh: () => Promise<void> | void;
    content?: HTMLElement | null;
    enabled?: boolean | (() => boolean);
    threshold?: number;
    maxPull?: number;
    holdDistance?: number;
    labels?: {
      pull?: string;
      release?: string;
      refreshing?: string;
    };
  }

  export function attachPullRightRefresh(
    surface: HTMLElement,
    options: MnPullRefreshOptions,
  ): MnPullRefreshApi;
}

declare module 'mgl-web-ime' {
  export class MglIME {
    constructor(opts: Record<string, unknown> & { shouldHandle?: (ev: Event) => boolean });
    profile: 'desktop' | 'mobile';
    keyboardEl?: HTMLElement & { visible?: boolean };
    candidatesEl?: HTMLElement & { visible?: boolean };
    enable(): void;
    disable(): void;
    setKeyboardMode(mode: string): void;
    setMode(mode: 'mongol' | 'latin'): void;
    showKeyboard(): void;
    hideKeyboard(): void;
    syncMobileChrome(): void;
    getState(): {
      enabled: boolean;
      mode: 'mongol' | 'latin';
      composing: boolean;
      composition: string;
      candidates?: unknown[];
      keyboardVisible: boolean;
      candidateVisible: boolean;
    };
    on(event: string, handler: (payload: unknown) => void): () => void;
    destroy(): void;
    core: {
      commitCurrent?(opts?: { addSpaceAfter?: boolean }): Promise<void> | void;
      dismissComposition?(): void;
      cancelComposition?(): void;
    };
  }
}

interface ImportMetaEnv {
  readonly VITE_ZUNO_API_URL: string;
  readonly VITE_STORAGE_URL: string;
  readonly VITE_IME_BASE_URL: string;
  readonly VITE_NOTIFICATION_BASE_URL: string;
  readonly VITE_MESSAGING_URL: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
