<template>
  <div class="space-y-4 p-6">
    <p v-if="loading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <div v-else-if="!loaded" class="flex flex-wrap items-center gap-3">
      <p role="alert" class="text-sm text-red-600">{{ t('admin.settings.anthropicDisconnectDrain.loadFailed') }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.refresh') }}</button>
    </div>
    <template v-else>
      <fieldset class="min-w-0 space-y-5" :disabled="saving">
        <div class="flex items-start justify-between gap-4">
          <div>
            <label for="claude-drain-enabled" class="font-medium text-gray-900 dark:text-white">
              {{ t('admin.settings.anthropicDisconnectDrain.enabled') }}
            </label>
            <p id="claude-drain-cost" class="mt-1 text-sm text-amber-700 dark:text-amber-300">
              {{ t('admin.settings.anthropicDisconnectDrain.costHint') }}
            </p>
          </div>
          <Toggle id="claude-drain-enabled" v-model="enabled" aria-describedby="claude-drain-cost" />
        </div>
        <div class="grid gap-5 md:grid-cols-2">
          <div>
            <label for="claude-drain-seconds" class="input-label">{{ t('admin.settings.anthropicDisconnectDrain.seconds') }}</label>
            <input
              id="claude-drain-seconds" v-model.number="seconds" type="number" min="1" :max="maxSeconds" step="1"
              class="input w-32" :aria-invalid="!validSeconds" aria-describedby="claude-drain-seconds-hint" @keydown.enter.prevent
            />
            <p id="claude-drain-seconds-hint" class="mt-1.5 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.settings.anthropicDisconnectDrain.secondsHint') }}
            </p>
            <p v-if="!validSeconds" role="alert" class="mt-1 text-sm text-red-600 dark:text-red-400">
              {{ t('admin.settings.anthropicDisconnectDrain.invalidSeconds', { max: maxSeconds }) }}
            </p>
          </div>
          <fieldset class="min-w-0 space-y-3">
            <legend class="input-label">{{ t('admin.settings.anthropicDisconnectDrain.scope') }}</legend>
            <div class="flex flex-wrap gap-x-5 gap-y-2 text-sm">
              <label v-for="option in (['selected', 'all'] as const)" :key="option" class="flex cursor-pointer items-center gap-2">
                <input v-model="scope" type="radio" name="claude-drain-scope" :value="option" />
                {{ t(`admin.settings.anthropicDisconnectDrain.${option}`) }}
              </label>
            </div>
            <div v-if="scope === 'selected'">
              <label for="claude-drain-accounts" class="input-label">{{ t('admin.settings.anthropicDisconnectDrain.accountIds') }}</label>
              <input
                id="claude-drain-accounts" v-model="accounts" type="text" placeholder="101, 102" class="input"
                :aria-invalid="accountIds === null" aria-describedby="claude-drain-accounts-hint" @keydown.enter.prevent
              />
              <p id="claude-drain-accounts-hint" class="mt-1.5 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.settings.anthropicDisconnectDrain.accountHint') }}
              </p>
              <p v-if="accountIds === null" role="alert" class="mt-1 text-sm text-red-600 dark:text-red-400">
                {{ t('admin.settings.anthropicDisconnectDrain.invalidAccounts') }}
              </p>
            </div>
            <p v-else-if="enabled" role="alert" class="text-sm text-amber-700 dark:text-amber-300">
              {{ t('admin.settings.anthropicDisconnectDrain.allWarning') }}
            </p>
          </fieldset>
        </div>
      </fieldset>
      <div class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-100 pt-4 dark:border-dark-700">
        <div class="space-y-1 text-xs text-gray-500 dark:text-gray-400">
          <p>{{ t(overridden ? 'admin.settings.anthropicDisconnectDrain.overridden' : 'admin.settings.anthropicDisconnectDrain.deployment') }}</p>
          <p>{{ t('admin.settings.anthropicDisconnectDrain.effect') }}</p>
        </div>
        <div class="ml-auto flex flex-wrap gap-2">
          <button v-if="overridden" type="button" class="btn btn-secondary btn-sm" data-testid="claude-drain-reset" :disabled="saving" @click="confirmReset = true">
            {{ t('admin.settings.anthropicDisconnectDrain.reset') }}
          </button>
          <button type="button" class="btn btn-primary btn-sm" data-testid="claude-drain-save" :disabled="saving || !payload" @click="save(false)">
            {{ saving ? t('common.saving') : t('common.save') }}
          </button>
        </div>
      </div>
      <ConfirmDialog
        :show="confirmReset" :title="t('admin.settings.anthropicDisconnectDrain.reset')"
        :message="t('admin.settings.anthropicDisconnectDrain.resetHint')"
        @cancel="confirmReset = false" @confirm="save(true)"
      />
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { AnthropicDisconnectDrainSettings } from '@/api/admin/settings'
import { useAppStore } from '@/stores'
import Toggle from '@/components/common/Toggle.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

const { t } = useI18n()
const appStore = useAppStore()
const loading = ref(true)
const loaded = ref(false)
const saving = ref(false)
const confirmReset = ref(false)
const overridden = ref(false)
const enabled = ref(false)
const seconds = ref<number | string>('')
const accounts = ref('')
const scope = ref<'selected' | 'all'>('selected')

const maxSeconds = 1800
const validSeconds = computed(() => typeof seconds.value === 'number' && Number.isInteger(seconds.value) && seconds.value >= 1 && seconds.value <= maxSeconds)
const accountIds = computed(() => {
  // An empty list means every eligible account. Only an explicit scope choice may send it.
  if (scope.value === 'all') return []
  const ids = new Set<number>()
  for (const part of accounts.value.split(/[,，]/)) {
    const id = Number(part)
    if (!/^\d+$/.test(part.trim()) || !Number.isSafeInteger(id) || id <= 0) return null
    ids.add(id)
  }
  return [...ids]
})

const payload = computed(() => {
  if (!validSeconds.value || !accountIds.value) return null
  return { enabled: enabled.value, timeout_seconds: Number(seconds.value), account_ids: accountIds.value }
})

function apply(settings: AnthropicDisconnectDrainSettings) {
  enabled.value = settings.enabled
  seconds.value = settings.timeout_seconds
  accounts.value = settings.account_ids.join(', ')
  scope.value = settings.account_ids.length ? 'selected' : 'all'
  overridden.value = settings.overridden
}

async function load() {
  loading.value = true
  try {
    apply(await adminAPI.settings.getAnthropicDisconnectDrainSettings())
    loaded.value = true
  } catch {
    loaded.value = false
  } finally {
    loading.value = false
  }
}

async function save(reset: boolean) {
  confirmReset.value = false
  const settings = reset ? { reset: true as const } : payload.value
  if (!loaded.value || saving.value || !settings) return
  saving.value = true
  try {
    apply(await adminAPI.settings.updateAnthropicDisconnectDrainSettings(settings))
    appStore.showSuccess(t(reset ? 'admin.settings.anthropicDisconnectDrain.resetDone' : 'admin.settings.anthropicDisconnectDrain.saved'))
  } catch {
    appStore.showError(t('admin.settings.anthropicDisconnectDrain.saveFailed'))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
