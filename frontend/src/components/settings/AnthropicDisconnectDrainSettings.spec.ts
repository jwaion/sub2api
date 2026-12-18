import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import Component from './AnthropicDisconnectDrainSettings.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

enableAutoUnmount(afterEach)
const client = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
const notices = vi.hoisted(() => ({ showSuccess: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: client }))
vi.mock('@/api', async () => ({ adminAPI: { settings: (await import('@/api/admin/settings')).default } }))
vi.mock('@/stores', () => ({ useAppStore: () => notices }))

const path = '/admin/settings/anthropic-disconnect-drain'
const deployment = { enabled: false, timeout_seconds: 180, account_ids: [], overridden: false }
const canary = { enabled: true, timeout_seconds: 540, account_ids: [101, 102], overridden: true }
const save = '[data-testid="claude-drain-save"]'
const reset = '[data-testid="claude-drain-reset"]'
const seconds = '#claude-drain-seconds'
const ids = '#claude-drain-accounts'

async function render(locale = 'zh') {
  const wrapper = mount(Component, {
    global: {
      plugins: [createI18n({ legacy: false, locale, messages: { en, zh } })],
      stubs: { ConfirmDialog: true },
    },
  })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.resetAllMocks()
  client.get.mockResolvedValue({ data: deployment })
  client.put.mockImplementation(async (_, payload) => ({ data: { ...payload, overridden: true } }))
})

describe('Claude stream drain admin settings', () => {
  it.each(['zh', 'en'])('loads deployment settings and saves an explicit scope in %s', async locale => {
    const w = await render(locale)
    expect(client.get).toHaveBeenCalledWith(path)
    expect(client.put).not.toHaveBeenCalled()
    expect(w.get<HTMLInputElement>(seconds).element.value).toBe('180')
    expect(w.get(seconds).attributes('max')).toBe('1800')
    await w.get(seconds).setValue('1801')
    expect(w.get('[role="alert"]').text()).toContain('1800')
    await w.get(seconds).setValue('1800')
    expect(w.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    const billingHint = w.get('#claude-drain-cost').text()
    expect(billingHint).toContain(locale === 'zh' ? '自动按最终累计用量计费一次' : 'automatically bills the user once')
    expect(billingHint).toContain(locale === 'zh' ? '断连前已确认的用量' : 'usage confirmed before disconnect')
    expect(w.find(reset).exists()).toBe(false)
    await w.get('[role="switch"]').trigger('click')
    expect(w.get('[role="alert"]').text()).toContain(locale === 'zh' ? '全部符合条件' : 'all eligible accounts')
    await w.get('[name="claude-drain-scope"][value="selected"]').setValue(true)
    await w.get(ids).setValue('42， 101,42')
    client.put.mockResolvedValueOnce({ data: canary })
    await w.get(save).trigger('click')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith(path, { enabled: true, timeout_seconds: 1800, account_ids: [42, 101] })
    expect(w.get<HTMLInputElement>(seconds).element.value).toBe('540')
    expect(w.get<HTMLInputElement>(ids).element.value).toBe('101, 102')
    expect(w.find(reset).exists()).toBe(true)
    expect(notices.showSuccess).toHaveBeenCalledOnce()
  })

  it('rejects invalid account IDs without silently selecting all accounts', async () => {
    client.get.mockResolvedValue({ data: canary })
    const w = await render()
    for (const value of ['', '0', '-12', '1,', '101,,102', '1.1', '1e2', 'a', '7, 2a', '9007199254740992']) {
      await w.get(ids).setValue(value)
      expect(w.get(save).attributes('disabled')).toBeDefined()
      expect(w.get(ids).attributes('aria-invalid')).toBe('true')
      await w.get(save).trigger('click')
    }
    expect(client.put).not.toHaveBeenCalled()
    await w.get('[name="claude-drain-scope"][value="all"]').setValue(true)
    expect(w.get('[role="alert"]').text()).toContain('全部符合条件')
    await w.get(save).trigger('click')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith(path, { enabled: true, timeout_seconds: 540, account_ids: [] })
  })

  it('validates the timeout and preserves the canary list when disabled', async () => {
    client.get.mockResolvedValue({ data: canary })
    const w = await render()
    for (const value of ['', '0', '1.5', '1801']) {
      await w.get(seconds).setValue(value)
      expect(w.get(save).attributes('disabled')).toBeDefined()
      expect(w.get(seconds).attributes('aria-invalid')).toBe('true')
    }
    await w.get('[role="switch"]').trigger('click')
    for (const value of ['1', '900', '901', '1800']) {
      await w.get(seconds).setValue(value)
      await w.get(save).trigger('click')
      await flushPromises()
      expect(client.put).toHaveBeenLastCalledWith(path, { enabled: false, timeout_seconds: Number(value), account_ids: [101, 102] })
    }
  })

  it('restores the effective deployment settings only after confirmation', async () => {
    client.get.mockResolvedValue({ data: canary })
    client.put.mockResolvedValue({ data: deployment })
    const w = await render()
    await w.get(reset).trigger('click')
    const dialog = w.getComponent(ConfirmDialog)
    expect(dialog.props('show')).toBe(true)
    dialog.vm.$emit('cancel')
    expect(client.put).not.toHaveBeenCalled()
    await w.get(reset).trigger('click')
    dialog.vm.$emit('confirm')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith(path, { reset: true })
    expect(w.find(reset).exists()).toBe(false)
    expect(w.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    expect(w.get<HTMLInputElement>(seconds).element.value).toBe('180')
    expect(w.find(ids).exists()).toBe(false)
  })

  it('locks editing until loading succeeds and retains unsaved edits on errors', async () => {
    client.get.mockRejectedValueOnce(new Error('unavailable'))
    const w = await render()
    expect(w.find(save).exists()).toBe(false)
    expect(w.get('[role="alert"]').text()).toContain('重新加载')
    await w.get('button').trigger('click')
    await flushPromises()
    expect(client.get).toHaveBeenCalledTimes(2)
    await w.get(seconds).setValue('45')
    client.put.mockRejectedValueOnce(new Error('unavailable'))
    await w.get(save).trigger('click')
    await flushPromises()
    expect(notices.showError).toHaveBeenCalledOnce()
    expect(notices.showSuccess).not.toHaveBeenCalled()
    expect(w.get<HTMLInputElement>(seconds).element.value).toBe('45')
    expect(w.get(save).attributes('disabled')).toBeUndefined()
  })
})
