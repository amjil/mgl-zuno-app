import { defineConfig, loadEnv } from 'vite';
import vue from '@vitejs/plugin-vue';
import path from 'node:path';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  const storageTarget = env.VITE_STORAGE_URL || 'http://127.0.0.1:5000';

  return {
    plugins: [vue()],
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
