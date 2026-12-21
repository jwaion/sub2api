import { mount, RouterLinkStub } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { ModelPlazaResponse } from '@/api/modelPlaza'
import HomePricingPreview from '../HomePricingPreview.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

function prices(groups: unknown[]) {
  const wrapper = mount(HomePricingPreview, {
    props: {
      plazaData: { groups, description: '' } as ModelPlazaResponse,
      showModelPlazaEntry: true,
      isAuthenticated: true,
      dashboardPath: '/dashboard'
    },
    global: { stubs: { RouterLink: RouterLinkStub, Icon: true, ModelIcon: true, PlatformIcon: true } }
  })
  const rows = wrapper.findAll('tbody tr').map(row => row.findAll('td').slice(1).map(cell => cell.text()))
  wrapper.unmount()
  return rows
}

const official = { currency: 'CNY', input_price: 1e-6, cache_read_price: 0.1e-6, output_price: 3e-6 }
const group = (pricing: unknown, userRate?: number) => ({
  rate_multiplier: 3, user_rate_multiplier: userRate, platform: 'deepseek',
  models: [{ name: 'deepseek-test', platform: 'deepseek', pricing, official_pricing: official }]
})

describe('homepage token prices', () => {
  it('preserves the denomination of the official fallback without multiplying it', () => {
    expect(prices([group(null)])).toEqual([['¥1.00', '¥0.10', '¥3.00']])
  })

  it('prefers the lowest payable channel price regardless of the order or official number', () => {
    const paid = group({ input_price: 4e-6, output_price: 8e-6 }, 0.5)
    const higher = group({ input_price: 1e-6, output_price: 2e-6 })
    for (const groups of [[group(null), higher, paid], [paid, higher, group(null)]]) {
      expect(prices(groups)).toEqual([['$2.00', '¥0.10', '$4.00']])
    }
  })

  it('keeps free channel tiers and USD references with no currency field', () => {
    const free = group({ intervals: [{ input_price: 0, cache_read_price: 0 }] })
    free.models[0].official_pricing = { ...official, currency: '' }
    expect(prices([free])).toEqual([['$0.00', '$0.00', '$3.00']])
  })
})
