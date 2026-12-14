<template>
  <ul class="grid grid-cols-2 gap-3 sm:grid-cols-4" data-testid="connect-agent-grid">
    <li v-for="item in items" :key="item.id" class="min-w-0">
      <button type="button"
        :aria-pressed="modelValue === item.id"
        @click="emit('update:modelValue', item.id)"
        :data-testid="`connect-agent-card-${item.id}`"
        class="connect-agent-card group flex h-full w-full flex-col justify-between rounded-2xl border p-4 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
        :class="modelValue === item.id
          ? 'border-gray-950 bg-[var(--clarity-subtle)] text-gray-950 dark:border-white dark:bg-zinc-800/80 dark:text-white'
          : 'border-[var(--clarity-border)] bg-[var(--clarity-surface)] text-gray-900 dark:text-zinc-100'"
      >
        <div>
          <span class="mb-2.5 inline-flex h-8 w-8 items-center justify-center rounded-lg border border-[var(--clarity-border)] bg-[var(--clarity-surface)]">
            <HomeClientIcon :name="iconForClient(item.id)" size="sm" />
          </span>
          <h3 class="text-sm font-semibold">
            {{ item.name }}
          </h3>
          <p class="mt-1.5 text-xs leading-5 text-gray-500 dark:text-zinc-400">
            {{ item.summary }}
          </p>
        </div>
      </button>
    </li>
  </ul>
</template>

<script setup lang="ts">
// Adapted from kiss-kedaya/sub2api 7c17e8a01fcdd2cb2afcc2137269a91f6e57133d.
// Keep the real card structure and reduced-motion behavior, replacing Nuxt UI
// and nested agent routes with this fork's native controls and in-page selection.
import type { ConnectClient } from '@/data/connectHub'
import HomeClientIcon from '@/components/home/HomeClientIcon.vue'
defineProps<{ items: { id: ConnectClient; name: string; summary: string }[]; modelValue: ConnectClient }>()
const emit = defineEmits<{ (event: 'update:modelValue', client: ConnectClient): void }>()

function iconForClient(client: ConnectClient): string {
  if (client === 'claude') return 'claude-code'
  if (client === 'gemini') return 'gemini-cli'
  return client
}
</script>

<style scoped>
.connect-agent-card {
  transition:
    transform 160ms var(--ease-out, cubic-bezier(0.23, 1, 0.32, 1)),
    border-color 150ms ease,
    background-color 150ms ease;
}

.connect-agent-card:active {
  transform: scale(0.985);
}

@media (hover: hover) and (pointer: fine) {
  .connect-agent-card:hover {
    transform: translateY(-2px);
    border-color: var(--clarity-border-strong);
  }
}

@media (prefers-reduced-motion: reduce) {
  .connect-agent-card {
    transition: border-color 150ms ease, background-color 150ms ease;
  }
  .connect-agent-card:hover,
  .connect-agent-card:active {
    transform: none;
  }
}
</style>
