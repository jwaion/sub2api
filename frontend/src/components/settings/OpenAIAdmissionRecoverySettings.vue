<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Toggle from '@/components/common/Toggle.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ userId?: number }>()
const enabled = defineModel<boolean>({ required: true })
const sameAccount = defineModel<boolean>('sameAccount', { required: true })
const delayMs = defineModel<number | ''>('delayMs', { required: true })
const failover = defineModel<boolean>('failover', { required: true })
const { t } = useI18n()
const prefix = 'admin.settings.gatewayForwarding.admissionRecovery'
</script>

<template>
  <section class="border-b border-gray-100 pb-5 dark:border-dark-700" aria-labelledby="admission-recovery-label">
    <div class="flex items-start justify-between gap-4">
      <div>
        <div class="flex flex-wrap items-center gap-2">
          <label id="admission-recovery-label" for="openai-admission-recovery">{{ t(`${prefix}.title`) }}</label>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.openaiAdmissionRecovery" :user-id="userId" />
        </div>
        <p id="admission-recovery-hint">{{ t(`${prefix}.hint`) }}</p>
      </div>
      <Toggle
        id="openai-admission-recovery"
        v-model="enabled"
        aria-describedby="admission-recovery-hint"
        data-testid="openai-admission-recovery-toggle"
      />
    </div>
    <div class="mt-4 space-y-4 border-l-2 border-gray-100 pl-4 dark:border-dark-700">
      <div class="flex items-start justify-between gap-4">
        <div>
          <label for="openai-admission-recovery-same-account">{{ t(`${prefix}.sameAccount`) }}</label>
          <p id="admission-recovery-same-account-hint">{{ t(`${prefix}.sameAccountHint`) }}</p>
        </div>
        <Toggle
          id="openai-admission-recovery-same-account"
          v-model="sameAccount"
          :disabled="!enabled"
          aria-describedby="admission-recovery-same-account-hint"
          data-testid="openai-admission-recovery-same-account-toggle"
        />
      </div>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="min-w-40 flex-1">
          <label for="openai-admission-recovery-delay-ms">{{ t(`${prefix}.delay`) }}</label>
          <p id="admission-recovery-delay-hint">{{ t(`${prefix}.delayHint`) }}</p>
        </div>
        <input
          id="openai-admission-recovery-delay-ms"
          v-model.number="delayMs"
          type="number"
          min="0"
          max="3000"
          step="1"
          required
          :disabled="!enabled || !sameAccount"
          class="input max-w-20 disabled:cursor-not-allowed disabled:opacity-50 sm:max-w-24"
          aria-describedby="admission-recovery-delay-hint"
          data-testid="openai-admission-recovery-delay-ms"
        />
      </div>
      <div class="flex items-start justify-between gap-4">
        <div>
          <label for="openai-admission-recovery-failover">{{ t(`${prefix}.failover`) }}</label>
          <p id="admission-recovery-failover-hint">{{ t(`${prefix}.failoverHint`) }}</p>
        </div>
        <Toggle
          id="openai-admission-recovery-failover"
          v-model="failover"
          :disabled="!enabled"
          aria-describedby="admission-recovery-failover-hint"
          data-testid="openai-admission-recovery-failover-toggle"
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
