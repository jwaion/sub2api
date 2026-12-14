<template>
  <div class="min-h-screen bg-[var(--clarity-outer)]"
    :class="{ 'customer-layout': !isAdmin }">
    <!-- Sidebar -->
    <AppSidebar />

    <!-- Main Content Area (Inset Shell) -->
    <div
      class="app-content relative min-h-screen transition-all duration-300 lg:p-2.5 lg:pl-0"
      :class="[sidebarCollapsed ? 'lg:ml-[72px]' : 'lg:ml-56']"
    >
      <div class="clarity-canvas flex min-h-screen flex-col overflow-hidden bg-[var(--clarity-surface)] lg:min-h-[calc(100vh-1.25rem)] lg:rounded-[14px] lg:border lg:border-[var(--clarity-border)] lg:shadow-canvas">
        <!-- Header -->
        <AppHeader />

        <!-- Main Content -->
        <main class="flex-1 p-4 md:p-5 lg:p-6">
          <slot />
        </main>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/onboarding.css'
import '@/styles/customer-mobile.css'
import '@/styles/customer-workspace.css'
import { computed, onMounted } from 'vue'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'

const appStore = useAppStore()
const authStore = useAuthStore()
const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const isAdmin = computed(() => authStore.user?.role === 'admin')

const { replayTour } = useOnboardingTour({
  storageKey: isAdmin.value ? 'admin_guide' : 'user_guide',
  autoStart: true
})

const onboardingStore = useOnboardingStore()

onMounted(() => {
  onboardingStore.setReplayCallback(replayTour)
})

defineExpose({ replayTour })
</script>
