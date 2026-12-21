<template>
  <div class="space-y-16">
    <!-- Section 2: Data Overview & Supported Models -->
    <section aria-labelledby="home-overview-heading">
      <div class="mb-6">
        <h2 id="home-overview-heading" class="text-2xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-[28px]">
          {{ t('home.editorial.overviewTitle') }}
        </h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-zinc-400">
          {{ hasLivePlaza ? t('home.editorial.overviewLiveSubtitle') : t('home.editorial.overviewFallbackSubtitle') }}
        </p>
      </div>

      <!-- 2 Relaxed Neutral KPI Cards -->
      <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <div class="rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-subtle)] px-6 py-5">
          <div class="flex items-center gap-2 text-xs font-medium text-gray-500 dark:text-zinc-400">
            <Icon name="cpu" size="sm" />
            <span>{{ t('home.editorial.kpiModelsLabel') }}</span>
          </div>
          <div class="tnum mt-3 text-3xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-4xl">
            {{ modelCountDisplay }}
          </div>
        </div>

        <div class="rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-subtle)] px-6 py-5">
          <div class="flex items-center gap-2 text-xs font-medium text-gray-500 dark:text-zinc-400">
            <Icon name="server" size="sm" />
            <span>{{ t('home.editorial.kpiPlatformsLabel') }}</span>
          </div>
          <div class="tnum mt-3 text-3xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-4xl">
            {{ platformCountDisplay }}
          </div>
        </div>
      </div>

      <!-- Supported AI Model Families Strip -->
      <div class="mt-10">
        <div class="mb-4 flex flex-wrap items-baseline justify-between gap-2">
          <h3 class="text-base font-semibold tracking-tight text-gray-950 dark:text-white">
            {{ t('home.providers.title') }}
          </h3>
          <span class="text-xs text-gray-500 dark:text-zinc-400">
            {{ t('home.providers.description') }}
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-2.5">
          <div
            v-for="family in providerFamilies"
            :key="family.id"
            class="inline-flex items-center gap-2 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-surface)] px-3.5 py-2 text-xs font-medium text-gray-800 transition-colors hover:border-[var(--clarity-border-strong)] dark:text-zinc-200"
          >
            <ModelIcon v-if="family.iconType === 'model'" :model="family.icon" size="15px" />
            <PlatformIcon v-else :platform="family.icon" size="sm" :class="family.iconClass" />
            <span>{{ family.label }}</span>
          </div>

          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="inline-flex items-center gap-1 rounded-full border border-dashed border-[var(--clarity-border-strong)] px-3.5 py-2 text-xs font-medium text-gray-600 transition-colors hover:border-gray-900 hover:text-gray-950 dark:text-zinc-400 dark:hover:border-white dark:hover:text-white"
          >
            <span>+ {{ t('home.providers.more') }}</span>
          </router-link>
        </div>
      </div>
    </section>

    <!-- Section 3: Transparent Pay-As-You-Go Pricing -->
    <section aria-labelledby="home-pricing-heading">
      <div class="mb-6 flex flex-col justify-between gap-4 sm:flex-row sm:items-end">
        <div>
          <h2 id="home-pricing-heading" class="text-2xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-[28px]">
            {{ t('home.editorial.pricingTitle') }}
          </h2>
          <p class="mt-2 text-sm text-gray-500 dark:text-zinc-400">
            {{ hasLivePlaza ? t('home.editorial.pricingLiveSubtitle') : t('home.editorial.pricingFallbackSubtitle') }}
          </p>
        </div>

        <router-link
          :to="showModelPlazaEntry ? '/model-plaza' : (isAuthenticated ? dashboardPath : '/login')"
          class="inline-flex shrink-0 items-center gap-1.5 self-start rounded-full border border-[var(--clarity-border-strong)] bg-[var(--clarity-surface)] px-4 py-2 text-xs font-medium text-gray-900 transition-colors hover:bg-[var(--clarity-subtle)] dark:text-zinc-100 sm:self-auto"
        >
          <span>
            {{
              showModelPlazaEntry
                ? (hasLivePlaza
                  ? t('home.editorial.viewAllModels', { count: uniqueModelCount })
                  : t('home.editorial.exploreModelPlaza'))
                : (isAuthenticated ? t('home.goToDashboard') : t('home.getStarted'))
            }}
          </span>
          <Icon name="arrowRight" size="xs" />
        </router-link>
      </div>

      <!-- Borderless Hairline Table -->
      <div class="overflow-x-auto border-t border-[var(--clarity-border)]">
        <table class="w-full min-w-[600px] border-collapse text-left text-sm">
          <thead>
            <tr class="border-b border-[var(--clarity-border)] text-xs font-medium text-gray-500 dark:text-zinc-400">
              <th class="py-3.5 pr-4 font-medium">{{ t('home.editorial.colModel') }}</th>
              <th class="px-4 py-3.5 text-right font-medium">{{ t('home.editorial.colInput') }}</th>
              <th class="px-4 py-3.5 text-right font-medium">{{ t('home.editorial.colCacheInput') }}</th>
              <th class="py-3.5 pl-4 text-right font-medium">{{ t('home.editorial.colOutput') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-[var(--clarity-border)]">
            <tr
              v-for="row in previewRows"
              :key="row.name"
              class="transition-colors hover:bg-[var(--clarity-subtle)]/70"
            >
              <td class="py-3.5 pr-4">
                <div class="flex items-center gap-3">
                  <span class="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-[var(--clarity-border)] bg-[var(--clarity-surface)]">
                    <ModelIcon :model="row.name" size="15px" />
                  </span>
                  <div class="flex min-w-0 flex-wrap items-baseline gap-x-2">
                    <span class="truncate font-mono text-[13px] font-semibold text-gray-950 dark:text-white">
                      {{ row.name }}
                    </span>
                    <span class="text-xs text-gray-400 dark:text-zinc-500">
                      {{ row.vendor }}
                    </span>
                  </div>
                </div>
              </td>
              <td class="tnum px-4 py-3.5 text-right font-mono text-[13px] text-gray-800 dark:text-zinc-200">
                {{ row.inputPrice }}
              </td>
              <td class="tnum px-4 py-3.5 text-right font-mono text-[13px] text-gray-500 dark:text-zinc-400">
                {{ row.cacheInputPrice }}
              </td>
              <td class="tnum py-3.5 pl-4 text-right font-mono text-[13px] font-medium text-gray-950 dark:text-white">
                {{ row.outputPrice }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import ModelIcon from '@/components/common/ModelIcon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import type { ModelPlazaGroup, ModelPlazaResponse, PlazaModel } from '@/api/modelPlaza'
import type { GroupPlatform } from '@/types'
import { formatScaled } from '@/utils/pricing'

const props = defineProps<{
  plazaData: ModelPlazaResponse | null
  showModelPlazaEntry: boolean
  isAuthenticated: boolean
  dashboardPath: string
}>()

const { t } = useI18n()

interface PricingPreviewRow {
  name: string
  vendor: string
  inputPrice: string
  cacheInputPrice: string
  outputPrice: string
}

const FALLBACK_ROWS: PricingPreviewRow[] = [
  { name: 'claude-sonnet-4-6', vendor: 'Anthropic', inputPrice: '$3.00', cacheInputPrice: '$0.30', outputPrice: '$15.00' },
  { name: 'claude-opus-4-6', vendor: 'Anthropic', inputPrice: '$15.00', cacheInputPrice: '$1.50', outputPrice: '$75.00' },
  { name: 'gpt-5.4', vendor: 'OpenAI', inputPrice: '$2.50', cacheInputPrice: '$0.25', outputPrice: '$10.00' },
  { name: 'gpt-5.4-mini', vendor: 'OpenAI', inputPrice: '$0.15', cacheInputPrice: '$0.015', outputPrice: '$0.60' },
  { name: 'gemini-2.5-pro', vendor: 'Google', inputPrice: '$1.25', cacheInputPrice: '$0.31', outputPrice: '$10.00' },
  { name: 'gemini-2.5-flash', vendor: 'Google', inputPrice: '$0.15', cacheInputPrice: '$0.0375', outputPrice: '$0.60' },
  { name: 'deepseek-v3.2', vendor: 'DeepSeek', inputPrice: '$0.27', cacheInputPrice: '$0.07', outputPrice: '$1.10' },
  { name: 'deepseek-r1', vendor: 'DeepSeek', inputPrice: '$0.55', cacheInputPrice: '$0.14', outputPrice: '$2.19' }
]

const VENDOR_BY_PLATFORM: Record<string, string> = {
  anthropic: 'Anthropic',
  openai: 'OpenAI',
  gemini: 'Google',
  antigravity: 'Antigravity',
  grok: 'xAI',
  deepseek: 'DeepSeek',
  qwen: 'Qwen',
  kimi: 'Moonshot',
  zhipu: 'Zhipu AI',
  minimax: 'MiniMax'
}

const providerFamilies = computed<Array<{
  id: string
  label: string
  iconType: 'model' | 'platform'
  icon: string & GroupPlatform
  iconClass?: string
}>>(() => [
  { id: 'claude', label: t('home.providers.claude'), iconType: 'model', icon: 'claude' as string & GroupPlatform },
  { id: 'openai', label: 'GPT / Codex', iconType: 'model', icon: 'openai' as string & GroupPlatform },
  { id: 'gemini', label: t('home.providers.gemini'), iconType: 'model', icon: 'gemini' as string & GroupPlatform },
  { id: 'deepseek', label: 'DeepSeek', iconType: 'model', icon: 'deepseek' as string & GroupPlatform },
  { id: 'grok', label: 'Grok', iconType: 'model', icon: 'xai' as string & GroupPlatform },
  { id: 'qwen', label: 'Qwen', iconType: 'model', icon: 'qwen' as string & GroupPlatform },
  { id: 'antigravity', label: t('home.providers.antigravity'), iconType: 'platform', icon: 'antigravity' as string & GroupPlatform, iconClass: 'text-rose-500' }
])

const allLiveModels = computed(() => {
  const groups = props.plazaData?.groups || []
  const items: Array<{ group: ModelPlazaGroup; model: PlazaModel }> = []
  for (const group of groups) {
    for (const model of group.models || []) {
      items.push({ group, model })
    }
  }
  return items
})

const uniqueModelCount = computed(() => {
  const set = new Set<string>()
  for (const { model } of allLiveModels.value) {
    set.add(model.name)
  }
  return set.size
})

const uniquePlatformCount = computed(() => {
  const set = new Set<string>()
  for (const group of props.plazaData?.groups || []) {
    if (group.platform) set.add(group.platform)
  }
  for (const { model } of allLiveModels.value) {
    if (model.platform) set.add(model.platform)
  }
  return set.size
})

const hasLivePlaza = computed(() => uniqueModelCount.value > 0)

const modelCountDisplay = computed(() => (hasLivePlaza.value ? String(uniqueModelCount.value) : '30+'))
const platformCountDisplay = computed(() => (hasLivePlaza.value ? String(uniquePlatformCount.value) : '6+'))

function resolveVendor(model: PlazaModel, groupPlatform: string): string {
  const lower = model.name.toLowerCase()
  if (lower.includes('claude')) return 'Anthropic'
  if (lower.includes('gpt') || lower.startsWith('o1') || lower.startsWith('o3') || lower.startsWith('o4') || lower.includes('codex')) return 'OpenAI'
  if (lower.includes('gemini')) return 'Google'
  if (lower.includes('deepseek')) return 'DeepSeek'
  if (lower.includes('grok')) return 'xAI'
  if (lower.includes('qwen')) return 'Qwen'
  if (lower.includes('kimi')) return 'Moonshot'
  return VENDOR_BY_PLATFORM[model.platform] || VENDOR_BY_PLATFORM[groupPlatform] || model.platform || groupPlatform
}

interface PreviewPrice {
  value: number
  symbol: '$' | '¥'
  channel: boolean
}

function extractTokenPrice(
  model: PlazaModel,
  group: ModelPlazaGroup,
  field: 'input_price' | 'cache_read_price' | 'output_price'
): PreviewPrice | null {
  const multiplier = group.user_rate_multiplier ?? group.rate_multiplier ?? 1
  const channelPrice = model.pricing?.[field] ?? model.pricing?.intervals?.[0]?.[field] ?? null
  if (typeof channelPrice === 'number' && Number.isFinite(channelPrice)) {
    return { value: channelPrice * multiplier, symbol: '$', channel: true }
  }
  const officialPrice = model.official_pricing?.[field] ?? model.official_pricing?.intervals?.[0]?.[field] ?? null
  if (typeof officialPrice === 'number' && Number.isFinite(officialPrice)) {
    return { value: officialPrice, symbol: model.official_pricing?.currency === 'CNY' ? '¥' : '$', channel: false }
  }
  return null
}

function formatMillion(price: PreviewPrice | null): string {
  if (!price || !Number.isFinite(price.value)) return '—'
  return formatScaled(price.value, 1_000_000, 2, price.symbol)
}

function preferInput(next: PreviewPrice | null, current: PreviewPrice | null): boolean {
  if (!next) return false
  if (!current) return true
  // Never rank a reference quote ahead of a payable price or compare different currencies.
  if (next.channel !== current.channel) return next.channel
  return next.symbol === current.symbol && next.value < current.value
}

const previewRows = computed<PricingPreviewRow[]>(() => {
  if (!hasLivePlaza.value) return FALLBACK_ROWS

  // Deduplicate by model name, keeping the entry with the lowest paid input price.
  const bestByName = new Map<string, {
    vendor: string
    input: PreviewPrice | null
    cache: PreviewPrice | null
    output: PreviewPrice | null
  }>()

  for (const { group, model } of allLiveModels.value) {
    const input = extractTokenPrice(model, group, 'input_price')
    const cache = extractTokenPrice(model, group, 'cache_read_price')
    const output = extractTokenPrice(model, group, 'output_price')
    if (input == null && output == null) continue

    const prev = bestByName.get(model.name)
    if (!prev || preferInput(input, prev.input)) {
      bestByName.set(model.name, {
        vendor: resolveVendor(model, group.platform),
        input,
        cache,
        output
      })
    }
  }

  if (bestByName.size === 0) return FALLBACK_ROWS

  // Pick diverse representatives across major families first, then fill up to 8.
  const entries = Array.from(bestByName.entries())
  const preferredOrder = ['claude', 'gpt', 'gemini', 'deepseek', 'grok', 'qwen']
  const selected: Array<[string, typeof entries[number][1]]> = []
  const usedNames = new Set<string>()

  for (const keyword of preferredOrder) {
    const matches = entries.filter(([name]) => name.toLowerCase().includes(keyword) && !usedNames.has(name))
    for (const item of matches.slice(0, 2)) {
      if (selected.length < 8) {
        selected.push(item)
        usedNames.add(item[0])
      }
    }
  }

  for (const item of entries) {
    if (selected.length >= 8) break
    if (!usedNames.has(item[0])) {
      selected.push(item)
      usedNames.add(item[0])
    }
  }

  return selected.map(([name, info]) => ({
    name,
    vendor: info.vendor,
    inputPrice: formatMillion(info.input),
    cacheInputPrice: formatMillion(info.cache),
    outputPrice: formatMillion(info.output)
  }))
})
</script>
