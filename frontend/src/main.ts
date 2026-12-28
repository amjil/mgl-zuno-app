import { createApp } from 'vue';
import 'mgl-common-ui/mgl-common-ui.css';
import 'mgl-web-ime/mgl-web-ime.css';
import '@mgl-messaging/voice/voice.css';
import './styles/theme.css';

import { initVisualViewport, install as installMongolianUI } from 'mgl-common-ui';
import App from './App.vue';

initVisualViewport();
installMongolianUI({
  selector: '.zuno-stream.mn-surface',
  wheel: true,
  keyboard: true,
  drag: true,
  historySwipe: false,
});

try {
  if (localStorage.getItem('zuno_theme') === 'dark') {
    document.documentElement.dataset.theme = 'dark';
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', '#0f192d');
  }
} catch {
  // Ignore storage access errors
}

createApp(App).mount('#app');
