import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import { i18n, loadLocaleScopes } from '@/i18n'
import SubsiteConsoleView from '../SubsiteConsoleView.vue'

const api = vi.hoisted(() => ({
  list: async () => [], openingConfig: vi.fn(), create: vi.fn(async () => ({ site: { id: 1, site_name: 'Example' } }))
}))
vi.mock('@/api/subsites', () => ({ subsitesAPI: api }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ fetchPublicSettings: async () => ({}), showSuccess: vi.fn() }), useAuthStore: () => ({ user: { balance: 100 } }) }))
vi.mock('vue-i18n', async original => ({
  ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key })
}))

enableAutoUnmount(afterEach)

describe('Subsite opening fee', () => {
  it.each([
    ['unavailable', null, false],
    ['missing amount', { enabled: true }, false],
    ['negative amount', { enabled: true, opening_fee: -1 }, false],
    ['non-finite amount', { enabled: true, opening_fee: Number.NaN }, false],
    ['disabled', { enabled: false, opening_fee: 0 }, false],
    ['free', { enabled: true, opening_fee: 0 }, true],
    ['paid', { enabled: true, opening_fee: 12.34 }, true]
  ] as const)('%s', async (_, config, allowed) => {
    api.create.mockClear()
    if (config) api.openingConfig.mockResolvedValue(config)
    else api.openingConfig.mockRejectedValue(new Error('unavailable'))
    const view = shallowMount(SubsiteConsoleView, { global: { renderStubDefaultSlot: true, stubs: { RouterLink: true, SubsiteOpeningForm: false } } })
    await flushPromises()
    if (!config?.enabled) {
      expect(view.find('form').exists()).toBe(false)
      expect(api.create).not.toHaveBeenCalled()
      return
    }
    const form = view.get('form')
    await form.get('#site-name').setValue('Example')
    await form.get('input[value="none"]').setValue(true)
    expect(form.find('input[type=password]').exists()).toBe(false)
    for (const box of form.findAll('input[type=checkbox]')) await box.setValue(true)
    expect(form.get('button.btn-primary').attributes('disabled') === undefined).toBe(allowed)
    if (allowed) expect(view.text()).toContain(config && 'opening_fee' in config && config.opening_fee ? '$12.34' : 'companySites.opening.feeFree')
    await form.trigger('submit')
    await flushPromises()
    expect(api.create).toHaveBeenCalledTimes(allowed ? 1 : 0)
  })

  it.each(['zh', 'en'] as const)('shows the pending fee notice and allows retry in %s', async language => {
    const original = i18n.global.locale.value
    try {
      await loadLocaleScopes(['console'], language)
      i18n.global.locale.value = language
      api.create.mockClear()
      api.openingConfig.mockResolvedValue({ enabled: true, opening_fee: 99 })
      api.create.mockRejectedValueOnce({ reason: 'SUBSITE_CLAUDE_DRAIN_PENDING', message: 'untranslated' })
      const view = shallowMount(SubsiteConsoleView, { global: { renderStubDefaultSlot: true, stubs: { RouterLink: true, SubsiteOpeningForm: false } } })
      await flushPromises()
      const form = view.get('form')
      const name = form.get<HTMLInputElement>('#site-name')
      await name.setValue('Retry sample')
      await form.get('input[value="none"]').setValue(true)
      expect(form.find('input[type=password]').exists()).toBe(false)
      for (const box of form.findAll('input[type=checkbox]')) await box.setValue(true)
      await form.trigger('submit')
      await flushPromises()
      expect(view.get('[role=alert]').text()).toContain(language === 'zh' ? '本次未扣开站费' : 'No opening fee was charged')
      expect(name.element.value).toBe('Retry sample')
      expect(api.create).toHaveBeenCalledTimes(1)
      expect(form.get('button.btn-primary').attributes('disabled')).toBeUndefined()
      await form.trigger('submit')
      await flushPromises()
      expect(api.create).toHaveBeenCalledTimes(2)
      expect(api.create).toHaveBeenLastCalledWith({site_name: 'Retry sample', domain_mode: 'none'})
      expect(view.find('[role=alert]').exists()).toBe(false)
    } finally {
      i18n.global.locale.value = original
    }
  })
})
