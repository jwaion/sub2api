import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ConnectCreateKeyModal from '../ConnectCreateKeyModal.vue'

const mocks = vi.hoisted(() => ({ create: vi.fn(), showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/keys', () => ({ keysAPI: { create: mocks.create } }))
vi.mock('@/api/groups', () => ({
  userGroupsAPI: {
    getAvailable: async () => [{ id: 7, name: 'Group', platform: 'openai' }],
    getUserGroupRates: async () => ({})
  }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, args?: { days: string }) => args?.days ?? key }) }))

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.clearAllMocks()
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 0, 1, 12, 30, 15))
  mocks.create.mockResolvedValue({ id: 19 })
})
afterEach(() => { vi.useRealTimers() })

async function openForm() {
  const wrapper = mount(ConnectCreateKeyModal, {
    props: { show: true, multiGroupEnabled: false },
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Select: { template: '<button type="button" @click="$emit(\'update:modelValue\', 7)" />' },
        PlatformIcon: true,
        Icon: true
      }
    }
  })
  await flushPromises()
  await wrapper.get('#connect-key-name').setValue('Example')
  await wrapper.get('#connect-key-form-group').trigger('click')
  const toggle = () => wrapper.get('[role="switch"][aria-label="keys.expiration"]').trigger('click')
  const submit = async () => {
    await wrapper.get('form').trigger('submit')
    await flushPromises()
  }
  return { wrapper, toggle, submit }
}

describe('Connect key expiration', () => {
  it('creates a permanent key only when expiration is disabled', async () => {
    const { submit } = await openForm()
    await submit()
    expect(mocks.create).toHaveBeenCalledOnce()
    expect(mocks.create.mock.calls[0][6]).toBeUndefined()
  })

  it('applies the displayed 30-day preset without requiring a second click', async () => {
    const { wrapper, toggle, submit } = await openForm()
    await toggle()
    expect(wrapper.get<HTMLInputElement>('input[type="datetime-local"]').element.value).toBe('2026-01-31T12:30')
    await submit()
    expect(mocks.create.mock.calls[0][6]).toBe(30)
  })

  it.each(['', '2025-12-31T09:00'])('rejects an empty or expired date (%s)', async date => {
    const { wrapper, toggle, submit } = await openForm()
    await toggle()
    await wrapper.get('input[type="datetime-local"]').setValue(date)
    await submit()
    expect(mocks.create).not.toHaveBeenCalled()
    expect(mocks.showError).toHaveBeenCalledWith('keys.expirationMustBeFuture')
  })

  it('keeps a selected preset on re-enable and ignores the date when disabled', async () => {
    const { wrapper, toggle, submit } = await openForm()
    await toggle()
    await wrapper.findAll('button').find(button => button.text() === '7')!.trigger('click')
    await toggle()
    await toggle()
    expect(wrapper.get<HTMLInputElement>('input[type="datetime-local"]').element.value).toBe('2026-01-08T12:30')
    await toggle()
    await submit()
    expect(mocks.create.mock.calls[0][6]).toBeUndefined()
  })

  it.each([
    ['2026-01-04T12:30', 3],
    ['2026-01-04T12:31', 4]
  ] as const)('rounds the remaining time up to whole days for %s', async (date, days) => {
    const { wrapper, toggle, submit } = await openForm()
    await toggle()
    await wrapper.get('input[type="datetime-local"]').setValue(date)
    await submit()
    expect(mocks.create.mock.calls[0][6]).toBe(days)
  })
})
