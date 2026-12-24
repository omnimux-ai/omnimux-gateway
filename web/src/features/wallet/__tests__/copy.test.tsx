/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { Wallet } from '../index'
import { RechargeFormCard } from '../components/recharge-form-card'
import { SocialSeatsCard } from '../components/social-seats-card'

const i18n = createInstance()

afterEach(() => {
  vi.restoreAllMocks()
})

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

it('translates billing history statuses and payment methods cleanly across languages', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 5,
        items: [
          { status: 'success', payment_method: 'stripe' },
          { status: 'pending', payment_method: 'creem' },
          { status: 'expired', payment_method: 'waffo_pancake' },
          { status: 'failed', payment_method: 'balance' },
          { status: 'refunded', payment_method: 'alipay' },
        ].map(({ status, payment_method }, id) => ({
          id,
          status,
          amount: 10,
          money: 10,
          trade_no: `order-${id}`,
          payment_method,
          create_time: 1,
        })),
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-0')
  for (const label of [
    '成功',
    '待确认',
    '已过期',
    '失败',
    'refunded',
    'Stripe',
    'Creem',
    'Waffo Pancake',
    '余额',
    '支付宝',
  ]) {
    expect(screen.getByText(label)).toBeVisible()
  }
  expect(screen.getAllByText('待确认')).toHaveLength(1)

  await act(() => i18n.changeLanguage('en'))
  for (const label of [
    'Success',
    'Pending',
    'Expired',
    'Failed',
    'refunded',
    'Stripe',
    'Creem',
    'Waffo Pancake',
    'Balance',
    'Alipay',
  ]) {
    expect(screen.getByText(label)).toBeVisible()
  }
  expect(screen.getAllByText('Pending')).toHaveLength(1)
})

it.each([{ priceRatio: 7.3 }, { priceRatio: 0.000123 }])(
  'renders the recharge panel at price ratio $priceRatio without breaking the redemption flow',
  async ({ priceRatio }) => {
    render(
      <I18nextProvider i18n={i18n}>
        <RechargeFormCard
          topupInfo={{
            enable_online_topup: true,
            enable_stripe_topup: false,
            pay_methods: [],
            min_topup: 1,
            stripe_min_topup: 1,
            amount_options: [100, 20],
            discount: {},
          }}
          presetAmounts={[{ value: 100, discount: 0.8 }, { value: 20 }]}
          selectedPreset={null}
          topupAmount={1}
          paymentAmount={priceRatio}
          priceRatio={priceRatio}
          calculating={false}
          paymentLoading={null}
          redemptionCode=''
          redeeming={false}
          onSelectPreset={vi.fn()}
          onTopupAmountChange={vi.fn()}
          onPaymentMethodChange={vi.fn()}
          onPurchase={vi.fn()}
          onRedemptionCodeChange={vi.fn()}
          onRedeem={vi.fn()}
        />
      </I18nextProvider>
    )
    // Pay-as-you-go is the only credit product: the amount input and the preset
    // grid render, and neither breaks at an extreme configured price ratio.
    expect(screen.getByRole('spinbutton')).toBeVisible()
    expect(screen.getAllByRole('button').length).toBeGreaterThan(1)

    // The redemption card stays: its input and CTA are still reachable.
    expect(screen.getByPlaceholderText('输入您的兑换码')).toBeVisible()
    expect(screen.getByRole('button', { name: '兑换额度' })).toBeVisible()

    await act(() => i18n.changeLanguage('en'))

    expect(
      screen.getByPlaceholderText('Enter your redemption code')
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Redeem' })).toBeVisible()
    expect(screen.getByRole('spinbutton')).toBeVisible()
  }
)

it('adapts single Stripe method to WeChat/Alipay icons for CN visitors and dispatches direct purchase', async () => {
  const onPurchase = vi.fn()
  const { container } = render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={{
          enable_online_topup: false,
          enable_stripe_topup: true,
          stripe_cn_wallets: true,
          pay_methods: [{ name: 'Stripe', type: 'stripe', min_topup: 1 }],
          min_topup: 1,
          stripe_min_topup: 1,
          amount_options: [10, 50],
          discount: { 50: 0.9 },
        }}
        presetAmounts={[{ value: 10 }, { value: 50, discount: 0.9 }]}
        selectedPreset={50}
        topupAmount={50}
        paymentAmount={45}
        priceRatio={1}
        calculating={false}
        selectedPaymentMethod={{ name: 'Stripe', type: 'stripe', min_topup: 1 }}
        onPaymentMethodChange={vi.fn()}
        onPurchase={onPurchase}
        paymentLoading={null}
        redemptionCode=''
        redeeming={false}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
        onRedemptionCodeChange={vi.fn()}
        onRedeem={vi.fn()}
      />
    </I18nextProvider>
  )

  expect(screen.getByRole('img', { name: '微信 / 支付宝' })).toBeVisible()
  expect(screen.getByText('更多')).toBeVisible()
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  expect(container.textContent).not.toContain('·')

  const buyButton = screen.getByRole('button', { name: /购买 \(/ })
  expect(buyButton).toBeEnabled()
  await userEvent.click(buyButton)
  expect(onPurchase).toHaveBeenCalledTimes(1)
})

it('preserves standard Stripe presentation when stripe_cn_wallets is false and supports multi-method switching', async () => {
  const onPaymentMethodChange = vi.fn()
  const alipayMethod = { name: '支付宝', type: 'alipay', min_topup: 1 }
  const stripeMethod = { name: 'Stripe', type: 'stripe', min_topup: 1 }

  const { rerender } = render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={{
          enable_online_topup: false,
          enable_stripe_topup: true,
          stripe_cn_wallets: false,
          pay_methods: [stripeMethod],
          min_topup: 1,
          stripe_min_topup: 1,
          amount_options: [10],
          discount: {},
        }}
        presetAmounts={[{ value: 10 }]}
        selectedPreset={10}
        topupAmount={10}
        paymentAmount={10}
        calculating={false}
        selectedPaymentMethod={stripeMethod}
        onPaymentMethodChange={onPaymentMethodChange}
        onPurchase={vi.fn()}
        paymentLoading={null}
        redemptionCode=''
        redeeming={false}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
        onRedemptionCodeChange={vi.fn()}
        onRedeem={vi.fn()}
      />
    </I18nextProvider>
  )

  expect(screen.getByText('Stripe', { selector: 'span' })).toBeVisible()
  expect(
    screen.queryByRole('img', { name: '微信 / 支付宝' })
  ).not.toBeInTheDocument()
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()

  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={{
          enable_online_topup: true,
          enable_stripe_topup: true,
          stripe_cn_wallets: false,
          pay_methods: [stripeMethod, alipayMethod],
          min_topup: 10,
          stripe_min_topup: 1,
          amount_options: [10],
          discount: {},
        }}
        presetAmounts={[{ value: 10 }]}
        selectedPreset={null}
        topupAmount={1}
        paymentAmount={1}
        calculating={false}
        selectedPaymentMethod={stripeMethod}
        onPaymentMethodChange={onPaymentMethodChange}
        onPurchase={vi.fn()}
        paymentLoading={null}
        redemptionCode=''
        redeeming={false}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
        onRedemptionCodeChange={vi.fn()}
        onRedeem={vi.fn()}
      />
    </I18nextProvider>
  )

  const buyButton = screen.getByRole('button', { name: /购买 \(/ })
  expect(buyButton).toBeDisabled()
  expect(buyButton).toHaveAttribute('title', expect.stringContaining('10'))

  await userEvent.click(screen.getByRole('combobox', { name: '付款方式' }))
  await userEvent.click(await screen.findByRole('option', { name: '支付宝' }))
  expect(onPaymentMethodChange).toHaveBeenCalledWith(alipayMethod)
})

it('renders SocialSeatsCard in seat mode with localized copy and vacant slots, and hides it in off mode', async () => {
  const spy = vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        billing_mode: 'seat',
        seats_purchased: 4,
        seats_occupied: 2,
        seats_vacant: 2,
        seats_cap: 20,
        next_expiry: '2026-12-27 19:00',
        seat_price_usd: 2,
        seat_price_credits: 20,
        vacant_seats: [
          {
            id: 11,
            expires_at: '2026-12-27T11:00:00Z',
            swaps_remaining: 2,
            same_account_only: false,
          },
          {
            id: 12,
            expires_at: '2026-12-30T11:00:00Z',
            swaps_remaining: 0,
            same_account_only: true,
          },
        ],
      },
    },
  })

  const { container } = render(
    <I18nextProvider i18n={i18n}>
      <SocialSeatsCard />
    </I18nextProvider>
  )

  await screen.findByText('社媒绑定席位')
  expect(screen.getByText('20 积分（$2 / 30 天）')).toBeVisible()
  expect(screen.getByText('4 / 20')).toBeVisible()
  expect(screen.getByText('剩余 2 次换绑')).toBeVisible()
  expect(screen.getByText('仅限原号')).toBeVisible()
  expect(container.textContent).not.toContain('·')

  await act(() => i18n.changeLanguage('en'))
  expect(screen.getByText('Social account binding seats')).toBeVisible()
  expect(screen.getByText('20 credits ($2 / 30d)')).toBeVisible()
  expect(screen.getByText('2 swaps left')).toBeVisible()
  expect(screen.getByText('Same account only')).toBeVisible()

  spy.mockResolvedValueOnce({
    data: { success: true, data: { billing_mode: 'off' } },
  })
  const offView = render(
    <I18nextProvider i18n={i18n}>
      <SocialSeatsCard />
    </I18nextProvider>
  )
  await act(async () => {
    await Promise.resolve()
  })
  expect(offView.container).toBeEmptyDOMElement()
})

it('preserves standard Stripe CN selection and direct Buy dispatch after cancelling a Waffo confirm dialog', async () => {
  const originalLocation = window.location
  const mockLocation = {
    href: 'https://app.omnimux.test/wallet',
    pathname: '/wallet',
    origin: 'https://app.omnimux.test',
  }
  Object.defineProperty(window, 'location', {
    configurable: true,
    value: mockLocation,
  })

  try {
    vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === '/api/user/self') {
        return {
          data: {
            success: true,
            data: {
              id: 1,
              username: 'tester',
              quota: 0,
              used_quota: 0,
              request_count: 0,
              aff_quota: 0,
              aff_history_quota: 0,
              aff_count: 0,
              group: 'default',
            },
          },
        }
      }
      if (url === '/api/user/topup/info') {
        return {
          data: {
            success: true,
            data: {
              enable_online_topup: false,
              enable_stripe_topup: true,
              stripe_cn_wallets: true,
              pay_methods: [{ name: 'Stripe', type: 'stripe', min_topup: 1 }],
              min_topup: 1,
              stripe_min_topup: 1,
              amount_options: [10, 50],
              discount: {},
              enable_waffo_topup: true,
              waffo_min_topup: 1,
              waffo_pay_methods: [{ name: 'Waffo Card' }],
            },
          },
        }
      }
      if (url === '/api/user/aff') {
        return { data: { success: true, data: 'REF123' } }
      }
      return { data: { success: true, data: [] } }
    })

    const postSpy = vi
      .spyOn(api, 'post')
      .mockImplementation(async (url: string) => {
        if (
          url === '/api/user/stripe/amount' ||
          url === '/api/user/waffo/amount'
        ) {
          return { data: { success: true, message: 'success', data: '10.00' } }
        }
        if (url === '/api/user/stripe/pay') {
          return {
            data: {
              success: true,
              message: 'success',
              data: { pay_link: 'https://checkout.stripe.test/wallet-cn' },
            },
          }
        }
        return { data: { success: true, data: null } }
      })

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={queryClient}>
        <I18nextProvider i18n={i18n}>
          <Wallet />
        </I18nextProvider>
      </QueryClientProvider>
    )

    expect(
      await screen.findByRole('img', { name: '微信 / 支付宝' })
    ).toBeVisible()
    const buyButton = screen.getByRole('button', { name: /购买 \(/ })
    expect(buyButton).toBeEnabled()

    await userEvent.click(screen.getByRole('button', { name: 'Waffo Card' }))
    expect(await screen.findByRole('alertdialog')).toBeVisible()
    await userEvent.click(screen.getByRole('button', { name: '取消' }))
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )

    expect(screen.getByRole('img', { name: '微信 / 支付宝' })).toBeVisible()
    expect(buyButton).toBeEnabled()
    await userEvent.click(buyButton)

    await waitFor(() =>
      expect(postSpy).toHaveBeenCalledWith(
        '/api/user/stripe/pay',
        { amount: 10, payment_method: 'stripe' },
        expect.anything()
      )
    )
    expect(mockLocation.href).toBe('https://checkout.stripe.test/wallet-cn')
  } finally {
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: originalLocation,
    })
  }
})
