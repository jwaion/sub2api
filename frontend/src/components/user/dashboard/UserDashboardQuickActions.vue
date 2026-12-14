<template>
  <nav class="signal-actions" :aria-label="t('dashboard.quickActions')">
    <span class="signal-actions-label">{{ t('dashboard.quickActions') }}</span>
    <div class="signal-actions-list">
      <button @click="router.push('/keys')"><Icon name="key" size="sm" /><span>{{ t('dashboard.createApiKey') }}</span></button>
      <button @click="router.push('/usage')"><Icon name="chart" size="sm" /><span>{{ t('dashboard.viewUsage') }}</span></button>
      <button v-if="hasYesterdayRank" type="button" aria-controls="dashboard-yesterday-rank" :aria-expanded="rankExpanded" @click="emit('toggle-yesterday-rank')"><Icon name="trophy" size="sm" /><span>{{ t('usageDiscount.viewYesterday') }}</span></button>
      <button v-if="canUseBatchImage" @click="router.push('/batch-image')"><Icon name="sparkles" size="sm" /><span>{{ t('dashboard.batchImageAgent') }}</span></button>
      <button @click="router.push('/billing?tab=redeem')"><Icon name="gift" size="sm" /><span>{{ t('dashboard.redeemCode') }}</span></button>
    </div>
  </nav>
</template>

<script setup lang="ts">
import './signal-dashboard.css'
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useBatchImageAccess } from '@/composables/useBatchImageAccess'
defineProps<{ hasYesterdayRank?: boolean; rankExpanded?: boolean }>()
const emit = defineEmits<{ (e: 'toggle-yesterday-rank'): void }>()
const router = useRouter()
const { t } = useI18n()
const { canUseBatchImage, refreshBatchImageAccess } = useBatchImageAccess()

onMounted(() => {
  void refreshBatchImageAccess()
})
</script>

<style scoped>
.signal-actions { display: flex; align-items: center; gap: 14px; padding: 10px 14px; min-width: 0; border: 1px solid var(--signal-line, var(--dashboard-line)); border-radius: 12px; background: var(--signal-surface, var(--dashboard-surface)); }
.signal-actions-label { flex-shrink: 0; font-size: 12px; font-weight: 500; color: var(--signal-muted, var(--dashboard-muted)); }
.signal-actions-list { display: flex; flex-wrap: wrap; gap: 6px 8px; min-width: 0; }
.signal-actions button { display: inline-flex; align-items: center; justify-content: flex-start; gap: 7px; min-height: 34px; padding: 6px 12px; border: 1px solid var(--signal-line, var(--dashboard-line)); border-radius: 8px; background: var(--dashboard-subtle, #f8f9fb); font-size: 12.5px; font-weight: 500; color: var(--signal-text, var(--dashboard-text)); text-align: left; transition: background-color 0.15s ease, border-color 0.15s ease; }
.signal-actions button :deep(svg) { color: var(--signal-accent, var(--dashboard-accent)); flex-shrink: 0; }
.signal-actions button:hover { background: var(--signal-surface, var(--dashboard-surface)); border-color: var(--signal-accent, var(--dashboard-accent)); color: var(--signal-accent, var(--dashboard-accent)); }
.signal-actions button:focus-visible { outline: 2px solid var(--signal-accent, var(--dashboard-accent)); outline-offset: 2px; }
@media (max-width: 640px) {
  .signal-actions { flex-direction: column; align-items: stretch; gap: 8px; padding: 12px; }
  .signal-actions-label { padding-top: 0; }
  .signal-actions-list { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); flex: 1; gap: 6px; }
  .signal-actions button { min-height: 44px; padding: 7px 10px; overflow-wrap: anywhere; }
}
</style>
