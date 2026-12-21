<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PerRequestZeroUsagePolicy } from '@/api/admin/settings'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ policy?: PerRequestZeroUsagePolicy, saving: boolean }>()
const { t } = useI18n()
const modes = ['review_failed', 'verified_only', 'zero_text', 'always_free'] as const
const mode = ref<PerRequestZeroUsagePolicy['mode']>('review_failed')
const sites = ref('')
const rules = ref<NonNullable<PerRequestZeroUsagePolicy['final_debit_headers']>>([])
const advanced = ref<HTMLDetailsElement>()
const error = ref('')
const available = computed(() => !!props.policy && modes.includes(props.policy.mode))
let saved = ''

// Keep the persisted value separate from the draft so saving another tab never
// creates a database override for an unchanged file-based policy.
watch(() => props.policy, policy => {
  if (!policy) return
  mode.value = policy.mode
  sites.value = (policy.final_receipt_sites ?? []).join('\n')
  rules.value = (policy.final_debit_headers ?? []).map(rule => ({ ...rule }))
  saved = draftKey()
  error.value = ''
}, { immediate: true })

function draftKey() {
  return JSON.stringify([mode.value, sites.value, rules.value])
}

function siteKey(input: string): string | null {
  if (!/^https:\/\/[^/]/i.test(input) || /[\\*?#\s]/.test(input)) return null
  try {
    // Reject dot segments before URL can silently resolve them to another tenant.
    const decoded = decodeURIComponent(input)
    if (/[\\*]/.test(decoded) || decoded.split('/').some(segment => segment === '.' || segment === '..')) return null
    const url = new URL(input)
    if (!url.hostname || /:$|@/.test(input.split('/')[2])) return null
    const path = url.pathname.replace(/\/+$/, '').replace(/\/v1$/, '').replace(/\/+$/, '')
    return path.endsWith('/v1') ? null : url.origin + path
  } catch {
    return null
  }
}

function validHeader(name: string): boolean {
  const compact = name.toLowerCase().replace(/[^a-z0-9]/g, '')
  return name.length <= 64 && /^x-[!#$%&'+.\-^_\x60|~0-9a-z]+$/i.test(name) &&
    compact.length > 1 && !/auth|key|proxy|forwarded|realip|clientip|clientrequestid/.test(compact) &&
    !/secret|token|cookie|password|passwd|passphrase|session|signature|credential|jwt|bearer|^x-(codex-turn-(state|metadata)|grok-conv-id)$/i.test(name)
}

function invalid(message: string, line: number) {
  if (message !== 'invalidSite' && advanced.value) advanced.value.open = true
  error.value = t('admin.settings.zeroUsage.' + message, { line })
  return { error: error.value }
}

function collectUpdate(): { policy?: PerRequestZeroUsagePolicy, error?: string } {
  error.value = ''
  if (!available.value || saved === draftKey()) return {}
  const seen = new Set<string>()
  const receiptSites: string[] = []
  for (const [index, raw] of sites.value.split('\n').entries()) {
    const site = raw.trim()
    if (!site) continue
    const key = siteKey(site)
    if (!key) return invalid('invalidSite', index + 1)
    if (!seen.has(key)) receiptSites.push(site)
    seen.add(key)
  }
  const headers = rules.value.map(rule => ({
    site: rule.site.trim(),
    request_id_header: rule.request_id_header.trim(),
    debit_header: rule.debit_header.trim()
  }))
  for (const [index, rule] of headers.entries()) {
    const key = siteKey(rule.site)
    if (!key) return invalid('invalidHeaderSite', index + 1)
    if (seen.has(key)) return invalid('duplicate', index + 1)
    seen.add(key)
    if (!validHeader(rule.request_id_header) || !validHeader(rule.debit_header) ||
      rule.request_id_header.toLowerCase() === rule.debit_header.toLowerCase()) {
      return invalid('invalidHeaders', index + 1)
    }
  }
  return { policy: { mode: mode.value, final_receipt_sites: receiptSites, final_debit_headers: headers } }
}

defineExpose({ collectUpdate })
</script>

<template>
  <p v-if="!available" class="p-6 text-sm text-amber-700 dark:text-amber-300">{{ t('admin.settings.zeroUsage.unavailable') }}</p>
  <fieldset v-else :disabled="saving" aria-labelledby="settings-section-per-request-zero-usage" class="min-w-0 space-y-5 p-6" @input="error = ''">
    <div>
      <div class="grid gap-3 md:grid-cols-2">
        <label
          v-for="option in modes" :key="option"
          class="flex cursor-pointer items-start gap-3 rounded-xl border p-4 transition-colors focus-within:ring-2 focus-within:ring-primary-400"
          :class="mode === option
            ? 'border-primary-500 bg-primary-50 dark:border-primary-400 dark:bg-primary-900/20'
            : 'border-gray-200 hover:bg-gray-50 dark:border-dark-600 dark:hover:bg-dark-700'"
        >
          <input v-model="mode" type="radio" name="per-request-zero-usage" :value="option" class="mt-0.5 h-4 w-4 shrink-0 accent-primary-600" />
          <span>
            <span class="block text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.settings.zeroUsage.' + option) }}</span>
            <span class="mt-1 block text-xs leading-5 text-gray-600 dark:text-gray-400">{{ t('admin.settings.zeroUsage.' + option + 'Hint') }}</span>
          </span>
        </label>
      </div>
      <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.settings.zeroUsage.exclusions') }}</p>
      <div aria-live="polite">
        <p v-if="mode === 'review_failed'" class="mt-3 text-sm leading-6 text-gray-700 dark:text-gray-300" data-testid="receipt-review-scope">
          {{ t('admin.settings.zeroUsage.reviewScope') }}
        </p>
        <p v-if="mode !== 'verified_only' || (!sites.trim() && !rules.length)" class="mt-3 flex items-start gap-2 rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300" data-testid="zero-usage-risk">
          <Icon name="exclamationTriangle" size="sm" class="mt-0.5 shrink-0" />
          {{ mode === 'review_failed' ? t('admin.settings.zeroUsage.reviewRisk') : mode === 'verified_only' ? t('admin.settings.zeroUsage.noProof') : mode === 'always_free' ? t('admin.settings.zeroUsage.allCosts') : t('admin.settings.zeroUsage.unknownCost') }}
        </p>
      </div>
    </div>

    <div>
      <label for="zero-usage-sites" class="block text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.settings.zeroUsage.sites') }}</label>
      <p id="zero-usage-sites-hint" class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.settings.zeroUsage.sitesHint') }}</p>
      <textarea id="zero-usage-sites" v-model="sites" class="input mt-2 w-full font-mono text-sm" rows="2" placeholder="https://api.example.com" spellcheck="false" autocomplete="off" aria-describedby="zero-usage-sites-hint" />
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.zeroUsage.sitesScope') }}</p>
    </div>

    <details ref="advanced" class="group border-t border-gray-100 pt-4 dark:border-dark-700">
      <summary class="flex cursor-pointer list-none items-center gap-2 text-sm font-medium text-gray-800 dark:text-gray-200">
        <Icon name="chevronDown" size="sm" class="shrink-0 transition-transform group-open:rotate-180" />
        {{ t('admin.settings.zeroUsage.headers') }}
        <span v-if="rules.length" class="rounded bg-gray-100 px-2 py-0.5 text-xs dark:bg-dark-700">{{ rules.length }}</span>
      </summary>
      <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('admin.settings.zeroUsage.headersHint') }}</p>
      <div v-for="(rule, index) in rules" :key="index" class="mt-4 grid items-end gap-3 rounded-lg bg-gray-50 p-3 dark:bg-dark-700 lg:grid-cols-[1.2fr_1fr_1fr_auto]" data-testid="zero-usage-header">
        <label class="min-w-0 text-xs font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.settings.zeroUsage.site') }}
          <input v-model="rule.site" type="url" class="input mt-1 w-full font-mono text-sm" placeholder="https://provider.example.com" spellcheck="false" autocomplete="off" />
        </label>
        <label class="min-w-0 text-xs font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.settings.zeroUsage.requestIdHeader') }}
          <input v-model="rule.request_id_header" class="input mt-1 w-full font-mono text-sm" placeholder="X-Request-Id" spellcheck="false" autocomplete="off" />
        </label>
        <label class="min-w-0 text-xs font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.settings.zeroUsage.debitHeader') }}
          <input v-model="rule.debit_header" class="input mt-1 w-full font-mono text-sm" placeholder="X-Final-Debit" spellcheck="false" autocomplete="off" />
        </label>
        <button type="button" class="btn btn-secondary justify-self-end text-red-600 dark:text-red-400" :aria-label="t('admin.settings.zeroUsage.remove', { line: index + 1 })" @click="rules.splice(index, 1); error = ''">
          <Icon name="trash" size="sm" />
        </button>
      </div>
      <button type="button" class="btn btn-secondary mt-3 gap-2" data-testid="zero-usage-add-header" @click="rules.push({ site: '', request_id_header: '', debit_header: '' })">
        <Icon name="plus" size="sm" />{{ t('admin.settings.zeroUsage.add') }}
      </button>
    </details>
    <p v-if="error" id="zero-usage-error" role="alert" tabindex="-1" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
  </fieldset>
</template>
