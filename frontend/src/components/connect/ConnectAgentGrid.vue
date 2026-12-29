<template>
  <ul class="grid grid-cols-2 gap-3 sm:grid-cols-3" data-testid="connect-agent-grid">
    <li
      v-for="(item, index) in items"
      :key="item.id"
      class="min-w-0"
      :class="index === 0 ? 'col-span-2 sm:col-span-1' : ''"
    >
      <button
        type="button"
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
          <h3 class="flex items-center gap-1.5 text-sm font-semibold">
            <span>{{ item.name }}</span>
            <span
              v-if="item.badge"
              class="rounded-full bg-primary-500/15 px-1.5 py-0.5 text-[10px] font-medium leading-none text-primary-700 dark:bg-primary-400/20 dark:text-primary-200"
            >
              {{ item.badge }}
            </span>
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
import type { ConnectClient } from '@/data/connectHub'
import HomeClientIcon from '@/components/home/HomeClientIcon.vue'

defineProps<{
  items: { id: ConnectClient; name: string; summary: string; badge?: string }[]
  modelValue: ConnectClient
}>()
const emit = defineEmits<{ (event: 'update:modelValue', client: ConnectClient): void }>()

function iconForClient(client: ConnectClient): string {
  if (client === 'claude') return 'claude-code'
  if (client === 'antigravity') return 'gemini-cli'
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
