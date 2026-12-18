<template>
  <!-- Custom Home Content: Full Page Mode -->
  <div v-if="hasHomeContent" class="min-h-screen">
    <!-- iframe mode -->
    <iframe
      v-if="isHomeContentUrl"
      :src="homeContent.trim()"
      class="h-screen w-full border-0"
      allowfullscreen
    ></iframe>
    <!-- HTML mode - SECURITY: homeContent is admin-only setting, XSS risk is acceptable -->
    <div v-else v-html="homeContent"></div>
  </div>

  <!-- Compact Home Page -->
  <div
    v-else-if="compactHomeEnabled"
    data-testid="compact-home"
    class="flex min-h-screen flex-col bg-[var(--clarity-surface)] text-gray-900 dark:text-white"
  >
    <header class="border-b border-[var(--clarity-border)] px-4 py-3.5 sm:px-6">
      <nav class="mx-auto flex max-w-5xl flex-wrap items-center justify-between gap-3 sm:gap-4">
        <div class="flex min-w-0 flex-1 items-center gap-3">
          <img
            :src="siteLogo || '/logo.svg'"
            alt="Logo"
            class="h-8 w-8 shrink-0 rounded-lg border border-[var(--clarity-border)] object-contain"
          />
          <span class="min-w-0 truncate text-base font-semibold tracking-tight">{{ siteName }}</span>
        </div>
        <div class="flex max-w-full shrink-0 flex-wrap items-center justify-end gap-2">
          <LocaleSwitcher />
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-gray-500 transition-colors hover:bg-[var(--clarity-hover)] dark:text-zinc-400"
            :title="t('home.viewDocs')"
          >
            <Icon name="book" size="md" />
          </a>
          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="flex h-9 shrink-0 items-center gap-1.5 rounded-full px-3 text-sm font-medium text-gray-600 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-900 dark:text-zinc-300 dark:hover:text-white"
            :title="t('nav.modelPlaza')"
          >
            <Icon name="grid" size="md" />
            <span class="hidden sm:inline">{{ t('nav.modelPlaza') }}</span>
          </router-link>
          <router-link
            v-if="showPublicTransitEntry"
            to="/public/transit"
            :aria-label="t('publicTransit.nav')"
            class="flex h-10 shrink-0 items-center gap-1.5 rounded-lg px-2.5 text-sm font-medium text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white"
            :title="t('publicTransit.nav')"
          >
            <Icon name="globe" size="md" />
            <span class="hidden sm:inline">{{ t('publicTransit.nav') }}</span>
          </router-link>
          <button
            type="button"
            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full text-gray-500 transition-colors hover:bg-[var(--clarity-hover)] dark:text-zinc-400"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="md" />
            <Icon v-else name="moon" size="md" />
          </button>
          <router-link
            :to="isAuthenticated ? dashboardPath : '/login'"
            class="btn btn-primary btn-pill btn-sm min-h-9 px-4"
          >
            {{ isAuthenticated ? t('home.dashboard') : t('home.login') }}
          </router-link>
        </div>
      </nav>
    </header>

    <main class="flex min-w-0 flex-1 items-center justify-center px-4 py-16 sm:px-6">
      <div class="min-w-0 max-w-xl text-center">
        <img
          :src="siteLogo || '/logo.svg'"
          alt="Logo"
          class="mx-auto mb-6 h-16 w-16 rounded-2xl border border-[var(--clarity-border)] object-contain p-1.5"
        />
        <h1 class="[overflow-wrap:anywhere] text-3xl font-bold tracking-tight md:text-4xl">{{ siteName }}</h1>
        <p class="mt-3 whitespace-pre-wrap [overflow-wrap:anywhere] text-base text-gray-600 dark:text-zinc-300">{{ siteSubtitle }}</p>
        <router-link
          :to="isAuthenticated ? dashboardPath : '/login'"
          class="btn btn-primary btn-pill btn-lg mt-8 inline-flex px-6"
        >
          {{ isAuthenticated ? t('home.goToDashboard') : t('home.login') }}
        </router-link>
      </div>
    </main>

    <footer class="min-w-0 border-t border-[var(--clarity-border)] px-4 py-5 text-center text-sm text-gray-500 [overflow-wrap:anywhere] sm:px-6 dark:text-zinc-400">
      &copy; {{ currentYear }} {{ siteName }}
    </footer>
  </div>

  <!-- Default Home Page (Editorial Monochrome Developer Infrastructure) -->
  <div
    v-else
    class="relative flex min-h-screen flex-col overflow-x-hidden bg-[var(--clarity-surface)] text-gray-950 dark:text-zinc-100"
  >
    <!-- Subtle Graph-Paper Grid Backdrop -->
    <div class="editorial-grid-backdrop pointer-events-none absolute inset-x-0 top-0 h-[560px]" aria-hidden="true"></div>

    <!-- Sticky Glass Header -->
    <header class="sticky top-0 z-20 border-b border-[var(--clarity-border)] bg-[var(--clarity-surface)]/85 backdrop-blur-md">
      <nav class="mx-auto flex h-16 max-w-[1152px] items-center justify-between gap-4 px-4 sm:px-6">
        <router-link to="/home" class="flex min-w-0 items-center gap-2.5">
          <div class="flex h-8 w-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-[var(--clarity-border)] bg-[var(--clarity-surface)]">
            <img :src="siteLogo || '/logo.svg'" alt="Logo" class="h-full w-full object-contain" />
          </div>
          <span class="truncate text-[15px] font-semibold tracking-tight text-gray-950 dark:text-white">
            {{ siteName }}
          </span>
        </router-link>

        <div class="flex shrink-0 items-center gap-1.5 sm:gap-2.5">
          <LocaleSwitcher />

          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="flex h-9 w-9 items-center justify-center rounded-full text-gray-500 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white"
            :title="t('home.viewDocs')"
            :aria-label="t('home.viewDocs')"
          >
            <Icon name="book" size="sm" />
          </a>

          <router-link
            to="/connect"
            class="hidden items-center gap-1.5 rounded-full px-3 py-1.5 text-[13px] font-medium text-gray-600 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-950 dark:text-zinc-300 dark:hover:text-white md:inline-flex"
          >
            <Icon name="terminal" size="sm" />
            <span>{{ t('home.editorial.navAgentConfig') }}</span>
          </router-link>

          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="hidden items-center gap-1.5 rounded-full px-3 py-1.5 text-[13px] font-medium text-gray-600 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-950 dark:text-zinc-300 dark:hover:text-white sm:inline-flex"
            :title="t('nav.modelPlaza')"
          >
            <Icon name="grid" size="sm" />
            <span>{{ t('nav.modelPlaza') }}</span>
          </router-link>

          <!-- Public transit data is a public, no-login destination. -->
          <router-link
            v-if="showPublicTransitEntry"
            to="/public/transit"
            :aria-label="t('publicTransit.nav')"
            class="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-full px-2 text-[13px] font-medium text-gray-600 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-950 dark:text-zinc-300 dark:hover:text-white sm:px-3"
            :title="t('publicTransit.nav')"
          >
            <Icon name="globe" size="md" />
            <span class="hidden sm:inline">{{ t('publicTransit.nav') }}</span>
          </router-link>

          <button
            type="button"
            class="flex h-9 w-9 items-center justify-center rounded-full text-gray-500 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            :aria-label="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="sm" />
            <Icon v-else name="moon" size="sm" />
          </button>

          <router-link
            v-if="isAuthenticated"
            :to="dashboardPath"
            class="btn btn-primary btn-pill btn-sm inline-flex items-center gap-1.5 px-4 py-1.5"
          >
            <span class="flex h-4 w-4 items-center justify-center rounded-full border border-current text-[10px] font-bold">
              {{ userInitial }}
            </span>
            <span>{{ t('home.dashboard') }}</span>
          </router-link>
          <router-link
            v-else
            to="/login"
            class="inline-flex h-9 items-center justify-center rounded-full border border-[var(--clarity-border-strong)] bg-[var(--clarity-surface)] px-4 text-[13px] font-medium text-gray-900 transition-colors hover:bg-[var(--clarity-subtle)] dark:text-zinc-100"
          >
            {{ t('home.login') }}
          </router-link>
        </div>
      </nav>
    </header>

    <!-- Main Editorial Flow -->
    <main class="relative z-10 mx-auto w-full max-w-[1152px] flex-1 space-y-20 px-4 pb-20 pt-14 sm:space-y-24 sm:px-6 sm:pt-20">
      <!-- Section 1: Centered Hero + Dual Marquee -->
      <section class="text-center">
        <div class="mx-auto max-w-2xl">
          <h1 class="text-4xl font-bold tracking-[-0.035em] text-gray-950 dark:text-white sm:text-5xl lg:text-[54px] lg:leading-[1.1]">
            {{ t('home.heroSubtitle') }}
          </h1>
          <p class="mx-auto mt-4 max-w-xl text-base leading-7 text-gray-500 dark:text-zinc-400 sm:text-[17px]">
            {{ siteSubtitle || t('home.heroDescription') }}
          </p>

          <!-- Dual Pill CTAs -->
          <div class="mt-8 flex flex-wrap items-center justify-center gap-3">
            <router-link
              :to="isAuthenticated ? dashboardPath : '/login'"
              class="btn btn-primary btn-pill inline-flex h-11 items-center gap-2 px-6 text-sm font-medium"
            >
              <span>{{ isAuthenticated ? t('home.goToDashboard') : t('home.getStarted') }}</span>
              <Icon name="arrowRight" size="sm" />
            </router-link>

            <a
              v-if="docUrl"
              :href="docUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="btn btn-secondary btn-pill inline-flex h-11 items-center gap-2 px-6 text-sm font-medium"
            >
              <Icon name="book" size="sm" />
              <span>{{ t('home.viewDocs') }}</span>
            </a>
            <router-link
              v-else-if="showModelPlazaEntry"
              to="/model-plaza"
              class="btn btn-secondary btn-pill inline-flex h-11 items-center gap-2 px-6 text-sm font-medium"
            >
              <Icon name="grid" size="sm" />
              <span>{{ t('nav.modelPlaza') }}</span>
            </router-link>
            <router-link
              v-else
              to="/connect"
              class="btn btn-secondary btn-pill inline-flex h-11 items-center gap-2 px-6 text-sm font-medium"
            >
              <Icon name="terminal" size="sm" />
              <span>{{ t('home.editorial.navAgentConfig') }}</span>
            </router-link>
          </div>
        </div>

        <!-- Dual-Row Ecosystem Marquee with Edge Fade -->
        <div class="editorial-marquee-viewport mt-14 space-y-3" aria-label="Supported AI Coding Agents and Clients">
          <!-- Row 1: Leftward -->
          <div class="editorial-marquee-row">
            <div class="editorial-marquee-track editorial-marquee-left">
              <template v-for="repeat in 2" :key="`r1-${repeat}`">
                <div
                  v-for="item in marqueeRow1"
                  :key="`r1-${repeat}-${item.id}`"
                  :aria-hidden="repeat === 2 ? 'true' : undefined"
                  class="inline-flex shrink-0 items-center gap-2.5 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-surface)] px-4 py-2 text-[13px] font-medium text-gray-800 dark:text-zinc-200"
                >
                  <HomeClientIcon :name="item.icon" size="sm" />
                  <span class="whitespace-nowrap">{{ item.label }}</span>
                </div>
              </template>
            </div>
          </div>

          <!-- Row 2: Rightward -->
          <div class="editorial-marquee-row">
            <div class="editorial-marquee-track editorial-marquee-right">
              <template v-for="repeat in 2" :key="`r2-${repeat}`">
                <div
                  v-for="item in marqueeRow2"
                  :key="`r2-${repeat}-${item.id}`"
                  :aria-hidden="repeat === 2 ? 'true' : undefined"
                  class="inline-flex shrink-0 items-center gap-2.5 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-surface)] px-4 py-2 text-[13px] font-medium text-gray-800 dark:text-zinc-200"
                >
                  <HomeClientIcon :name="item.icon" size="sm" />
                  <span class="whitespace-nowrap">{{ item.label }}</span>
                </div>
              </template>
            </div>
          </div>
        </div>

        <!-- Protocol Note & One-Click Import Hint -->
        <div class="mt-7 flex flex-col items-center gap-2.5 text-xs text-gray-500 dark:text-zinc-400">
          <p>{{ t('home.editorial.heroCompatibilityNote') }}</p>
          <router-link
            v-if="!hideCcsImportButton"
            to="/connect?client=ccswitch"
            class="inline-flex flex-wrap items-center justify-center gap-1.5 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-subtle)] px-3.5 py-1.5 text-xs text-gray-600 transition-colors hover:border-[var(--clarity-border-strong)] hover:text-gray-950 dark:text-zinc-300 dark:hover:text-white"
          >
            <HomeClientIcon name="ccswitch" size="xs" />
            <span class="font-medium text-gray-900 dark:text-white">CC Switch</span>
            <span>&amp;</span>
            <HomeClientIcon name="magpie" size="xs" />
            <span class="font-medium text-gray-900 dark:text-white">magpie</span>
            <span>· {{ t('home.editorial.oneClickImportLabel') }}</span>
            <Icon name="arrowRight" size="xs" />
          </router-link>
        </div>
      </section>

      <!-- Section 2 & 3: Data Overview + Supported Models + Transparent Pay-As-You-Go Table -->
      <HomePricingPreview
        :plaza-data="plazaData"
        :show-model-plaza-entry="showModelPlazaEntry"
        :is-authenticated="isAuthenticated"
        :dashboard-path="dashboardPath"
      />

      <!-- Section 4: Three-Step API Quickstart (contains .terminal-container selector) -->
      <HomeQuickstartSteps
        :api-base-url="apiBaseUrl"
        :doc-url="docUrl"
        :is-authenticated="isAuthenticated"
      />

      <!-- Section 5: Choose Your AI Agent (3x2 Bento Grid + Full-Width Banner) -->
      <section aria-labelledby="home-agents-heading">
        <div class="mb-6 flex flex-col justify-between gap-4 sm:flex-row sm:items-end">
          <div>
            <h2 id="home-agents-heading" class="text-2xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-[28px]">
              {{ t('home.editorial.agentsTitle') }}
            </h2>
            <p class="mt-2 text-sm text-gray-500 dark:text-zinc-400">
              {{ t('home.editorial.agentsSubtitle') }}
            </p>
          </div>

          <router-link
            to="/connect"
            class="inline-flex shrink-0 items-center gap-1.5 self-start rounded-full border border-[var(--clarity-border-strong)] bg-[var(--clarity-surface)] px-4 py-2 text-xs font-medium text-gray-900 transition-colors hover:bg-[var(--clarity-subtle)] dark:text-zinc-100 sm:self-auto"
          >
            <span>{{ t('home.editorial.fullGuideLink') }}</span>
            <Icon name="arrowRight" size="xs" />
          </router-link>
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <router-link
            v-for="agent in agentCards"
            :key="agent.id"
            :to="agent.to"
            class="group flex flex-col justify-between rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-subtle)] p-6 transition-colors hover:border-[var(--clarity-border-strong)] hover:bg-[var(--clarity-hover)]/70"
          >
            <div>
              <div class="flex items-center gap-3">
                <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-[var(--clarity-border)] bg-[var(--clarity-surface)]">
                  <HomeClientIcon :name="agent.icon" size="sm" />
                </span>
                <h3 class="text-base font-semibold text-gray-950 dark:text-white">
                  {{ agent.name }}
                </h3>
              </div>
              <p class="mt-3 text-sm leading-6 text-gray-500 dark:text-zinc-400">
                {{ agent.desc }}
              </p>
            </div>
            <div class="mt-5 inline-flex items-center gap-1 text-xs font-medium text-gray-800 transition-transform group-hover:translate-x-0.5 dark:text-zinc-200">
              <span>{{ t('home.editorial.viewConfig') }}</span>
              <Icon name="arrowRight" size="xs" />
            </div>
          </router-link>
        </div>

        <!-- Full-Width One-Click Import Banner -->
        <router-link
          v-if="!hideCcsImportButton"
          to="/connect?client=ccswitch"
          class="group mt-4 flex flex-col justify-between gap-3 rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-subtle)] px-6 py-4 transition-colors hover:border-[var(--clarity-border-strong)] hover:bg-[var(--clarity-hover)]/70 sm:flex-row sm:items-center"
        >
          <div class="flex items-center gap-3 text-sm text-gray-700 dark:text-zinc-200">
            <div class="flex items-center gap-1.5">
              <HomeClientIcon name="ccswitch" size="sm" />
              <HomeClientIcon name="magpie" size="sm" />
            </div>
            <span>{{ t('home.editorial.agentBannerText') }}</span>
          </div>
          <span class="inline-flex shrink-0 items-center gap-1 text-xs font-semibold text-gray-950 dark:text-white">
            <span>{{ t('home.editorial.agentBannerAction') }}</span>
            <Icon name="arrowRight" size="xs" />
          </span>
        </router-link>
      </section>
    </main>

    <!-- Section 6: Minimal Centered Footer -->
    <footer class="relative z-10 border-t border-[var(--clarity-border)] px-4 py-10 text-center sm:px-6">
      <div class="mx-auto max-w-[1152px] space-y-3 text-xs text-gray-500 dark:text-zinc-400">
        <p>{{ t('home.editorial.footerDisclaimer') }}</p>

        <div v-if="legalDocuments.length > 0" class="flex flex-wrap items-center justify-center gap-x-5 gap-y-2">
          <router-link
            v-for="doc in legalDocuments"
            :key="doc.id"
            :to="`/legal/${doc.id}`"
            class="transition-colors hover:text-gray-950 dark:hover:text-white"
          >
            {{ doc.title }}
          </router-link>
        </div>

        <p class="text-gray-400 dark:text-zinc-500">
          &copy; {{ currentYear }} {{ siteName }}. {{ t('home.footer.allRightsReserved') }}
        </p>

        <div class="flex items-center justify-center gap-5 pt-1">
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="transition-colors hover:text-gray-950 dark:hover:text-white"
          >
            {{ t('home.docs') }}
          </a>
          <a
            :href="githubUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="transition-colors hover:text-gray-950 dark:hover:text-white"
          >
            GitHub
          </a>
        </div>
      </div>
    </footer>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'
import HomeClientIcon from '@/components/home/HomeClientIcon.vue'
import HomePricingPreview from '@/components/home/HomePricingPreview.vue'
import HomeQuickstartSteps from '@/components/home/HomeQuickstartSteps.vue'
import { getModelPlaza, type ModelPlazaResponse } from '@/api/modelPlaza'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'

const { t } = useI18n()

const authStore = useAuthStore()
const appStore = useAppStore()

const siteName = computed(() => appStore.cachedPublicSettings?.site_name || appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.site_logo || appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || 'AI API Gateway Platform')
const docUrl = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.doc_url || appStore.docUrl || ''))
const apiBaseUrl = computed(() => appStore.cachedPublicSettings?.api_base_url || '')
const homeContent = computed(() => appStore.cachedPublicSettings?.home_content || '')
const hasHomeContent = computed(() => homeContent.value.trim().length > 0)
const compactHomeEnabled = computed(() => appStore.cachedPublicSettings?.compact_home_enabled === true)
const hideCcsImportButton = computed(() => appStore.cachedPublicSettings?.hide_ccs_import_button === true)
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))
const legalDocuments = computed(() => appStore.cachedPublicSettings?.login_agreement_documents || [])

const isHomeContentUrl = computed(() => {
  const content = homeContent.value.trim()
  return content.startsWith('http://') || content.startsWith('https://')
})

const isDark = ref(document.documentElement.classList.contains('dark'))
const githubUrl = 'https://github.com/Wei-Shaw/sub2api'
const plazaData = ref<ModelPlazaResponse | null>(null)

const isAuthenticated = computed(() => authStore.isAuthenticated)
const modelPlazaRequiresAuth = computed(
  () => appStore.cachedPublicSettings?.model_plaza_require_auth === true,
)
const showModelPlazaEntry = computed(
  () => modelPlazaEnabled.value && (isAuthenticated.value || !modelPlazaRequiresAuth.value),
)
const showPublicTransitEntry = computed(
  () => appStore.cachedPublicSettings?.public_transit_page_enabled === true,
)
const isAdmin = computed(() => authStore.isAdmin)
const dashboardPath = computed(() => isAdmin.value ? '/admin/dashboard' : '/dashboard')
const userInitial = computed(() => {
  const user = authStore.user
  if (!user || !user.email) return ''
  return user.email.charAt(0).toUpperCase()
})

const currentYear = computed(() => new Date().getFullYear())

const marqueeRow1 = [
  { id: 'claude-code', icon: 'claude-code', label: 'Claude Code' },
  { id: 'codex', icon: 'codex', label: 'Codex' },
  { id: 'deepseek-harness', icon: 'deepseek-harness', label: 'DeepSeek Harness' },
  { id: 'pi', icon: 'pi', label: 'pi' },
  { id: 'gemini-cli', icon: 'gemini-cli', label: 'Gemini CLI' },
  { id: 'opencode', icon: 'opencode', label: 'OpenCode' },
  { id: 'claude-desktop', icon: 'claude-desktop', label: 'Claude Desktop' }
]

const marqueeRow2 = [
  { id: 'cursor', icon: 'cursor', label: 'Cursor' },
  { id: 'vscode', icon: 'vscode', label: 'VS Code' },
  { id: 'openclaw', icon: 'openclaw', label: 'OpenClaw' },
  { id: 'chatbox', icon: 'chatbox', label: 'Chatbox' },
  { id: 'kelivo', icon: 'kelivo', label: 'Kelivo' },
  { id: 'rikkahub', icon: 'rikkahub', label: 'RikkaHub' },
  { id: 'cherry-studio', icon: 'cherry-studio', label: 'Cherry Studio' }
]

const agentCards = computed(() => [
  {
    id: 'claude',
    icon: 'claude-code',
    name: 'Claude Code',
    desc: t('home.editorial.agents.claudeDesc'),
    to: '/connect?client=claude'
  },
  {
    id: 'codex',
    icon: 'codex',
    name: 'Codex',
    desc: t('home.editorial.agents.codexDesc'),
    to: '/connect?client=codex'
  },
  {
    id: 'gemini',
    icon: 'gemini-cli',
    name: 'Gemini CLI',
    desc: t('home.editorial.agents.geminiDesc'),
    to: '/connect?client=gemini'
  },
  {
    id: 'grok',
    icon: 'grok-build',
    name: 'Grok Build',
    desc: t('home.editorial.agents.grokDesc'),
    to: '/connect'
  },
  {
    id: 'opencode',
    icon: 'opencode',
    name: 'OpenCode',
    desc: t('home.editorial.agents.opencodeDesc'),
    to: '/connect'
  },
  {
    id: 'more',
    icon: 'more',
    name: t('home.editorial.agents.moreTitle'),
    desc: t('home.editorial.agents.moreDesc'),
    to: '/connect'
  }
])

function toggleTheme() {
  isDark.value = !isDark.value
  document.documentElement.classList.toggle('dark', isDark.value)
  localStorage.setItem('theme', isDark.value ? 'dark' : 'light')
}

function initTheme() {
  const savedTheme = localStorage.getItem('theme')
  if (
    savedTheme === 'dark' ||
    (!savedTheme && window.matchMedia('(prefers-color-scheme: dark)').matches)
  ) {
    isDark.value = true
    document.documentElement.classList.add('dark')
  }
}

async function loadPublicPlazaPreview() {
  if (hasHomeContent.value || compactHomeEnabled.value || !showModelPlazaEntry.value) return
  try {
    plazaData.value = await getModelPlaza()
  } catch {
    plazaData.value = null
  }
}

onMounted(() => {
  initTheme()
  authStore.checkAuth()
  if (!appStore.publicSettingsLoaded) {
    void appStore.fetchPublicSettings().then(() => {
      void loadPublicPlazaPreview()
    })
  } else {
    void loadPublicPlazaPreview()
  }
})
</script>

<style scoped>
.terminal-container {
  max-width: 100%;
  min-width: 0;
}

.editorial-grid-backdrop {
  background-image:
    linear-gradient(to right, rgba(0, 0, 0, 0.035) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(0, 0, 0, 0.035) 1px, transparent 1px);
  background-size: 36px 36px;
  -webkit-mask-image: radial-gradient(ellipse 80% 70% at 50% 10%, #000 35%, transparent 100%);
  mask-image: radial-gradient(ellipse 80% 70% at 50% 10%, #000 35%, transparent 100%);
}

:global(.dark) .editorial-grid-backdrop {
  background-image:
    linear-gradient(to right, rgba(255, 255, 255, 0.04) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(255, 255, 255, 0.04) 1px, transparent 1px);
}

.editorial-marquee-viewport {
  overflow: hidden;
  -webkit-mask-image: linear-gradient(to right, transparent 0%, #000 8%, #000 92%, transparent 100%);
  mask-image: linear-gradient(to right, transparent 0%, #000 8%, #000 92%, transparent 100%);
}

.editorial-marquee-row {
  display: flex;
  overflow: hidden;
}

.editorial-marquee-track {
  display: flex;
  gap: 0.75rem;
  width: max-content;
  will-change: transform;
}

.editorial-marquee-left {
  animation: editorialMarqueeLeft 36s linear infinite;
}

.editorial-marquee-right {
  animation: editorialMarqueeRight 40s linear infinite;
}

.editorial-marquee-viewport:hover .editorial-marquee-track {
  animation-play-state: paused;
}

@keyframes editorialMarqueeLeft {
  0% { transform: translateX(0); }
  100% { transform: translateX(-50%); }
}

@keyframes editorialMarqueeRight {
  0% { transform: translateX(-50%); }
  100% { transform: translateX(0); }
}

@media (prefers-reduced-motion: reduce) {
  .editorial-marquee-viewport {
    -webkit-mask-image: none;
    mask-image: none;
  }

  .editorial-marquee-track {
    animation: none;
    flex-wrap: wrap;
    justify-content: center;
    width: auto;
  }

  .editorial-marquee-track > [aria-hidden='true'] {
    display: none;
  }
}
</style>
