<template>
  <div class="space-y-3" data-testid="gemini-upstream-protocol">
    <div class="flex items-center gap-2">
      <label class="input-label mb-0" for="gemini-upstream-protocol-select">{{ t('admin.accounts.gemini.upstreamProtocol.title') }}</label>
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.geminiUpstreamProtocols" :user-id="userId" />
    </div>
    <select id="gemini-upstream-protocol-select" class="input" :value="modelValue" @change="changeProtocol">
      <option value="gemini">Gemini GenerateContent</option>
      <option value="chat_completions">OpenAI Chat Completions</option>
      <option value="responses">OpenAI Responses</option>
      <option value="anthropic">Anthropic Messages</option>
      <option value="adaptive">{{ t('admin.accounts.cnProviders.apiProtocol.adaptive') }}</option>
    </select>
    <p class="input-hint">{{ t('admin.accounts.gemini.upstreamProtocol.hint') }}</p>
    <div v-if="modelValue === 'gemini'" class="flex items-start justify-between gap-4" data-testid="gemini-passthrough">
      <div>
        <div class="flex items-center gap-2">
          <label for="gemini-passthrough-toggle" class="input-label mb-0">{{ t('admin.accounts.gemini.passthrough') }}</label>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.geminiPassthrough" :user-id="userId" />
        </div>
        <p id="gemini-passthrough-hint" class="input-hint">{{ t('admin.accounts.gemini.passthroughHint') }}</p>
      </div>
      <button
        id="gemini-passthrough-toggle" type="button" role="switch" :aria-checked="!!passthrough"
        aria-describedby="gemini-passthrough-hint"
        class="relative inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors"
        :class="passthrough ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'"
        @click="emit('update:passthrough', !passthrough)"
      >
        <span class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform" :class="passthrough ? 'translate-x-6' : 'translate-x-1'" />
      </button>
    </div>
    <div v-if="modelValue === 'adaptive'" class="space-y-3">
      <p class="input-hint">{{ t('admin.accounts.gemini.upstreamProtocol.adaptiveHint') }}</p>
      <label v-for="protocol in GEMINI_UPSTREAM_PROTOCOLS" :key="protocol" class="block">
        <span class="input-label">{{ labels[protocol] }}</span>
        <input type="url" class="input" :value="urls[protocol]" placeholder="https://api.example.com" @input="changeURL(protocol, $event)" />
      </label>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { GEMINI_UPSTREAM_PROTOCOLS, type GeminiUpstreamProtocol, type GeminiProtocolURLs } from '@/utils/geminiUpstreamProtocol'
const props = defineProps<{ modelValue: GeminiUpstreamProtocol; urls: GeminiProtocolURLs; passthrough?: boolean; userId?: number }>()
const emit = defineEmits<{ 'update:modelValue': [value: GeminiUpstreamProtocol]; 'update:urls': [value: GeminiProtocolURLs]; 'update:passthrough': [value: boolean] }>()
const { t } = useI18n()
const labels = { gemini: 'Gemini GenerateContent', chat_completions: 'OpenAI Chat Completions', responses: 'OpenAI Responses', anthropic: 'Anthropic Messages' }
function changeProtocol(event: Event) {
  const protocol = (event.target as HTMLSelectElement).value as GeminiUpstreamProtocol
  if (protocol !== 'gemini' && props.passthrough) emit('update:passthrough', false)
  emit('update:modelValue', protocol)
}
function changeURL(protocol: keyof GeminiProtocolURLs, event: Event) {
  emit('update:urls', { ...props.urls, [protocol]: (event.target as HTMLInputElement).value })
}
</script>
