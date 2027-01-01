import { mount, flushPromises } from '@vue/test-utils'
import { reactive, toRefs } from 'vue'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import CustomerSidebarSummary from '../customer/CustomerSidebarSummary.vue'
import zh from '@/i18n/locales/zh'
import { useAppStore } from '@/stores/app'
const fixture = vi.hoisted(() => ({ auth: {} as any, summary: {} as any, refresh: vi.fn(async () => {}), autoCredit: vi.fn(async () => ({ enabled: true, outstanding: '0', entries: [], has_more: false, next_before_id: 0 })) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => fixture.auth }))
vi.mock('@/composables/useCustomerSummary', () => ({ useCustomerSummary: () => ({ ...toRefs(fixture.summary), refresh: fixture.refresh }) }))
vi.mock('@/api/autoCredit', () => ({ getMyAutoCredit: fixture.autoCredit }))
beforeEach(() => {
  fixture.auth = reactive({ user: { balance: 1280.5 } })
  fixture.summary = reactive({ stats: { today_actual_cost: 96.35 }, loading: false, error: null, updatedAt: null })
  fixture.refresh.mockClear()
  fixture.autoCredit.mockReset()
  fixture.autoCredit.mockResolvedValue({ enabled: true, outstanding: '0', entries: [], has_more: false, next_before_id: 0 })
})
function mountCard(showPurchase = true, purchaseLabel?: string) {
  return mount(CustomerSidebarSummary, { props: { showPurchase, purchaseLabel }, global: { plugins: [createPinia(), createI18n({ legacy: false, locale: 'zh', messages: { zh } })], stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } } })
}
describe('customer sidebar summary card (compact v2)', () => {
  it('shows balance and today usage with top-up and usage shortcuts, and no explanatory extras', async () => {
    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toContain('1,280.50')
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toContain('96.35')
    expect(fixture.refresh).toHaveBeenCalledTimes(1)
    expect(wrapper.find('a[href="/purchase"]').text()).toBe('充值')
    expect(wrapper.find('a[href="/usage"]').text()).toBe('用量')
    // Xi 2026-12-21 design: no refresh button, no status line, no timezone/update notes.
    expect(wrapper.find('button').exists()).toBe(false)
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('时区')
    expect(wrapper.text()).not.toContain('摘要更新于')
    wrapper.unmount()
  })
  it('shows the VIP auto-credit outstanding amount on the same line as the balance when non-zero', async () => {
    fixture.autoCredit.mockResolvedValue({ enabled: true, outstanding: '5000', entries: [], has_more: false, next_before_id: 0 })
    const wrapper = mountCard()
    await flushPromises()
    const balance = wrapper.get('[data-testid="sidebar-balance"]')
    const outstanding = wrapper.get('[data-testid="sidebar-outstanding"]')
    expect(outstanding.text()).toBe('（待付款：$5,000.00）')
    // Xi 2026-12-21 follow-up: no separate line — the suffix shares the
    // balance amount container (one flex row) and is not a block element.
    expect(outstanding.element.parentElement).toBe(balance.element.parentElement)
    expect(outstanding.classes()).not.toContain('block')
    // The balance itself is never compressed; the secondary suffix absorbs
    // any shrinkage and ellipsizes instead of wrapping or overflowing.
    expect(balance.classes()).toContain('shrink-0')
    expect(outstanding.classes()).toContain('min-w-0')
    expect(outstanding.classes()).toContain('truncate')
    wrapper.unmount()
  })
  it('hides the outstanding suffix when nothing is owed or the endpoint fails, and falls back to redeem when purchase is unavailable', async () => {
    const clean = mountCard(false)
    await flushPromises()
    expect(clean.find('[data-testid="sidebar-outstanding"]').exists()).toBe(false)
    expect(clean.find('a[href="/redeem"]').text()).toBe('充值')
    clean.unmount()
    fixture.autoCredit.mockRejectedValue(new Error('offline'))
    const failing = mountCard()
    await flushPromises()
    expect(failing.find('[data-testid="sidebar-outstanding"]').exists()).toBe(false)
    expect(failing.get('[data-testid="sidebar-balance"]').text()).toContain('1,280.50')
    failing.unmount()
  })
  it('shows the CNY wallet without assigning a currency to untagged usage', async () => {
    const wrapper = mountCard()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toBe('$1,280.50')
    useAppStore().$patch({ cachedPublicSettings: { billing_settlement_currency: 'CNY' } })
    await flushPromises()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toBe('¥1,280.50')
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toBe('96.35')
    wrapper.unmount()
  })
  it('shows a dash for unknown balance and usage', async () => {
    fixture.auth = reactive({ user: null })
    fixture.summary = reactive({ stats: null, loading: true, error: null, updatedAt: null })
    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toBe('—')
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toBe('—')
    wrapper.unmount()
  })
})

describe('shared customer sidebar summary', () => {
  beforeEach(() => {
    fixture.auth = reactive({ user: { balance: 12.5 } })
    fixture.summary = reactive({ stats: null, loading: true, error: null, updatedAt: null })
  })
  it('retains the configured subscription label and discards a previous user’s pending response', async () => {
    let finish!: () => void
    fixture.autoCredit.mockImplementationOnce(() => new Promise(resolve => {
      finish = () => resolve({ enabled: true, outstanding: '6', entries: [], has_more: false, next_before_id: 0 })
    }))
    const wrapper = mountCard(true, '订阅')
    expect(wrapper.get('a[href="/purchase"]').text()).toBe('订阅')
    fixture.auth.user = { id: 21, balance: 1 }
    await flushPromises()
    finish()
    await flushPromises()
    expect(wrapper.find('[data-testid="sidebar-outstanding"]').exists()).toBe(false)
    wrapper.unmount()
  })
  it('shows unknown usage as a dash, keeps auth balance and merges into the shared refresh API', async () => {
    const wrapper = mountCard()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toContain('12.50')
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toBe('—')
    expect(fixture.refresh).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).not.toContain('Asia/Shanghai')
    expect(wrapper.find('a[href="/billing"]').exists()).toBe(true)
    expect(wrapper.find('button').exists()).toBe(false)
    fixture.summary.loading = false
    fixture.summary.stats = { today_actual_cost: 0 }
    fixture.summary.updatedAt = Date.now()
    await flushPromises()
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toContain('0.00')
    wrapper.unmount()
  })
  it('retains a stale snapshot on failure, exposes the retry and removes disabled purchase', async () => {
    fixture.summary = reactive({ stats: { today_actual_cost: 3.125 }, loading: false, error: 'dashboard.summaryLoadError', updatedAt: Date.now() })
    const wrapper = mountCard(false)
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toContain('3.13')
    expect(wrapper.get('[role="status"]').text()).toContain('保留上次成功结果')
    await wrapper.get('button').trigger('click')
    expect(fixture.refresh).toHaveBeenLastCalledWith(true)
    expect(wrapper.find('a[href="/purchase"]').exists()).toBe(false)
    expect(wrapper.find('a[href="/usage"]').exists()).toBe(true)
    fixture.auth.user = null
    fixture.summary.stats = null
    fixture.summary.updatedAt = null
    await flushPromises()
    expect(wrapper.get('[data-testid="sidebar-balance"]').text()).toBe('—')
    expect(wrapper.get('[data-testid="sidebar-today-cost"]').text()).toBe('—')
    wrapper.unmount()
  })
})
