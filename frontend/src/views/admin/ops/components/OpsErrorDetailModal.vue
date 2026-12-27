<template>
  <BaseDialog :show="show" :title="title" width="full" :close-on-click-outside="true" @close="close">
    <div v-if="loading" class="flex items-center justify-center py-16">
      <div class="flex flex-col items-center gap-3">
        <div class="h-8 w-8 animate-spin rounded-full border-b-2 border-primary-600"></div>
        <div class="text-sm font-medium text-gray-500 dark:text-gray-400">{{ t('admin.ops.errorDetail.loading') }}</div>
      </div>
    </div>

    <div v-else-if="!detail" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">
      {{ emptyText }}
    </div>

    <div v-else class="space-y-6 p-6">
      <div v-if="balanceSource" class="rounded-xl bg-amber-50 p-4 dark:bg-amber-900/10" data-testid="balance-source">
        <div class="font-semibold text-amber-900 dark:text-amber-200">{{ t(`admin.ops.balanceError.${balanceSource}`) }}</div>
        <p class="mt-1 text-sm text-amber-800 dark:text-amber-100">{{ t(`admin.ops.balanceError.${balanceSource}Hint`) }}</p>
      </div>
      <!-- Summary -->
      <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.requestId') }}</div>
          <div class="mt-1 break-all font-mono text-sm font-medium text-gray-900 dark:text-white">
            {{ requestId || '—' }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.time') }}</div>
          <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
            {{ formatDateTime(detail.created_at) }}
          </div>
        </div>

        <div
          v-if="!isUpstreamError(detail) || (errorType !== 'upstream' && (detail.user_email || detail.user_id != null))"
          class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900"
        >
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">
            {{ t('admin.ops.errorDetail.user') }}
          </div>
          <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
            {{ detail.user_email || (detail.user_id != null ? String(detail.user_id) : '—') }}
          </div>
        </div>

        <div v-if="isUpstreamError(detail)" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.account') }}</div>
          <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
            {{ detail.account_name || (detail.account_id != null ? String(detail.account_id) : '—') }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.platform') }}</div>
          <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
            {{ detail.platform || '—' }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.group') }}</div>
          <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
            {{ detail.group_name || (detail.group_id != null ? String(detail.group_id) : '—') }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.model') }}</div>
          <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
            <template v-if="hasModelMapping(detail)">
              <span class="font-mono">{{ detail.requested_model }}</span>
              <span class="mx-1 text-gray-400">→</span>
              <span class="font-mono text-primary-600 dark:text-primary-400">{{ detail.upstream_model }}</span>
            </template>
            <template v-else>
              {{ displayModel(detail) || '—' }}
            </template>
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.inboundEndpoint') }}</div>
          <div class="mt-1 break-all font-mono text-sm font-medium text-gray-900 dark:text-white">
            {{ detail.inbound_endpoint || '—' }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.upstreamEndpoint') }}</div>
          <div class="mt-1 break-all font-mono text-sm font-medium text-gray-900 dark:text-white">
            {{ detail.upstream_endpoint || '—' }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t(detail.type === 'transport_error' ? 'usage.errors.detail.clientHttpStatus' : 'admin.ops.errorDetail.status') }}</div>
          <div class="mt-1">
            <span :class="['inline-flex items-center rounded-lg px-2 py-1 text-xs font-black ring-1 ring-inset shadow-sm', statusClass]">
              {{ detail.status_code }}
            </span>
          </div>
          <p v-if="detail.type === 'transport_error' && detail.status_code >= 200 && detail.status_code < 300" class="mt-1 text-xs text-amber-700 dark:text-amber-300">
            {{ t('usage.errors.detail.streamFailedAfterHeaders') }}
          </p>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.upstreamStatus') }}</div>
          <div class="mt-1">
            <span :class="['inline-flex items-center rounded-lg px-2 py-1 text-xs font-black ring-1 ring-inset shadow-sm', upstreamStatusClass]">
              {{ detail.upstream_status_code ?? '—' }}
            </span>
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.requestType') }}</div>
          <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
            {{ formatRequestTypeLabel(detail.request_type) }}
          </div>
        </div>

        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.message') }}</div>
          <div class="mt-1 break-words text-sm font-medium text-gray-900 dark:text-white" :title="rootCauseMessage">
            {{ rootCauseMessage || '—' }}
          </div>
        </div>

        <div v-if="detail.api_key_prefix" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900">
          <div class="text-xs font-bold uppercase tracking-wider text-gray-400">{{ t('admin.ops.errorDetail.apiKeyPrefix') }}</div>
          <div class="mt-1 font-mono text-sm font-medium text-gray-900 dark:text-white">
            {{ detail.api_key_prefix }}
          </div>
        </div>

      </div>

      <div v-if="rootCauseMessage" class="rounded-xl bg-amber-50 p-6 dark:bg-amber-900/10">
        <h3 class="text-sm font-black uppercase tracking-wider text-amber-900 dark:text-amber-200">{{ t('admin.ops.errorDetail.rootCause') }}</h3>
        <div class="mt-3 break-words text-sm font-medium text-amber-900 dark:text-amber-100">{{ rootCauseMessage }}</div>
      </div>

      <section
        v-if="recoveryEvents.length"
        class="rounded-xl bg-gray-50 p-6 dark:bg-dark-900"
        data-testid="error-detail-sse-recovery"
      >
        <h3 class="text-sm font-black uppercase tracking-wider text-gray-900 dark:text-white">
          {{ t('admin.ops.errorDetail.sseRecovery.title') }}
        </h3>
        <div class="mt-3 divide-y divide-gray-200 dark:divide-dark-700">
          <div v-for="{ index, accountId, recovery, facts } in recoveryEvents" :key="index" class="py-3 first:pt-0 last:pb-0">
            <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm">
              <span class="rounded bg-gray-200 px-2 py-0.5 text-xs text-gray-800 dark:bg-dark-700 dark:text-gray-200">
                {{ recoveryLabel('kind', recovery.kind || 'encrypted') }}
              </span>
              <strong class="text-gray-900 dark:text-white">
                {{ recoveryLabel('decision', recovery.decision) }}
              </strong>
              <span v-if="recovery.outcome" class="font-medium text-gray-900 dark:text-white">
                {{ t('admin.ops.errorDetail.sseRecovery.outcomeLabel') }}
                <strong :class="{
                  'text-green-700 dark:text-green-300': recovery.outcome === 'recovered',
                  'text-red-700 dark:text-red-300': recovery.outcome === 'failed'
                }">{{ recoveryLabel('outcome', recovery.outcome) }}</strong>
              </span>
              <span v-if="recovery.reason" class="text-gray-600 dark:text-gray-300">
                {{ recoveryLabel('reason', recovery.reason) }}
              </span>
              <span v-if="accountId" class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.ops.errorDetail.account') }} #{{ accountId }}
              </span>
              <code v-if="isRecoveryEvent(recovery.event)" class="text-xs text-gray-500 dark:text-gray-400">
                {{ recovery.event }}
              </code>
            </div>
            <dl class="mt-3 grid grid-cols-1 gap-x-6 gap-y-2 text-xs sm:grid-cols-2 lg:grid-cols-3">
              <div v-for="key in facts" :key="key" class="flex min-w-0 justify-between gap-2">
                <dt class="text-gray-500 dark:text-gray-400">
                  {{ recovery.kind === 'admission' && key === 'next_turn_recorded'
                    ? t('admin.ops.errorDetail.sseRecovery.admissionReevaluation')
                    : t(`admin.ops.errorDetail.sseRecovery.${key}`) }}
                </dt>
                <dd class="min-w-0 max-w-[60%] break-words text-right font-medium text-gray-900 dark:text-white">{{ recoveryValue(key, recovery[key]) }}</dd>
              </div>
            </dl>
          </div>
        </div>
      </section>

      <!-- 身份上报请求头：账号请求头覆写变量实际发给上游的值 -->
      <div
        v-if="reportedHeaderGroups.length"
        class="rounded-xl bg-gray-50 p-6 dark:bg-dark-900"
        data-testid="error-detail-reported-headers"
      >
        <h3 class="text-sm font-black uppercase tracking-wider text-gray-900 dark:text-white">{{ t('admin.ops.errorDetail.reportedHeaders.title') }}</h3>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.ops.errorDetail.reportedHeaders.hint') }}</p>
        <div class="mt-4 space-y-3">
          <div
            v-for="group in reportedHeaderGroups"
            :key="group.key"
            class="overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800"
          >
            <div
              v-if="group.accountName || group.accountId != null"
              class="flex items-center gap-2 border-b border-gray-100 px-4 py-2 text-xs dark:border-dark-700"
            >
              <span class="text-gray-400">{{ t('admin.ops.errorDetail.account') }}</span>
              <span class="font-medium text-gray-900 dark:text-white">{{ group.accountName || '—' }}</span>
              <span v-if="group.accountId != null" class="font-mono text-gray-400">#{{ group.accountId }}</span>
            </div>
            <div class="divide-y divide-gray-100 dark:divide-dark-700">
              <div
                v-for="header in group.headers"
                :key="header.name"
                class="flex items-center gap-3 px-4 py-2"
              >
                <span class="w-2/5 min-w-0 flex-shrink-0 break-all font-mono text-xs text-gray-500 dark:text-gray-400 sm:w-1/3">{{ header.name }}</span>
                <span class="min-w-0 flex-1 break-all font-mono text-sm font-medium text-gray-900 dark:text-white">{{ header.value }}</span>
                <button
                  type="button"
                  class="flex-shrink-0 rounded-md px-2 py-1 text-[10px] font-bold text-primary-700 transition-colors hover:bg-primary-50 dark:text-primary-200 dark:hover:bg-dark-700"
                  @click="copyReportedHeader(header.name, header.value)"
                >
                  {{ t('admin.ops.errorDetail.reportedHeaders.copy') }}
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      <div class="rounded-xl bg-gray-50 p-6 dark:bg-dark-900">
        <h3 class="text-sm font-black uppercase tracking-wider text-gray-900 dark:text-white">{{ t('admin.ops.errorDetail.diagnosticPayloads') }}</h3>
        <div v-if="!diagnosticPayloadSections.length" class="mt-4 text-sm text-gray-500 dark:text-gray-400">{{ t('common.noData') }}</div>
        <div v-else class="mt-4 space-y-4">
          <div v-for="section in diagnosticPayloadSections" :key="section.key">
            <div class="mb-2 text-xs font-bold uppercase tracking-wider text-gray-500 dark:text-gray-400">{{ diagnosticPayloadLabel(section.key) }}</div>
            <pre class="max-h-[520px] overflow-auto rounded-xl border border-gray-200 bg-white p-4 text-xs text-gray-800 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-100"><code>{{ prettyJSON(section.value) }}</code></pre>
          </div>
        </div>
      </div>

      <!-- Upstream errors list (only for request errors) -->
      <div v-if="showUpstreamList" class="rounded-xl bg-gray-50 p-6 dark:bg-dark-900">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h3 class="text-sm font-black uppercase tracking-wider text-gray-900 dark:text-white">{{ t('admin.ops.errorDetails.upstreamErrors') }}</h3>
          <div class="text-xs text-gray-500 dark:text-gray-400" v-if="correlatedUpstreamLoading">{{ t('common.loading') }}</div>
        </div>

        <div v-if="!correlatedUpstreamLoading && !correlatedUpstreamErrors.length" class="mt-3 text-sm text-gray-500 dark:text-gray-400">
          {{ t('common.noData') }}
        </div>

        <div v-else class="mt-4 space-y-3">
          <div
            v-for="(ev, idx) in correlatedUpstreamErrors"
            :key="ev.id"
            class="rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="text-xs font-black text-gray-900 dark:text-white">
                #{{ idx + 1 }}
                <span v-if="ev.type" class="ml-2 rounded-md bg-gray-100 px-2 py-0.5 font-mono text-[10px] font-bold text-gray-700 dark:bg-dark-700 dark:text-gray-200">{{ ev.type }}</span>
              </div>
              <div class="flex items-center gap-2">
                <div class="font-mono text-xs text-gray-500 dark:text-gray-400">
                  {{ ev.status_code ?? '—' }}
                </div>
                <button
                  type="button"
                  class="inline-flex items-center gap-1.5 rounded-md px-1.5 py-1 text-[10px] font-bold text-primary-700 hover:bg-primary-50 disabled:cursor-not-allowed disabled:opacity-60 dark:text-primary-200 dark:hover:bg-dark-700"
                  :disabled="!getUpstreamResponsePreview(ev)"
                  :title="getUpstreamResponsePreview(ev) ? '' : t('common.noData')"
                  @click="toggleUpstreamDetail(ev.id)"
                >
                  <Icon
                    :name="expandedUpstreamDetailIds.has(ev.id) ? 'chevronDown' : 'chevronRight'"
                    size="xs"
                    :stroke-width="2"
                  />
                  <span>
                    {{
                      expandedUpstreamDetailIds.has(ev.id)
                        ? t('admin.ops.errorDetail.responsePreview.collapse')
                        : t('admin.ops.errorDetail.responsePreview.expand')
                    }}
                  </span>
                </button>
              </div>
            </div>

            <div class="mt-3 grid grid-cols-1 gap-2 text-xs text-gray-600 dark:text-gray-300 sm:grid-cols-2">
              <div>
                <span class="text-gray-400">{{ t('admin.ops.errorDetail.upstreamEvent.status') }}:</span>
                <span class="ml-1 font-mono">{{ ev.status_code ?? '—' }}</span>
              </div>
              <div>
                <span class="text-gray-400">{{ t('admin.ops.errorDetail.upstreamEvent.requestId') }}:</span>
                <span class="ml-1 font-mono">{{ ev.request_id || ev.client_request_id || '—' }}</span>
              </div>
            </div>

            <div v-if="ev.message" class="mt-3 break-words text-sm font-medium text-gray-900 dark:text-white">{{ ev.message }}</div>

            <pre
              v-if="expandedUpstreamDetailIds.has(ev.id)"
              class="mt-3 max-h-[240px] overflow-auto rounded-xl border border-gray-200 bg-gray-50 p-3 text-xs text-gray-800 dark:border-dark-700 dark:bg-dark-900 dark:text-gray-100"
            ><code>{{ prettyJSON(getUpstreamResponsePreview(ev)) }}</code></pre>
          </div>
        </div>
      </div>
    </div>
    <template v-if="backToList" #footer>
      <button
        type="button"
        class="btn btn-secondary"
        data-testid="error-detail-back-to-list"
        @click="goBack"
      >
        {{ t('admin.ops.errorDetail.backToList') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { balanceErrorSource } from '../utils/balanceError'
import { computed, ref, watch, inject } from 'vue'
import { observerUsageAPI } from '@/api/observerUsage'
import { observerUsageContext } from '@/components/admin/usage/observerUsageContext'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores'
import { opsAPI, type OpsErrorDetail, type OpsSSERecoveryDiagnostic } from '@/api/admin/ops'
import { formatDateTime } from '@/utils/format'
import { useClipboard } from '@/composables/useClipboard'
import { extractReportedHeaderGroups, parseUpstreamEvents, resolveUpstreamPayload } from '../utils/errorDetailResponse'

interface Props {
  show: boolean
  errorId: number | null
  errorType?: 'request' | 'upstream'
  backToList?: boolean
}

interface Emits {
  (e: 'update:show', value: boolean): void
  (e: 'back'): void
}

const observerMode = inject(observerUsageContext, false)

const props = defineProps<Props>()
const emit = defineEmits<Emits>()

const { t, te } = useI18n()
const appStore = useAppStore()

const loading = ref(false)
const detail = ref<OpsErrorDetail | null>(null)

const showUpstreamList = computed(() => !observerMode && props.errorType === 'request')

const balanceSource = computed(() => balanceErrorSource(detail.value))

const requestId = computed(() => detail.value?.request_id || detail.value?.client_request_id || '')

type DiagnosticPayloadKey = 'client' | 'upstream_message' | 'upstream_detail' | 'upstream_events'

const rootCauseMessage = computed(() => {
  const current = detail.value
  if (!current) return ''
  for (const candidate of [current.upstream_error_message, current.upstream_error_detail, current.message, current.error_body]) {
    const value = meaningfulPayload(candidate)
    if (value) return value
  }
  return ''
})

const diagnosticPayloadSections = computed(() => {
  const current = detail.value
  if (!current) return []
  const candidates: Array<{ key: DiagnosticPayloadKey; value: string }> = [
    { key: 'client', value: meaningfulPayload(current.error_body) },
    { key: 'upstream_message', value: meaningfulPayload(current.upstream_error_message) },
    { key: 'upstream_detail', value: meaningfulPayload(current.upstream_error_detail) },
    { key: 'upstream_events', value: meaningfulPayload(current.upstream_errors) }
  ]
  return candidates.filter((section, index, all) => {
    return section.value && all.findIndex(candidate => candidate.value === section.value) === index
  })
})

const { copyToClipboard } = useClipboard()

const upstreamEvents = computed(() => parseUpstreamEvents(detail.value?.upstream_errors))
const reportedHeaderGroups = computed(() => extractReportedHeaderGroups(upstreamEvents.value))
const streamFacts = ['first_event', 'commit_event', 'commit_reason', 'headers_committed', 'heartbeat_count', 'output_bytes', 'attempts'] as const
const commonFacts = ['heartbeat_only', 'output_started', 'execution_risk', 'has_usage', 'retry_scheduled'] as const
const historyFacts = ['locator', 'record_reason'] as const
const recoveryEvents = computed(() => upstreamEvents.value.flatMap((event, index) => {
  const recovery = event.sse_recovery
  if (!recovery || typeof recovery.decision !== 'string' || !recovery.decision) return []
  const accountId = typeof event.account_id === 'number' && event.account_id > 0 ? event.account_id : null
  const facts: (keyof OpsSSERecoveryDiagnostic)[] = [...streamFacts.filter(key => recovery[key] != null), ...commonFacts]
  if (recovery.kind === 'admission') {
    if (recovery.next_turn_recorded != null) facts.push('next_turn_recorded')
  } else {
    facts.push(...historyFacts.filter(key => recovery[key] != null), 'next_turn_recorded', 'filtered_items')
  }
  return [{ index, accountId, recovery, facts }]
}))

const recoveryEnums = {
  kind: 'kind', decision: 'decision', reason: 'reason', outcome: 'outcome',
  commit_reason: 'commitReason', locator: 'locatorReason', record_reason: 'recordReason'
} as const
type RecoveryLabelGroup = (typeof recoveryEnums)[keyof typeof recoveryEnums]

function isRecoveryEvent(value: unknown) {
  return value === 'error' || value === 'response.failed' || value === 'http'
}

function recoveryLabelKey(group: RecoveryLabelGroup, value: unknown) {
  if (typeof value !== 'string' || !/^[a-z_]+$/.test(value)) return ''
  const key = `admin.ops.errorDetail.sseRecovery.${group}.${value}`
  return te(key) ? key : ''
}

function recoveryLabel(group: RecoveryLabelGroup, value: unknown) {
  return t(recoveryLabelKey(group, value) || 'admin.ops.errorDetail.sseRecovery.reason.unknown')
}

// Event names are protocol literals, so unlike translated enums they need
// their own exact allowlist. Never render an arbitrary upstream event name.
const streamEventNames = new Set([
  'ping', 'heartbeat', 'pong', 'keepalive', 'comment', 'error', 'unknown',
  'response.created', 'response.queued', 'response.in_progress', 'response.metadata', 'response.metadata.delta',
  'response.failed', 'response.incomplete', 'response.completed', 'response.done', 'response.cancelled', 'response.canceled',
  'response.output_item.added', 'response.output_item.done', 'response.content_part.added', 'response.content_part.done',
  'response.output_text.delta', 'response.output_text.done', 'response.output_text.annotation.added',
  'response.refusal.delta', 'response.refusal.done', 'response.reasoning.delta', 'response.reasoning.done',
  'response.reasoning_text.delta', 'response.reasoning_text.done', 'response.reasoning_summary_part.added',
  'response.reasoning_summary_part.done', 'response.reasoning_summary_text.delta', 'response.reasoning_summary_text.done',
  'response.function_call_arguments.delta', 'response.function_call_arguments.done',
  'response.custom_tool_call_input.delta', 'response.custom_tool_call_input.done',
  'response.web_search_call.in_progress', 'response.web_search_call.searching', 'response.web_search_call.completed',
  'response.file_search_call.in_progress', 'response.file_search_call.searching', 'response.file_search_call.completed',
  'response.code_interpreter_call.in_progress', 'response.code_interpreter_call.interpreting', 'response.code_interpreter_call.completed',
  'response.code_interpreter_call_code.delta', 'response.code_interpreter_call_code.done',
  'response.image_generation_call.in_progress', 'response.image_generation_call.generating',
  'response.image_generation_call.partial_image', 'response.image_generation_call.completed',
  'response.audio.delta', 'response.audio.done', 'response.output_audio.delta', 'response.output_audio.done',
  'response.audio_transcript.delta', 'response.audio_transcript.done'
])

const recoveryCounts = new Set(['heartbeat_count', 'output_bytes', 'attempts', 'filtered_items'])
const recoveryFlags = new Set<string>([...commonFacts, 'headers_committed', 'next_turn_recorded'])

function isSafeRecoveryField(key: string, value: unknown) {
  if (Object.prototype.hasOwnProperty.call(recoveryEnums, key)) {
    return !!recoveryLabelKey(recoveryEnums[key as keyof typeof recoveryEnums], value)
  }
  if (key === 'event') return isRecoveryEvent(value)
  if (key === 'first_event' || key === 'commit_event') return typeof value === 'string' && streamEventNames.has(value)
  if (recoveryCounts.has(key)) return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
  return recoveryFlags.has(key) && typeof value === 'boolean'
}

function recoveryValue(key: string, value: unknown) {
  if (key === 'commit_reason' || key === 'locator' || key === 'record_reason') return recoveryLabel(recoveryEnums[key], value)
  if (key === 'first_event' || key === 'commit_event') {
    return value !== 'unknown' && isSafeRecoveryField(key, value) ? String(value) : t('admin.ops.errorDetail.sseRecovery.reason.unknown')
  }
  if (!isSafeRecoveryField(key, value)) return '—'
  return typeof value === 'boolean' ? t(value ? 'common.yes' : 'common.no') : String(value)
}

function copyReportedHeader(name: string, value: string) {
  void copyToClipboard(`${name}: ${value}`, t('admin.ops.errorDetail.reportedHeaders.copied'))
}

function meaningfulPayload(candidate: unknown): string {
  const value = String(candidate || '').trim()
  if (!value || value === '[]' || value === '{}' || value.toLowerCase() === 'null') return ''
  return value
}

function diagnosticPayloadLabel(key: DiagnosticPayloadKey): string {
  return t(`admin.ops.errorDetail.payloads.${key}`)
}

const title = computed(() => {
  if (!props.errorId) return t('admin.ops.errorDetail.title')
  return t('admin.ops.errorDetail.titleWithId', { id: String(props.errorId) })
})

const emptyText = computed(() => t('admin.ops.errorDetail.noErrorSelected'))

function isUpstreamError(d: OpsErrorDetail | null): boolean {
  if (!d) return false
  const phase = String(d.phase || '').toLowerCase()
  const owner = String(d.error_owner || '').toLowerCase()
  return balanceErrorSource(d) === 'upstream' || (phase === 'upstream' && owner === 'provider')
}

function formatRequestTypeLabel(type: number | null | undefined): string {
  switch (type) {
    case 1: return t('admin.ops.errorDetail.requestTypeSync')
    case 2: return t('admin.ops.errorDetail.requestTypeStream')
    case 3: return t('admin.ops.errorDetail.requestTypeWs')
    default: return t('admin.ops.errorDetail.requestTypeUnknown')
  }
}

function hasModelMapping(d: OpsErrorDetail | null): boolean {
  if (!d) return false
  const requested = String(d.requested_model || '').trim()
  const upstream = String(d.upstream_model || '').trim()
  return !!requested && !!upstream && requested !== upstream
}

function displayModel(d: OpsErrorDetail | null): string {
  if (!d) return ''
  const upstream = String(d.upstream_model || '').trim()
  if (upstream) return upstream
  const requested = String(d.requested_model || '').trim()
  if (requested) return requested
  return String(d.model || '').trim()
}

const correlatedUpstream = ref<OpsErrorDetail[]>([])
const correlatedUpstreamLoading = ref(false)

const correlatedUpstreamErrors = computed<OpsErrorDetail[]>(() => correlatedUpstream.value)

const expandedUpstreamDetailIds = ref(new Set<number>())

function getUpstreamResponsePreview(ev: OpsErrorDetail): string {
  const upstreamPayload = resolveUpstreamPayload(ev)
  if (upstreamPayload) return upstreamPayload
  return String(ev.error_body || '').trim()
}

function toggleUpstreamDetail(id: number) {
  const next = new Set(expandedUpstreamDetailIds.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expandedUpstreamDetailIds.value = next
}

async function fetchCorrelatedUpstreamErrors(requestErrorId: number) {
  if (observerMode) return
  correlatedUpstreamLoading.value = true
  try {
    const res = await opsAPI.listRequestErrorUpstreamErrors(
      requestErrorId,
      { page: 1, page_size: 100, view: 'all' },
      { include_detail: true }
    )
    correlatedUpstream.value = res.items || []
  } catch (err) {
    console.error('[OpsErrorDetailModal] Failed to load correlated upstream errors', err)
    correlatedUpstream.value = []
  } finally {
    correlatedUpstreamLoading.value = false
  }
}

function close() {
  emit('update:show', false)
}

function goBack() {
  emit('update:show', false)
  emit('back')
}

function prettyJSON(raw?: string): string {
  if (!raw) return 'N/A'
  try {
    const parsed = JSON.parse(raw)
    // The payload preview must not re-expose fields suppressed by the panel.
    if (Array.isArray(parsed)) {
      for (const event of parsed) {
        const diagnostic = event?.sse_recovery
        if (diagnostic == null) continue
        event.sse_recovery = typeof diagnostic === 'object'
          ? Object.fromEntries(Object.entries(diagnostic).filter(([key, value]) => isSafeRecoveryField(key, value)))
          : undefined
      }
    }
    return JSON.stringify(parsed, null, 2)
  } catch {
    return raw
  }
}

async function fetchDetail(id: number) {
  loading.value = true
  try {
    const kind = props.errorType || (detail.value?.phase === 'upstream' ? 'upstream' : 'request')
    const d = observerMode ? await observerUsageAPI.getErrorDetail(id) : kind === 'upstream' ? await opsAPI.getUpstreamErrorDetail(id) : await opsAPI.getRequestErrorDetail(id)
    detail.value = d
  } catch (err: any) {
    detail.value = null
    appStore.showError(err?.message || t('admin.ops.failedToLoadErrorDetail'))
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.show, props.errorId] as const,
  ([show, id]) => {
    if (!show) {
      detail.value = null
      return
    }
    if (typeof id === 'number' && id > 0) {
      expandedUpstreamDetailIds.value = new Set()
      fetchDetail(id)
      if (!observerMode && props.errorType === 'request') {
        fetchCorrelatedUpstreamErrors(id)
      } else {
        correlatedUpstream.value = []
      }
    }
  },
  { immediate: true }
)

function statusBadgeClass(code: number): string {
  if (code >= 500) return 'bg-red-50 text-red-700 ring-red-600/20 dark:bg-red-900/30 dark:text-red-400 dark:ring-red-500/30'
  if (code === 429) return 'bg-purple-50 text-purple-700 ring-purple-600/20 dark:bg-purple-900/30 dark:text-purple-400 dark:ring-purple-500/30'
  if (code >= 400) return 'bg-amber-50 text-amber-700 ring-amber-600/20 dark:bg-amber-900/30 dark:text-amber-400 dark:ring-amber-500/30'
  return 'bg-gray-50 text-gray-700 ring-gray-600/20 dark:bg-gray-900/30 dark:text-gray-400 dark:ring-gray-500/30'
}

const statusClass = computed(() => statusBadgeClass(detail.value?.status_code ?? 0))

const upstreamStatusClass = computed(() => statusBadgeClass(detail.value?.upstream_status_code ?? 0))

</script>
