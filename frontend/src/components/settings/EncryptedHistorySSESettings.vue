<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Toggle from '@/components/common/Toggle.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ userId?: number }>()
const enabled = defineModel<boolean>({ required: true })
const precise = defineModel<boolean>('precise', { required: true })
const lossy = defineModel<boolean>('lossy', { required: true })
const nextTurn = defineModel<boolean>('nextTurn', { required: true })
const crossThread = defineModel<boolean>('crossThread', { required: true })
const ttlHours = defineModel<number | ''>('ttlHours', { required: true })
const { t } = useI18n()
const prefix = 'admin.settings.gatewayForwarding.sseRecovery'
</script>

<template>
  <section class="border-b border-gray-100 pb-5 dark:border-dark-700" aria-labelledby="sse-recovery-label">
    <div class="flex items-start justify-between gap-4">
      <div>
        <div class="flex flex-wrap items-center gap-2">
          <label id="sse-recovery-label" for="openai-sse-recovery">{{ t(`${prefix}.title`) }}</label>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.openaiSSERecovery" :user-id="userId" />
        </div>
        <p id="sse-recovery-hint">{{ t(`${prefix}.hint`) }}</p>
      </div>
      <Toggle
        id="openai-sse-recovery"
        v-model="enabled"
        aria-describedby="sse-recovery-hint"
        data-testid="openai-sse-recovery-toggle"
      />
    </div>
    <div class="mt-4 space-y-4 border-l-2 border-gray-100 pl-4 dark:border-dark-700">
      <div class="flex items-start justify-between gap-4">
        <div>
          <label for="openai-sse-recovery-precise">{{ t(`${prefix}.precise`) }}</label>
          <p id="sse-recovery-precise-hint">{{ t(`${prefix}.preciseHint`) }}</p>
        </div>
        <Toggle
          id="openai-sse-recovery-precise"
          v-model="precise"
          :disabled="!enabled"
          aria-describedby="sse-recovery-precise-hint"
          data-testid="openai-sse-recovery-precise-toggle"
        />
      </div>
      <div class="flex items-start justify-between gap-4">
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <label for="openai-sse-recovery-lossy">{{ t(`${prefix}.lossy`) }}</label>
            <span class="rounded bg-amber-100 px-2 py-0.5 text-xs text-amber-800 dark:bg-amber-900/30 dark:text-amber-300">Beta</span>
          </div>
          <p id="sse-recovery-lossy-hint">{{ t(`${prefix}.lossyHint`) }}</p>
        </div>
        <Toggle
          id="openai-sse-recovery-lossy"
          v-model="lossy"
          :disabled="!enabled"
          aria-describedby="sse-recovery-lossy-hint"
          data-testid="openai-sse-recovery-lossy-toggle"
        />
      </div>
      <div class="flex items-start justify-between gap-4">
        <div>
          <label for="openai-sse-recovery-next-turn">{{ t(`${prefix}.nextTurn`) }}</label>
          <p id="sse-recovery-next-turn-hint">{{ t(`${prefix}.nextTurnHint`) }}</p>
        </div>
        <Toggle
          id="openai-sse-recovery-next-turn"
          v-model="nextTurn"
          :disabled="!enabled"
          aria-describedby="sse-recovery-next-turn-hint"
          data-testid="openai-sse-recovery-next-turn-toggle"
        />
      </div>
      <div class="flex items-start justify-between gap-4">
        <div>
          <label for="openai-sse-recovery-cross-thread">{{ t(`${prefix}.crossThread`) }}</label>
          <p id="sse-recovery-cross-thread-hint">{{ t(`${prefix}.crossThreadHint`) }}</p>
        </div>
        <Toggle
          id="openai-sse-recovery-cross-thread"
          v-model="crossThread"
          :disabled="!enabled || !nextTurn"
          aria-describedby="sse-recovery-cross-thread-hint"
          data-testid="openai-sse-recovery-cross-thread-toggle"
        />
      </div>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <label for="openai-sse-recovery-ttl-hours">{{ t(`${prefix}.ttl`) }}</label>
          <p id="sse-recovery-ttl-hint">{{ t(`${prefix}.ttlHint`) }}</p>
        </div>
        <input
          id="openai-sse-recovery-ttl-hours"
          v-model.number="ttlHours"
          type="number"
          min="1"
          max="168"
          step="1"
          required
          :disabled="!enabled || !nextTurn"
          class="input max-w-24 disabled:cursor-not-allowed disabled:opacity-50"
          aria-describedby="sse-recovery-ttl-hint"
          data-testid="openai-sse-recovery-ttl-hours"
        />
      </div>
    </div>
  </section>
</template>

<style scoped>
label {
  @apply text-sm font-medium text-gray-700 dark:text-gray-300;
}
p {
  @apply mt-1 max-w-2xl text-xs text-gray-500 dark:text-gray-400;
}
</style>
