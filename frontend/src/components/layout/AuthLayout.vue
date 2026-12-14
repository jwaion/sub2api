<template>
  <div class="relative flex min-h-screen flex-col justify-between overflow-x-hidden bg-[var(--clarity-surface)] px-4 py-6 text-gray-950 dark:text-zinc-100 sm:px-6">
    <!-- Subtle Top Grid -->
    <div class="auth-grid-backdrop pointer-events-none absolute inset-x-0 top-0 h-[420px]" aria-hidden="true"></div>

    <!-- Top Utility Bar -->
    <div class="relative z-10 mx-auto flex w-full max-w-5xl items-center justify-between gap-3">
      <router-link
        to="/home"
        class="inline-flex items-center gap-1.5 rounded-full border border-[var(--clarity-border)] bg-[var(--clarity-surface)] px-3 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:border-[var(--clarity-border-strong)] hover:text-gray-950 dark:text-zinc-300 dark:hover:text-white"
      >
        <Icon name="arrowLeft" size="xs" />
        <span>{{ siteName }}</span>
      </router-link>

      <div class="flex items-center gap-1.5">
        <LocaleSwitcher />
        <button
          type="button"
          class="flex h-8 w-8 items-center justify-center rounded-full text-gray-500 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white"
          :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
          :aria-label="isDark ? t('home.switchToLight') : t('home.switchToDark')"
          @click="toggleTheme"
        >
          <Icon v-if="isDark" name="sun" size="sm" />
          <Icon v-else name="moon" size="sm" />
        </button>
      </div>
    </div>

    <!-- Centered Minimal Card -->
    <main class="relative z-10 mx-auto my-8 w-full max-w-[400px]">
      <!-- Brand Header -->
      <div class="mb-7 text-center">
        <router-link to="/home" class="inline-flex flex-col items-center">
          <div class="mb-3 flex h-12 w-12 items-center justify-center overflow-hidden rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-surface)]">
            <img :src="siteLogo || '/logo.svg'" alt="Logo" class="h-full w-full object-contain" />
          </div>
          <div class="text-xl font-bold tracking-tight text-gray-950 dark:text-white">
            {{ siteName }}
          </div>
          <p v-if="settingsLoaded" class="mt-1 text-xs text-gray-500 dark:text-zinc-400">
            {{ siteSubtitle }}
          </p>
        </router-link>
      </div>

      <!-- Form Slot -->
      <div class="rounded-2xl border border-[var(--clarity-border)] bg-[var(--clarity-surface)] p-6 sm:p-7">
        <slot />
      </div>

      <!-- Footer Links -->
      <div class="mt-5 text-center text-sm">
        <slot name="footer" />
      </div>
    </main>

    <!-- Bottom Legal & Copyright -->
    <footer class="relative z-10 mx-auto w-full max-w-2xl space-y-2 pb-2 text-center text-xs text-gray-400 dark:text-zinc-500">
      <div v-if="legalDocuments.length > 0" class="flex flex-wrap items-center justify-center gap-x-4 gap-y-1">
        <router-link
          v-for="doc in legalDocuments"
          :key="doc.id"
          :to="`/legal/${doc.id}`"
          class="transition-colors hover:text-gray-700 dark:hover:text-zinc-300"
        >
          {{ doc.title }}
        </router-link>
      </div>
      <div>&copy; {{ currentYear }} {{ siteName }}. All rights reserved.</div>
    </footer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { sanitizeUrl } from '@/utils/url'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const appStore = useAppStore()

const siteName = computed(() => appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || 'AI API Gateway Platform')
const settingsLoaded = computed(() => appStore.publicSettingsLoaded)
const legalDocuments = computed(() => appStore.cachedPublicSettings?.login_agreement_documents || [])
const currentYear = computed(() => new Date().getFullYear())

const isDark = ref(typeof document !== 'undefined' && document.documentElement.classList.contains('dark'))

function toggleTheme() {
  isDark.value = !isDark.value
  document.documentElement.classList.toggle('dark', isDark.value)
  try {
    localStorage.setItem('theme', isDark.value ? 'dark' : 'light')
  } catch {
    // Ignore storage errors in restricted environments.
  }
}

onMounted(() => {
  appStore.fetchPublicSettings()
})
</script>

<style scoped>
.auth-grid-backdrop {
  background-image:
    linear-gradient(to right, rgba(0, 0, 0, 0.035) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(0, 0, 0, 0.035) 1px, transparent 1px);
  background-size: 36px 36px;
  -webkit-mask-image: radial-gradient(ellipse 70% 70% at 50% 10%, #000 20%, transparent 100%);
  mask-image: radial-gradient(ellipse 70% 70% at 50% 10%, #000 20%, transparent 100%);
}

:global(.dark) .auth-grid-backdrop {
  background-image:
    linear-gradient(to right, rgba(255, 255, 255, 0.04) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(255, 255, 255, 0.04) 1px, transparent 1px);
}
</style>
