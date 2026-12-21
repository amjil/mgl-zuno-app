<script setup lang="ts">
import { onMounted, ref } from 'vue';
import type { AdminReportItem, ZunoApiClient } from '../api/zuno';

const STATUS_TABS = [
  { id: 'pending', label: 'ᠬᠦᠯᠢᠶᠡᠵᠦ ᠪᠠᠢᠭ᠎ᠠ' },
  { id: 'reviewed', label: 'ᠬᠢᠨᠠᠭᠰᠠᠨ' },
  { id: 'resolved', label: 'ᠰᠢᠢᠳᠪᠦᠷᠢᠯᠡᠭᠰᠡᠨ' },
  { id: 'dismissed', label: 'ᠪᠤᠴᠠᠭᠠᠭᠰᠠᠨ' },
  { id: '', label: 'ᠪᠦᠭᠦᠳᠡ' },
];

const props = defineProps<{
  api: ZunoApiClient;
}>();

const emit = defineEmits<{
  openPostById: [postId: string];
  openProfile: [identifier: string];
  toast: [text: string, kind?: 'info' | 'error'];
}>();

const statusFilter = ref('pending');
const items = ref<AdminReportItem[]>([]);
const cursor = ref('');
const hasMore = ref(false);
const loading = ref(false);
const loadingMore = ref(false);
const busyId = ref('');

async function loadReports(reset = true): Promise<void> {
  if (reset) {
    loading.value = true;
    cursor.value = '';
  } else {
    if (!hasMore.value || loadingMore.value) return;
    loadingMore.value = true;
  }
  try {
    const res = await props.api.adminListReports(statusFilter.value, reset ? '' : cursor.value, 20);
    items.value = reset ? res.items : [...items.value, ...res.items];
    cursor.value = res.nextCursor;
    hasMore.value = res.hasMore;
  } catch (err) {
    emit('toast', err instanceof Error ? err.message : String(err), 'error');
  } finally {
    loading.value = false;
    loadingMore.value = false;
  }
}

function selectStatus(next: string): void {
  if (statusFilter.value === next) return;
  statusFilter.value = next;
  void loadReports(true);
}

async function resolve(
  rep: AdminReportItem,
  status: 'reviewed' | 'resolved' | 'dismissed',
  action: '' | 'hide_post' | 'disable_user' = '',
): Promise<void> {
  if (busyId.value) return;
  busyId.value = rep.report_id;
  try {
    const updated = await props.api.adminResolveReport(rep.report_id, { status, action });
    if (statusFilter.value && statusFilter.value !== updated.status) {
      items.value = items.value.filter((i) => i.report_id !== rep.report_id);
    } else {
      items.value = items.value.map((i) =>
        i.report_id === rep.report_id ? { ...i, status: updated.status, target_inactive: Boolean(action) || i.target_inactive } : i,
      );
    }
    emit('toast', `Report ${updated.status}${action ? ` (${action})` : ''}`);
  } catch (err) {
    emit('toast', err instanceof Error ? err.message : String(err), 'error');
  } finally {
    busyId.value = '';
  }
}

onMounted(() => void loadReports(true));
</script>

<template>
  <div class="zuno-profile-tabs" role="tablist">
    <button
      v-for="tab in STATUS_TABS"
      :key="tab.id || 'all'"
      type="button"
      role="tab"
      class="zuno-tab-btn mn-text"
      :class="{ active: statusFilter === tab.id }"
      @click="selectStatus(tab.id)"
    >
      {{ tab.label }}
    </button>
  </div>

  <div v-if="loading" class="zuno-empty-card mn-text">ᠠᠴᠢᠶᠠᠯᠠᠵᠤ ᠪᠠᠢᠨ᠎ᠠ…</div>
  <div v-else-if="items.length === 0" class="zuno-empty-card mn-text">ᠮᠡᠳᠡᠭᠳᠡᠯ ᠦᠭᠡᠢ</div>

  <article v-for="rep in items" :key="rep.report_id" class="zuno-report-card">
    <div class="zuno-report-meta">
      <span class="zuno-ext-badge">{{ rep.target_type.toUpperCase() }}</span>
      <span class="zuno-ext-badge is-status">{{ rep.status.toUpperCase() }}</span>
      <span class="zuno-post-handle">{{ rep.reason }}</span>
      <span v-if="rep.reporter_username" class="zuno-post-handle">
        by @{{ rep.reporter_username }}
      </span>
    </div>

    <p v-if="rep.target_preview" class="zuno-post-content mn-text zuno-report-preview">
      {{ rep.target_preview }}
    </p>
    <p v-if="rep.description" class="zuno-report-desc mn-text">
      {{ rep.description }}
    </p>
    <span v-if="rep.target_inactive" class="zuno-post-handle">
      [target hidden / inactive]
    </span>

    <div class="zuno-report-actions">
      <button
        v-if="rep.target_type === 'post' && !rep.target_inactive"
        type="button"
        class="zuno-vbtn mn-text"
        @click="emit('openPostById', rep.target_id)"
      >
        ᠦᠵᠡᠬᠦ
      </button>
      <button
        v-else-if="rep.target_type === 'user' && !rep.target_inactive"
        type="button"
        class="zuno-vbtn mn-text"
        @click="emit('openProfile', rep.target_id)"
      >
        ᠨᠢᠭᠤᠷ
      </button>

      <button
        v-if="rep.status === 'pending'"
        type="button"
        class="zuno-vbtn mn-text"
        :disabled="busyId === rep.report_id"
        @click="resolve(rep, 'reviewed')"
      >
        ᠬᠢᠨᠠᠭᠰᠠᠨ
      </button>

      <button
        v-if="rep.status !== 'dismissed'"
        type="button"
        class="zuno-vbtn mn-text"
        :disabled="busyId === rep.report_id"
        @click="resolve(rep, 'dismissed')"
      >
        ᠪᠤᠴᠠᠭᠠᠬᠤ
      </button>

      <button
        v-if="(rep.target_type === 'post' || rep.target_type === 'media') && !rep.target_inactive"
        type="button"
        class="zuno-vbtn danger mn-text"
        :disabled="busyId === rep.report_id"
        @click="resolve(rep, 'resolved', 'hide_post')"
      >
        ᠨᠢᠭᠤᠬᠤ
      </button>

      <button
        type="button"
        class="zuno-vbtn danger mn-text"
        :disabled="busyId === rep.report_id"
        @click="resolve(rep, 'resolved', 'disable_user')"
      >
        ᠬᠠᠭᠠᠬᠤ
      </button>
    </div>
  </article>

  <button
    v-if="hasMore"
    type="button"
    class="zuno-vbtn zuno-load-more mn-text"
    :disabled="loadingMore"
    @click="loadReports(false)"
  >
    {{ loadingMore ? '…' : 'ᠨᠡᠮᠡᠵᠦ ᠦᠵᠡᠬᠦ' }}
  </button>
</template>
