<template>
  <header
    class="sticky top-0 z-30 border-b border-[var(--clarity-border)] bg-[var(--clarity-surface)]/85 backdrop-blur-md"
  >
    <div class="mx-auto flex h-16 max-w-7xl items-center justify-between gap-4 px-4 sm:px-6">
      <!-- Left: Site logo + name -->
      <RouterLink to="/home" class="flex min-w-0 items-center gap-2.5 transition-opacity hover:opacity-80">
        <template v-if="settings">
          <span
            class="flex h-8 w-8 flex-shrink-0 items-center justify-center overflow-hidden rounded-lg border border-[var(--clarity-border)] bg-[var(--clarity-surface)]"
          >
            <img :src="siteLogo || '/logo.svg'" alt="Logo" class="h-full w-full object-contain" />
          </span>
          <span class="truncate text-[15px] font-semibold tracking-tight text-gray-950 dark:text-white">
            {{ siteName }}
          </span>
        </template>
        <template v-else>
          <span class="h-8 w-8 flex-shrink-0 animate-pulse rounded-lg bg-gray-200 dark:bg-zinc-800" aria-hidden="true"></span>
          <span class="h-5 w-28 animate-pulse rounded bg-gray-200 dark:bg-zinc-800" aria-hidden="true"></span>
        </template>
      </RouterLink>

      <!-- Right: Utility links & Login / Dashboard pill -->
      <div class="flex shrink-0 items-center gap-2 sm:gap-3">
        <LocaleSwitcher />

        <RouterLink
          to="/connect"
          class="hidden items-center gap-1.5 rounded-full px-3 py-1.5 text-[13px] font-medium text-gray-600 transition-colors hover:bg-[var(--clarity-hover)] hover:text-gray-950 dark:text-zinc-300 dark:hover:text-white sm:inline-flex"
        >
          <Icon name="terminal" size="sm" />
          <span>{{ t('home.editorial.navAgentConfig') }}</span>
        </RouterLink>

        <RouterLink
          v-if="isAuthenticated"
          :to="backTarget"
          class="btn btn-primary btn-pill btn-sm px-4 py-1.5"
        >
          {{ t('modelPlaza.nav.backToDashboard') }}
        </RouterLink>
        <RouterLink
          v-else
          :to="{ path: '/login', query: { redirect: '/model-plaza' } }"
          class="btn btn-primary btn-pill btn-sm px-4 py-1.5"
        >
          {{ t('modelPlaza.nav.login') }}
        </RouterLink>
      </div>
    </div>
  </header>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { sanitizeUrl } from '@/utils/url'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()

const settings = computed(() => appStore.cachedPublicSettings)
const siteName = computed(() => settings.value?.site_name || 'Sub2API')
const siteLogo = computed(() =>
  sanitizeUrl(settings.value?.site_logo || '', { allowRelative: true, allowDataUrl: true })
)
const isAuthenticated = computed(() => authStore.isAuthenticated)
const backTarget = computed(() => (authStore.isAdmin ? '/admin/dashboard' : '/dashboard'))
</script>
