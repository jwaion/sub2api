<template>
  <section class="terminal-container" aria-labelledby="home-quickstart-heading">
    <div class="mb-8">
      <h2 id="home-quickstart-heading" class="text-2xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-[28px]">
        {{ t('home.editorial.quickstartTitle') }}
      </h2>
      <p class="mt-2 text-sm text-gray-500 dark:text-zinc-400">
        {{ t('home.editorial.quickstartSubtitle') }}
      </p>
    </div>

    <div class="divide-y divide-[var(--clarity-border)] border-y border-[var(--clarity-border)]">
      <!-- Step 01: Create API Key -->
      <div class="grid grid-cols-1 gap-4 py-7 lg:grid-cols-[260px_1fr] lg:items-center lg:gap-10">
        <div class="flex items-baseline gap-4">
          <span class="tnum font-mono text-sm text-gray-400 dark:text-zinc-500">01</span>
          <h3 class="text-base font-semibold text-gray-950 dark:text-white">
            {{ t('home.editorial.step1Title') }}
          </h3>
        </div>
        <div class="flex flex-col justify-between gap-4 sm:flex-row sm:items-center">
          <p class="text-sm text-gray-500 dark:text-zinc-400">
            {{ t('home.editorial.step1Desc') }}
          </p>
          <router-link
            :to="isAuthenticated ? '/keys' : '/login'"
            class="btn btn-primary btn-pill shrink-0 self-start px-5 py-2 text-xs font-medium sm:self-auto"
          >
            {{ isAuthenticated ? t('home.editorial.step1ActionAuth') : t('home.getStarted') }}
          </router-link>
        </div>
      </div>

      <!-- Step 02: Configure Base URL -->
      <div class="grid grid-cols-1 gap-4 py-7 lg:grid-cols-[260px_1fr] lg:items-start lg:gap-10">
        <div class="flex items-baseline gap-4 lg:pt-1">
          <span class="tnum font-mono text-sm text-gray-400 dark:text-zinc-500">02</span>
          <h3 class="text-base font-semibold text-gray-950 dark:text-white">
            {{ t('home.editorial.step2Title') }}
          </h3>
        </div>
        <div class="space-y-3">
          <p class="text-sm text-gray-500 dark:text-zinc-400">
            {{ t('home.editorial.step2Desc') }}
          </p>
          <div class="overflow-hidden rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-subtle)]">
            <div class="flex items-center justify-between border-b border-[var(--clarity-border)] px-4 py-2.5">
              <span class="font-mono text-xs text-gray-500 dark:text-zinc-400">base_url</span>
              <button
                type="button"
                class="inline-flex items-center gap-1 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-surface)] px-2.5 py-1 text-[11px] font-medium text-gray-700 transition-colors hover:bg-[var(--clarity-hover)] dark:text-zinc-200"
                @click="copyText(normalizedBaseUrl, 'baseUrl')"
              >
                <Icon :name="copiedTarget === 'baseUrl' ? 'check' : 'copy'" size="xs" />
                <span>{{ copiedTarget === 'baseUrl' ? t('home.clarity.copied') : t('home.clarity.copy') }}</span>
              </button>
            </div>
            <div class="overflow-x-auto px-4 py-3.5">
              <code class="font-mono text-[13px] text-gray-950 dark:text-white">{{ normalizedBaseUrl }}</code>
            </div>
          </div>
        </div>
      </div>

      <!-- Step 03: Send First Request -->
      <div class="grid grid-cols-1 gap-4 py-7 lg:grid-cols-[260px_1fr] lg:items-start lg:gap-10">
        <div class="flex items-baseline gap-4 lg:pt-1">
          <span class="tnum font-mono text-sm text-gray-400 dark:text-zinc-500">03</span>
          <h3 class="text-base font-semibold text-gray-950 dark:text-white">
            {{ t('home.editorial.step3Title') }}
          </h3>
        </div>
        <div class="min-w-0 space-y-4">
          <p class="text-sm text-gray-500 dark:text-zinc-400">
            {{ t('home.editorial.step3Desc') }}
          </p>

          <!-- Protocol Underline Tabs + Copyable Endpoint Pill -->
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--clarity-border)]">
            <div class="-mb-px flex items-center gap-5" role="tablist">
              <button
                v-for="proto in protocols"
                :key="proto.id"
                type="button"
                role="tab"
                :aria-selected="activeProto === proto.id"
                class="border-b-2 pb-2.5 text-xs font-medium transition-colors"
                :class="activeProto === proto.id
                  ? 'border-gray-950 text-gray-950 dark:border-white dark:text-white'
                  : 'border-transparent text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200'"
                @click="activeProto = proto.id"
              >
                {{ proto.label }}
              </button>
            </div>

            <button
              type="button"
              class="mb-2 inline-flex max-w-full items-center gap-1.5 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-subtle)] px-3 py-1 font-mono text-[11px] text-gray-600 transition-colors hover:border-[var(--clarity-border-strong)] hover:text-gray-950 dark:text-zinc-300 dark:hover:text-white"
              :title="t('home.clarity.copy')"
              @click="copyText(activeProtocolMeta.endpointPath, 'endpoint')"
            >
              <span class="truncate">{{ activeProtocolMeta.endpointLabel }}</span>
              <Icon :name="copiedTarget === 'endpoint' ? 'check' : 'copy'" size="xs" />
            </button>
          </div>

          <!-- Neutral Code Container -->
          <div class="overflow-hidden rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-subtle)]">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--clarity-border)] px-3.5 py-2.5">
              <div class="inline-flex items-center rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-surface)] p-0.5">
                <button
                  v-for="lang in languages"
                  :key="lang.id"
                  type="button"
                  class="rounded-full px-3 py-1 text-[11px] font-medium transition-colors"
                  :class="activeLang === lang.id
                    ? 'bg-gray-950 text-white dark:bg-white dark:text-zinc-950'
                    : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
                  @click="activeLang = lang.id"
                >
                  {{ lang.label }}
                </button>
              </div>

              <button
                type="button"
                class="inline-flex items-center gap-1 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-surface)] px-2.5 py-1 text-[11px] font-medium text-gray-700 transition-colors hover:bg-[var(--clarity-hover)] dark:text-zinc-200"
                @click="copyText(activeSnippet, 'snippet')"
              >
                <Icon :name="copiedTarget === 'snippet' ? 'check' : 'copy'" size="xs" />
                <span>{{ copiedTarget === 'snippet' ? t('home.clarity.copied') : t('home.clarity.copy') }}</span>
              </button>
            </div>

            <pre class="m-0 overflow-x-auto px-4 py-4 font-mono text-[12.5px] leading-6 text-gray-900 dark:text-zinc-100"><code>{{ activeSnippet }}</code></pre>
          </div>

          <div v-if="docUrl" class="flex justify-end">
            <a
              :href="docUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center gap-1 text-xs font-medium text-gray-500 transition-colors hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white"
            >
              <span>{{ t('home.editorial.fullApiDocs') }}</span>
              <Icon name="externalLink" size="xs" />
            </a>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{
  apiBaseUrl: string
  docUrl: string
  isAuthenticated: boolean
}>()

const { t } = useI18n()

type ProtocolId = 'openai' | 'anthropic' | 'gemini'
type LangId = 'curl' | 'python' | 'javascript'

const activeProto = ref<ProtocolId>('openai')
const activeLang = ref<LangId>('curl')
const copiedTarget = ref<'baseUrl' | 'endpoint' | 'snippet' | null>(null)

const protocols = [
  {
    id: 'openai' as const,
    label: 'OpenAI',
    endpointLabel: 'POST /v1/chat/completions',
    endpointPath: '/v1/chat/completions'
  },
  {
    id: 'anthropic' as const,
    label: 'Anthropic',
    endpointLabel: 'POST /v1/messages',
    endpointPath: '/v1/messages'
  },
  {
    id: 'gemini' as const,
    label: 'Gemini',
    endpointLabel: 'POST /v1beta/models/...:generateContent',
    endpointPath: '/v1beta/models/gemini-2.5-pro:generateContent'
  }
]

const languages = [
  { id: 'curl' as const, label: 'cURL' },
  { id: 'python' as const, label: 'Python' },
  { id: 'javascript' as const, label: 'JavaScript' }
]

const rootBaseUrl = computed(() => {
  const raw = props.apiBaseUrl.trim().replace(/\/+$/, '')
  if (raw) return raw.replace(/\/v1$/i, '')
  if (typeof window !== 'undefined' && window.location?.origin && window.location.origin !== 'null') {
    return window.location.origin
  }
  return 'https://api.example.com'
})

const normalizedBaseUrl = computed(() => `${rootBaseUrl.value}/v1`)

const activeProtocolMeta = computed(
  () => protocols.find(item => item.id === activeProto.value) || protocols[0]
)

const activeSnippet = computed(() => {
  const root = rootBaseUrl.value
  const v1 = normalizedBaseUrl.value

  if (activeProto.value === 'openai') {
    if (activeLang.value === 'curl') {
      return `curl -X POST "${v1}/chat/completions" \\\n  -H "Authorization: Bearer $API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"gpt-5.4","messages":[{"role":"user","content":"Hello"}]}'`
    }
    if (activeLang.value === 'python') {
      return `from openai import OpenAI\n\nclient = OpenAI(base_url="${v1}", api_key="YOUR_API_KEY")\nres = client.chat.completions.create(\n    model="gpt-5.4",\n    messages=[{"role": "user", "content": "Hello"}],\n)\nprint(res.choices[0].message.content)`
    }
    return `import OpenAI from "openai";\n\nconst client = new OpenAI({ baseURL: "${v1}", apiKey: process.env.API_KEY });\nconst res = await client.chat.completions.create({\n  model: "gpt-5.4",\n  messages: [{ role: "user", content: "Hello" }],\n});\nconsole.log(res.choices[0].message.content);`
  }

  if (activeProto.value === 'anthropic') {
    if (activeLang.value === 'curl') {
      return `curl -X POST "${root}/v1/messages" \\\n  -H "x-api-key: $API_KEY" \\\n  -H "anthropic-version: 2023-06-01" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"claude-sonnet-4-6","max_tokens":1024,"messages":[{"role":"user","content":"Hello"}]}'`
    }
    if (activeLang.value === 'python') {
      return `import anthropic\n\nclient = anthropic.Anthropic(base_url="${root}", api_key="YOUR_API_KEY")\nmsg = client.messages.create(\n    model="claude-sonnet-4-6",\n    max_tokens=1024,\n    messages=[{"role": "user", "content": "Hello"}],\n)\nprint(msg.content)`
    }
    return `import Anthropic from "@anthropic-ai/sdk";\n\nconst client = new Anthropic({ baseURL: "${root}", apiKey: process.env.API_KEY });\nconst msg = await client.messages.create({\n  model: "claude-sonnet-4-6",\n  max_tokens: 1024,\n  messages: [{ role: "user", content: "Hello" }],\n});\nconsole.log(msg.content);`
  }

  // Gemini
  if (activeLang.value === 'curl') {
    return `curl -X POST "${root}/v1beta/models/gemini-2.5-pro:generateContent" \\\n  -H "x-goog-api-key: $API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"contents":[{"parts":[{"text":"Hello"}]}]}'`
  }
  if (activeLang.value === 'python') {
    return `from google import genai\n\nclient = genai.Client(api_key="YOUR_API_KEY", http_options={"base_url": "${root}"})\nres = client.models.generate_content(model="gemini-2.5-pro", contents="Hello")\nprint(res.text)`
  }
  return `import { GoogleGenAI } from "@google/genai";\n\nconst ai = new GoogleGenAI({ apiKey: process.env.API_KEY, httpOptions: { baseUrl: "${root}" } });\nconst res = await ai.models.generateContent({ model: "gemini-2.5-pro", contents: "Hello" });\nconsole.log(res.text);`
})

function copyText(text: string, target: 'baseUrl' | 'endpoint' | 'snippet') {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    navigator.clipboard.writeText(text).catch(() => {})
  }
  copiedTarget.value = target
  window.setTimeout(() => {
    if (copiedTarget.value === target) copiedTarget.value = null
  }, 1500)
}
</script>
