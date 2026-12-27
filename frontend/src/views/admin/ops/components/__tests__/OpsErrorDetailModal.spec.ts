import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import OpsErrorDetailModal from '../OpsErrorDetailModal.vue'
import { observerUsageContext } from '@/components/admin/usage/observerUsageContext'

const mocks = vi.hoisted(() => ({
  copyToClipboard: vi.fn(),
  getRequestErrorDetail: vi.fn(),
  own: vi.fn(),
  listRequestErrorUpstreamErrors: vi.fn()
}))

vi.mock('@/api/observerUsage', () => ({ observerUsageAPI: { getErrorDetail: mocks.own } }))
vi.mock('@/api/admin/ops', () => ({
  opsAPI: {
    getRequestErrorDetail: mocks.getRequestErrorDetail,
    getUpstreamErrorDetail: vi.fn(),
    listRequestErrorUpstreamErrors: mocks.listRequestErrorUpstreamErrors
  }
}))

vi.mock('@/stores', () => ({
  useAppStore: () => ({ showError: vi.fn() })
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: mocks.copyToClipboard })
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  const zh = (await import('@/i18n/locales/zh/admin/ops')).default.ops.errorDetail.sseRecovery
  const en = (await import('@/i18n/locales/en/admin/ops')).default.ops.errorDetail.sseRecovery
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
      te: (key: string) => {
        const [, group, value] = key.match(/^admin\.ops\.errorDetail\.sseRecovery\.(\w+)\.(\w+)$/) ?? []
        return [zh, en].every(locale => {
          const labels = locale[group as keyof typeof locale]
          return typeof labels === 'object' && Object.prototype.hasOwnProperty.call(labels, value)
        })
      }
    })
  }
})

describe('OpsErrorDetailModal', () => {
  beforeEach(() => {
    mocks.getRequestErrorDetail.mockReset()
    mocks.listRequestErrorUpstreamErrors.mockReset()
    mocks.listRequestErrorUpstreamErrors.mockResolvedValue({ items: [] })
  })

  it('prioritizes upstream root cause and deduplicates diagnostic payloads', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 1,
      created_at: '2026-08-19T00:00:00Z',
      phase: 'request',
      type: 'upstream_error',
      error_owner: 'provider',
      error_source: 'gateway',
      severity: 'P1',
      status_code: 502,
      upstream_status_code: 429,
      platform: 'openai',
      model: 'gpt-5.6',
      resolved: false,
      request_id: 'rid-1',
      message: 'All available accounts exhausted',
      error_body: '{"error":"same"}',
      upstream_error_message: 'provider rate limit exhausted',
      upstream_error_detail: '{"error":"same"}',
      upstream_errors: '[]',
      account_name: 'account',
      group_name: 'group',
      is_business_limited: false
    })

    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 1, errorType: 'request' },
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /></div>' },
          Icon: true
        }
      }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('provider rate limit exhausted')
    expect(wrapper.text()).toContain('admin.ops.errorDetail.upstreamStatus')
    expect(wrapper.text()).toContain('429')
    expect(wrapper.findAll('pre')).toHaveLength(2)
    expect(wrapper.text()).not.toContain('admin.ops.errorDetail.payloads.upstream_detail')
    expect(wrapper.find('[data-testid="error-detail-reported-headers"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="error-detail-sse-recovery"]').exists()).toBe(false)
  })

  it('shows each SSE decision separately from scheduling and next-turn recording', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 9,
      status_code: 400,
      phase: 'request',
      upstream_errors: JSON.stringify([
        null,
        { kind: 'http_error' },
        { account_id: 12, sse_recovery: {
          decision: 'retry_precise', reason: 'matched_item', event: 'response.failed',
          heartbeat_only: true, output_started: false, has_usage: false,
          execution_risk: false, retry_scheduled: true, next_turn_recorded: true, filtered_items: 1
        } },
        { account_id: 12, sse_recovery: {
          decision: 'skipped', reason: 'output_started', event: 'error',
          output_started: true, has_usage: true, retry_scheduled: false, next_turn_recorded: true
        } },
        { sse_recovery: { decision: 'not_recognized', reason: 'private-value', event: 'private-event' } }
      ])
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 9, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const panel = wrapper.get('[data-testid="error-detail-sse-recovery"]')
    expect(panel.text()).toContain('response.failed')
    expect(panel.text()).toContain('admin.ops.errorDetail.sseRecovery.decision.retry_precise')
    expect(panel.text()).toContain('admin.ops.errorDetail.sseRecovery.reason.output_started')
    expect(panel.text()).toContain('admin.ops.errorDetail.sseRecovery.kind.encrypted')
    expect(panel.text()).not.toContain('sseRecovery.outcomeLabel')
    expect(panel.text()).not.toContain('sseRecovery.attempts')
    expect(panel.text()).not.toContain('sseRecovery.commit_event')
    expect(panel.text()).not.toContain('sseRecovery.admissionReevaluation')
    expect(panel.text()).not.toContain('decision.recovered')
    expect(panel.text()).not.toContain('private-')
    expect(panel.text()).toContain('admin.ops.errorDetail.sseRecovery.reason.unknown')
    const rows = panel.findAll('dl')
    expect(rows).toHaveLength(3)
    expect(rows[0].findAll('dd').map(cell => cell.text())).toEqual([
      'common.yes', 'common.no', 'common.no', 'common.no', 'common.yes', 'common.yes', '1'
    ])
    expect(rows[1].findAll('dd').map(cell => cell.text())).toEqual([
      '—', 'common.yes', '—', 'common.yes', 'common.no', 'common.yes', '—'
    ])
    wrapper.unmount()
  })

  it('distinguishes retry scheduling from the final outcome and counts upstream sends including the first', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 10,
      status_code: 200,
      upstream_errors: JSON.stringify([
        { account_id: 12, sse_recovery: {
          kind: 'admission', decision: 'failover_admission', reason: 'admission_unavailable',
          event: 'error', first_event: 'comment', commit_reason: 'heartbeat', headers_committed: true,
          heartbeat_count: 3, output_bytes: 0, attempts: 2, heartbeat_only: true, output_started: false,
          execution_risk: false, has_usage: false, retry_scheduled: true, outcome: 'failed',
          next_turn_recorded: false, filtered_items: 0
        } },
        { account_id: 13, sse_recovery: {
          kind: 'encrypted', decision: 'retry_redacted', reason: 'redacted_rejection',
          event: 'response.failed', first_event: 'response.created', commit_reason: 'metadata',
          headers_committed: false, heartbeat_count: 0, output_bytes: 0, attempts: 2,
          retry_scheduled: true, outcome: 'recovered', locator: 'redacted_single',
          record_reason: 'suspect_recorded', next_turn_recorded: true, filtered_items: 1
        } }
      ])
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 10, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const panel = wrapper.get('[data-testid="error-detail-sse-recovery"]')
    const rows = panel.findAll('dl')
    expect(rows).toHaveLength(2)
    expect(panel.text()).toContain('sseRecovery.kind.admission')
    expect(panel.text()).toContain('sseRecovery.decision.failover_admission')
    expect(panel.text()).toContain('sseRecovery.reason.admission_unavailable')
    expect(panel.text()).toContain('sseRecovery.outcome.failed')
    expect(rows[0].findAll('dd').map(cell => cell.text())).toEqual([
      'comment', 'admin.ops.errorDetail.sseRecovery.commitReason.heartbeat', 'common.yes', '3', '0', '2',
      'common.yes', 'common.no', 'common.no', 'common.no', 'common.yes', 'common.no'
    ])
    expect(rows[0].text()).toContain('sseRecovery.admissionReevaluation')
    expect(rows[0].text()).not.toContain('sseRecovery.next_turn_recorded')
    expect(panel.text()).toContain('sseRecovery.decision.retry_redacted')
    expect(panel.text()).toContain('sseRecovery.outcome.recovered')
    expect(rows[1].text()).toContain('response.created')
    expect(rows[1].text()).toContain('sseRecovery.commitReason.metadata')
    expect(rows[1].text()).toContain('sseRecovery.locatorReason.redacted_single')
    expect(rows[1].text()).toContain('sseRecovery.recordReason.suspect_recorded')
    expect(rows[1].text()).toContain('sseRecovery.next_turn_recorded')
    expect(rows[1].text()).not.toContain('sseRecovery.admissionReevaluation')
    wrapper.unmount()
  })

  it('distinguishes the first SSE event, first output event, and next-turn account reevaluation', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 12,
      status_code: 200,
      upstream_errors: JSON.stringify([{ sse_recovery: {
        kind: 'admission', decision: 'skipped', reason: 'output_started', event: 'error',
        first_event: 'response.created', commit_event: 'response.output_text.delta', commit_reason: 'text',
        output_started: true, retry_scheduled: false, next_turn_recorded: true, record_reason: 'recorded'
      } }])
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 12, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const panel = wrapper.get('[data-testid="error-detail-sse-recovery"]')
    const facts = Object.fromEntries(panel.findAll('dl > div').map(row => [
      row.get('dt').text(), row.get('dd').text()
    ]))
    expect(facts).toMatchObject({
      'admin.ops.errorDetail.sseRecovery.first_event': 'response.created',
      'admin.ops.errorDetail.sseRecovery.commit_event': 'response.output_text.delta',
      'admin.ops.errorDetail.sseRecovery.retry_scheduled': 'common.no',
      'admin.ops.errorDetail.sseRecovery.admissionReevaluation': 'common.yes'
    })
    expect(panel.text()).not.toContain('sseRecovery.next_turn_recorded')
    expect(panel.text()).not.toContain('sseRecovery.recordReason.recorded')
    expect(wrapper.get('pre').text()).toContain('"commit_event": "response.output_text.delta"')
    wrapper.unmount()
  })

  it('only shows recognized SSE event names and safe enum labels, even for older untrusted records', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 11,
      status_code: 400,
      upstream_errors: JSON.stringify([{ sse_recovery: {
        kind: 'private_kind', decision: 'filtered_suspect', reason: 'suspect_history',
        first_event: 'response.private_data.delta', commit_event: 'response.output_text.delta.private_id',
        event: 'private_event', commit_reason: 'private_commit',
        locator: 'rs_private', record_reason: 'private_record', outcome: 'private_outcome',
        heartbeat_count: -1, output_bytes: 'private_bytes', attempts: 'private_attempts', filtered_items: 2,
        message: 'private_rejection', item_id: 'private_id'
      } }])
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 11, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const panel = wrapper.get('[data-testid="error-detail-sse-recovery"]')
    expect(panel.text()).toContain('sseRecovery.decision.filtered_suspect')
    expect(panel.text()).toContain('sseRecovery.reason.suspect_history')
    expect(panel.text()).toContain('sseRecovery.reason.unknown')
    expect(wrapper.text()).not.toContain('private')
    expect(wrapper.get('pre').text()).toContain('"filtered_items": 2')
    expect(panel.text()).not.toContain('-1')
    wrapper.unmount()
  })

  it('shows the identity headers that were reported upstream and copies them', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 2,
      created_at: '2026-11-24T00:00:00Z',
      phase: 'upstream',
      error_owner: 'provider',
      status_code: 502,
      platform: 'openai',
      request_id: 'rid-2',
      upstream_errors: JSON.stringify([
        {
          account_id: 5,
          account_name: 'relay-a',
          upstream_status_code: 400,
          reported_headers: { 'x-gateway-user-id': '7' }
        }
      ])
    })

    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 2, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()

    const section = wrapper.get('[data-testid="error-detail-reported-headers"]')
    expect(section.text()).toContain('relay-a')
    expect(section.text()).toContain('x-gateway-user-id')
    await section.get('button').trigger('click')
    expect(mocks.copyToClipboard).toHaveBeenCalledWith(
      'x-gateway-user-id: 7',
      'admin.ops.errorDetail.reportedHeaders.copied'
    )
  })

  it('shows the requester alongside the account for a provider 400 in request details', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 2,
      created_at: '2026-11-20T00:00:00Z',
      phase: 'upstream',
      type: 'upstream_error',
      error_owner: 'provider',
      status_code: 400,
      upstream_status_code: 400,
      platform: 'openai',
      account_name: 'test-provider-account',
      user_id: 42,
      user_email: 'requester@example.test'
    })

    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 2, errorType: 'request' },
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /></div>' },
          Icon: true
        }
      }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('test-provider-account')
    expect(wrapper.text()).toContain('requester@example.test')
  })
})

it('loads only the owned observer error and never requests correlated admin details', async () => {
  vi.clearAllMocks()
  mocks.own.mockResolvedValue({ id: 42, status_code: 502, message: 'own error' })
  const wrapper = shallowMount(OpsErrorDetailModal, {
    props: { show: true, errorId: 42, errorType: 'request' },
    global: { provide: { [observerUsageContext as symbol]: true } },
  })
  await flushPromises()
  expect(mocks.own).toHaveBeenCalledWith(42)
  expect(mocks.getRequestErrorDetail).not.toHaveBeenCalled()
  expect(mocks.listRequestErrorUpstreamErrors).not.toHaveBeenCalled()
  wrapper.unmount()
})

it.each(['user', 'upstream'])('explains %s balance failures and preserves diagnostics', async source => {
  vi.clearAllMocks()
  mocks.listRequestErrorUpstreamErrors.mockResolvedValue({ items: [] })
  mocks.getRequestErrorDetail.mockResolvedValue({
    id: 1, status_code: 403, phase: 'request',
    error_owner: source === 'user' ? 'client' : 'provider',
    error_source: source === 'user' ? 'client_request' : 'upstream_http',
    user_id: 7, account_id: source === 'upstream' ? 9 : null,
    message: 'insufficient balance', error_body: '{"error":{"message":"insufficient balance"}}',
  })
  const wrapper = shallowMount(OpsErrorDetailModal, {
    props: { show: true, errorId: 1, errorType: 'request' },
    global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } },
  })
  await flushPromises()
  expect(wrapper.get('[data-testid="balance-source"]').text()).toContain(`admin.ops.balanceError.${source}Hint`)
  expect(wrapper.find('pre').text()).toContain('insufficient balance')
  wrapper.unmount()
})

it('labels HTTP 200 as wire status when the stream failed', async () => {
  vi.clearAllMocks()
  mocks.listRequestErrorUpstreamErrors.mockResolvedValue({ items: [] })
  mocks.getRequestErrorDetail.mockResolvedValue({
    id: 1, status_code: 200, phase: 'network', type: 'transport_error',
    message: 'Upstream connection reset', upstream_status_code: null,
  })
  const wrapper = shallowMount(OpsErrorDetailModal, {
    props: { show: true, errorId: 1, errorType: 'request' },
    global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } },
  })
  await flushPromises()
  expect(wrapper.text()).toContain('usage.errors.detail.clientHttpStatus')
  expect(wrapper.text()).toContain('usage.errors.detail.streamFailedAfterHeaders')
  expect(wrapper.text()).toContain('200')
  wrapper.unmount()
})

it('shows value-free encrypted-history control diagnostics from the error body', async () => {
  vi.clearAllMocks()
  mocks.listRequestErrorUpstreamErrors.mockResolvedValue({ items: [] })
  mocks.getRequestErrorDetail.mockResolvedValue({
    id: 1, status_code: 409, phase: 'request', type: 'invalid_request_error',
    message: 'Encrypted history recovery refused',
    error_body: JSON.stringify({ error: { code: 'encrypted_agent_recovery_wire_changed', controls: { snapshot: 'oauth_replay', tools: 'changed', tool_choice: 'match', previous_response_id_present: false } } }),
  })
  const wrapper = shallowMount(OpsErrorDetailModal, {
    props: { show: true, errorId: 1, errorType: 'request' },
    global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } },
  })
  await flushPromises()
  expect(wrapper.text()).toContain('"snapshot": "oauth_replay"')
  expect(wrapper.text()).toContain('"tools": "changed"')
  expect(wrapper.text()).toContain('"previous_response_id_present": false')
  wrapper.unmount()
})
