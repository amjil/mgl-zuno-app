import { defineConfig, loadEnv } from 'vite';
import vue from '@vitejs/plugin-vue';
import { VitePWA } from 'vite-plugin-pwa';
import path from 'node:path';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  const storageTarget = env.VITE_STORAGE_URL || 'http://127.0.0.1:5000';

  return {
    plugins: [
      vue(),
      VitePWA({
        strategies: 'injectManifest',
        srcDir: 'src',
        filename: 'sw.ts',
        registerType: 'prompt',
        injectManifest: {
          globPatterns: ['**/*.{js,css,html,svg,png,ico,woff2,ttf}'],
          maximumFileSizeToCacheInBytes: 5 * 1024 * 1024,
        },
        includeAssets: [
          'icons/zuno-icon.svg',
          'apple-touch-icon-180x180.png',
          'pwa-192x192.png',
          'pwa-512x512.png',
          'maskable-icon-512x512.png',
        ],
        manifest: {
          id: '/',
          name: 'Zuno — ᠵᠦᠨᠣ',
          short_name: 'Zuno',
          description: 'Таны дуу хоолой. Таны ертөнц.',
          lang: 'mn-Mong',
          start_url: '/',
          scope: '/',
          display: 'standalone',
          orientation: 'any',
          launch_handler: {
            client_mode: ['focus-existing', 'auto'],
          },
          theme_color: '#e4edf8',
          background_color: '#f8fbff',
          icons: [
            { src: '/pwa-192x192.png', sizes: '192x192', type: 'image/png' },
            { src: '/pwa-512x512.png', sizes: '512x512', type: 'image/png' },
            {
              src: '/maskable-icon-512x512.png',
              sizes: '512x512',
              type: 'image/png',
              purpose: 'maskable',
            },
          ],
          shortcuts: [
            {
              name: 'New Post · ᠨᠡᠢᠲᠡᠯᠡᠬᠦ',
              short_name: 'Post',
              url: '/?compose=1',
              icons: [{ src: '/pwa-192x192.png', sizes: '192x192' }],
            },
            {
              name: 'Explore · ᠨᠡᠭᠡᠭᠡᠬᠦ',
              short_name: 'Explore',
              url: '/explore',
              icons: [{ src: '/pwa-192x192.png', sizes: '192x192' }],
            },
            {
              name: 'Messages · ᠵᠤᠷᠪᠤᠰ',
              short_name: 'Messages',
              url: '/messages',
              icons: [{ src: '/pwa-192x192.png', sizes: '192x192' }],
            },
          ],
          share_target: {
            action: '/',
            method: 'GET',
            params: {
              title: 'share_title',
              text: 'share_text',
              url: 'share_url',
            },
          },
        },
        devOptions: {
          enabled: false,
        },
      }),
    ],
    resolve: {
      alias: {
        '@mgl-messaging': path.resolve(__dirname, '../../mgl-messaging/src/sdk/messaging'),
        vue: path.resolve(__dirname, 'node_modules/vue'),
        '@': path.resolve(__dirname, 'src'),
      },
      dedupe: ['vue'],
    },
    server: {
      host: '0.0.0.0',
      port: 5174,
      strictPort: true,
      fs: {
        allow: [path.resolve(__dirname, '../..')],
      },
      proxy: {
        '/storage': {
          target: storageTarget,
          changeOrigin: true,
          rewrite: (p) => p.replace(/^\/storage/, ''),
        },
      },
    },
    optimizeDeps: {
      exclude: ['mgl-common-ui', 'mgl-web-ime'],
    },
  };
});
