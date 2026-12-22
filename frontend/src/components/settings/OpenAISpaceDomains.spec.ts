import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import Component from './OpenAISpaceDomains.vue'

enableAutoUnmount(afterEach)
const client = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
const notices = vi.hoisted(() => ({ showSuccess: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: client }))
vi.mock('@/api', async () => ({ adminAPI: { settings: (await import('@/api/admin/settings')).default } }))
vi.mock('@/stores', () => ({ useAppStore: () => notices }))
const path = '/admin/settings/openai-space-domains'
async function render(locale: string) {
  const w = mount(Component, {global: {plugins: [createI18n({legacy: false, locale, messages: {en, zh}})]}})
  await flushPromises()
  return w
}
beforeEach(() => {
  vi.resetAllMocks()
  client.get.mockResolvedValue({data: {domains: ['one.example']}})
  client.put.mockImplementation(async (_, payload) => ({data: payload}))
})
describe('OpenAI space filter domains', () => {
  it.each(['zh','en'])('loads, edits, validates and clears the exact list in %s', async locale => {
    const w = await render(locale)
    expect(client.get).toHaveBeenCalledWith(path)
    const save = w.get('[data-testid="space-save"]')
    expect(w.get<HTMLInputElement>('input').element.value).toBe('one.example')
    await w.get('[data-testid="space-add"]').trigger('click')
    const host = w.findAll('input')[1]
    for (const invalid of ['', 'ONE.example', 'https://two.example', '*.example', 'two.example:443','127.0.0.1']) {
      await host.setValue(invalid)
      expect(w.get('[role="alert"]').text()).not.toContain('admin.settings')
      expect(save.attributes('disabled')).toBeDefined()
    }
    expect(client.put).not.toHaveBeenCalled()
    await host.setValue(' Two.Example ')
    await save.trigger('click')
    await flushPromises()
    expect(client.put).toHaveBeenCalledWith(path, {domains: ['one.example','two.example']})
    expect(w.findAll('input')[1].element.value).toBe('two.example')
    for (let n = 0; n < 2; n++) await w.get('[data-testid="space-remove"]').trigger('click')
    await save.trigger('click')
    await flushPromises()
    expect(client.put).toHaveBeenLastCalledWith(path, {domains: []})
  })
  it('blocks blind writes and retains edits if saving fails', async () => {
    client.get.mockRejectedValueOnce(new Error())
    const w = await render('en')
    expect(w.find('input').exists()).toBe(false)
    await w.get('button').trigger('click')
    await flushPromises()
    client.put.mockRejectedValueOnce(new Error())
    await w.get('input').setValue('other.example')
    await w.get('[data-testid="space-save"]').trigger('click')
    await flushPromises()
    expect(notices.showError).toHaveBeenCalledOnce()
    expect(w.get<HTMLInputElement>('input').element.value).toBe('other.example')
  })
})
