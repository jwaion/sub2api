<template>
  <div class="space-y-4 p-6">
    <p v-if="loading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <div v-else-if="!loaded" class="flex items-center gap-3">
      <p role="alert" class="text-sm text-red-600">{{ t('admin.settings.openaiSpace.loadError') }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.retry') }}</button>
    </div>
    <fieldset v-else :disabled="saving" class="min-w-0 space-y-3">
      <p v-if="!rows.length" class="text-sm text-gray-500 dark:text-dark-300">{{ t('admin.settings.openaiSpace.empty') }}</p>
      <div v-for="(_, i) in rows" :key="i" class="flex flex-wrap items-center gap-2">
        <input v-model="rows[i]" type="text" autocomplete="off" autocapitalize="none" spellcheck="false"
          class="input min-w-0 flex-1 font-mono sm:max-w-md" maxlength="253" data-testid="space-domain"
          :aria-label="t('admin.settings.openaiSpace.host', { index: i + 1 })" :aria-invalid="invalid[i]"
          placeholder="api.example.com" @keydown.enter.prevent />
        <button type="button" class="btn btn-secondary btn-sm" data-testid="space-remove" @click="rows.splice(i, 1)">
          {{ t('admin.settings.openaiSpace.remove') }}
        </button>
      </div>
      <p v-if="invalid.some(Boolean)" role="alert" class="text-sm text-red-600 dark:text-red-400">
        {{ t('admin.settings.openaiSpace.invalid') }}
      </p>
      <div class="flex flex-wrap items-center gap-3">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="rows.length >= 100" data-testid="space-add" @click="rows.push('')">
          {{ t('admin.settings.openaiSpace.add') }}
        </button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="!canSave" data-testid="space-save" @click="save">
          {{ t(saving ? 'common.saving' : 'admin.settings.openaiSpace.save') }}
        </button>
      </div>
    </fieldset>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import { useAppStore } from '@/stores'

const { t } = useI18n()
const store = useAppStore()
const loading = ref(true)
const loaded = ref(false)
const saving = ref(false)
const rows = ref<string[]>([])
const original = ref<string[]>([])
const hosts = computed(() => rows.value.map(v => v.trim().toLowerCase()))
const invalid = computed(() => hosts.value.map((v, i, all) =>
  !v.includes('.') || v.length > 253 || all.indexOf(v) !== i ||
  /^\d+\.\d+\.\d+\.\d+$/.test(v) ||
  v.split('.').some(label => !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label))
))
const canSave = computed(() => loaded.value && !saving.value && !invalid.value.some(Boolean) &&
  JSON.stringify(original.value) !== JSON.stringify(hosts.value))

function apply(domains: string[]) {
  original.value = [...domains]
  rows.value = [...domains]
}

async function load() {
  loading.value = true
  try {
    apply((await adminAPI.settings.getOpenAISpaceDomains()).domains)
    loaded.value = true
  } catch {
    loaded.value = false
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!canSave.value) return
  saving.value = true
  try {
    apply((await adminAPI.settings.updateOpenAISpaceDomains({ domains: hosts.value })).domains)
    store.showSuccess(t('admin.settings.openaiSpace.saved'))
  } catch {
    store.showError(t('admin.settings.openaiSpace.saveError'))
  } finally {
    saving.value = false
  }
}
onMounted(load)
</script>
