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
import type { ReactNode } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { RechargeFormCard } from '../components/recharge-form-card'
import { SocialSeatsCard } from '../components/social-seats-card'
import { Wallet } from '../index'

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  Link: (props: { to?: string; className?: string; children?: ReactNode }) => (
    <a
      href={typeof props.to === 'string' ? props.to : '#'}
      className={props.className}
    >
      {props.children}
    </a>
  ),
}))

const i18n = createInstance()
const initialSystemConfig = useSystemConfigStore.getState().config

afterEach(() => {
  vi.restoreAllMocks()
  useSystemConfigStore.setState({ config: initialSystemConfig })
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

function renderWallet() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <Wallet />
      </I18nextProvider>
    </QueryClientProvider>
  )
}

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
  'renders the recharge radio list at price ratio $priceRatio without losing custom input',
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
          selectedPreset={100}
          topupAmount={100}
          paymentAmount={priceRatio}
          priceRatio={priceRatio}
          calculating={false}
          paymentLoading={null}
          onSelectPreset={vi.fn()}
          onTopupAmountChange={vi.fn()}
          onPaymentMethodChange={vi.fn()}
          onPurchase={vi.fn()}
        />
      </I18nextProvider>
    )

    expect(screen.getByRole('heading', { name: '选择充值金额' })).toBeVisible()
    expect(
      screen.getByRole('radiogroup', { name: '选择充值金额' })
    ).toBeVisible()
    expect(screen.getByRole('spinbutton')).toBeVisible()
    expect(screen.getByRole('link', { name: '退款政策' })).toHaveAttribute(
      'href',
      '/refunds'
    )
    expect(screen.getByRole('link', { name: '服务条款' })).toHaveAttribute(
      'href',
      '/terms'
    )

    await act(() => i18n.changeLanguage('en'))
    expect(
      screen.getByRole('heading', { name: 'Select an amount' })
    ).toBeVisible()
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
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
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
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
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
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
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

it('shows custom Seedance video estimates and calculation popover without middle dots', async () => {
  useSystemConfigStore.setState({
    config: {
      ...initialSystemConfig,
      currency: {
        displayInCurrency: false,
        quotaDisplayType: 'CUSTOM',
        customCurrencySymbol: '积分',
        customCurrencyExchangeRate: 10,
        usdExchangeRate: 7.3,
        quotaPerUnit: 500000,
      },
    },
  })

  const { container } = render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={{
          enable_online_topup: false,
          enable_stripe_topup: true,
          pay_methods: [{ name: 'Stripe', type: 'stripe', min_topup: 10 }],
          min_topup: 10,
          stripe_min_topup: 10,
          amount_options: [10, 300],
          discount: { 300: 0.95 },
        }}
        presetAmounts={[{ value: 10 }, { value: 300, discount: 0.95 }]}
        selectedPreset={300}
        topupAmount={300}
        paymentAmount={285}
        priceRatio={1}
        usdExchangeRate={10}
        calculating={false}
        selectedPaymentMethod={{
          name: 'Stripe',
          type: 'stripe',
          min_topup: 10,
        }}
        onPaymentMethodChange={vi.fn()}
        onPurchase={vi.fn()}
        paymentLoading={null}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
      />
    </I18nextProvider>
  )

  expect(screen.getByText('约 12 秒 Seedance 2.5 视频')).toBeVisible()
  expect(screen.getByText('约 25 条 15 秒 Seedance 2.5 视频')).toBeVisible()
  expect(screen.getByText('立省 5%')).toBeVisible()
  expect(container.textContent).not.toContain('·')

  const infoButtons = screen.getAllByRole('button', { name: '查看换算明细' })
  await userEvent.click(infoButtons[1])
  expect(await screen.findByText('面值原价')).toBeVisible()
  expect(screen.getByText('-$15')).toBeVisible()
  expect(screen.getByText('到账积分')).toBeVisible()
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
      if (url === '/api/log/self/stat') {
        return {
          data: {
            success: true,
            data: { quota: 1500000, rpm: 0, tpm: 0 },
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

    const { container } = renderWallet()

    expect(container.querySelector('#wallet-add-funds')).not.toBeNull()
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

it('loads monthly usage with error fallback, redeems codes in modal, and saves balance alerts in raw quota units', async () => {
  useSystemConfigStore.setState({
    config: {
      ...initialSystemConfig,
      currency: {
        displayInCurrency: false,
        quotaDisplayType: 'CUSTOM',
        customCurrencySymbol: '积分',
        customCurrencyExchangeRate: 10,
        usdExchangeRate: 7.3,
        quotaPerUnit: 500000,
      },
    },
  })

  let currentSetting = JSON.stringify({
    notify_type: 'email',
    quota_warning_threshold: 500000,
    notification_email: 'old@example.com',
    record_ip_log: true,
  })

  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/status') {
      return {
        data: {
          success: true,
          data: {
            display_in_currency: false,
            quota_display_type: 'CUSTOM',
            custom_currency_symbol: '积分',
            custom_currency_exchange_rate: 10,
            usd_exchange_rate: 7.3,
            quota_per_unit: 500000,
          },
        },
      }
    }
    if (url === '/api/user/self') {
      return {
        data: {
          success: true,
          data: {
            id: 1,
            username: 'tester',
            quota: 3261750,
            used_quota: 5000000,
            request_count: 10,
            aff_quota: 0,
            aff_history_quota: 600000,
            aff_count: 2,
            group: 'default',
            setting: currentSetting,
          },
        },
      }
    }
    if (url === '/api/log/self/stat') {
      return { data: { success: false, message: 'unavailable' } }
    }
    if (url === '/api/user/topup/info') {
      return {
        data: {
          success: true,
          data: {
            enable_online_topup: false,
            enable_stripe_topup: true,
            enable_redemption: true,
            pay_methods: [{ name: 'Stripe', type: 'stripe', min_topup: 10 }],
            min_topup: 10,
            stripe_min_topup: 10,
            amount_options: [10, 50],
            discount: {},
          },
        },
      }
    }
    if (url === '/api/user/aff') {
      return { data: { success: true, data: 'REF999' } }
    }
    return { data: { success: true, data: [] } }
  })

  const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: 500000 },
  })
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (_url, body) => {
    currentSetting = JSON.stringify(body)
    return { data: { success: true, message: 'ok' } }
  })

  const { container } = renderWallet()

  expect(await screen.findByText('账户余额')).toBeVisible()
  expect(screen.getByText('本月消耗')).toBeVisible()
  expect(await screen.findByText('—')).toBeVisible()
  expect(screen.getByRole('link', { name: '查看用量' })).toHaveAttribute(
    'href',
    '/usage-logs'
  )
  expect(screen.getByText('低于 10 积分 时通过邮箱提醒')).toBeVisible()
  expect(screen.getByText('2 人已邀请')).toBeVisible()
  expect(container.textContent).not.toContain('·')

  // Redeem code via modal
  await userEvent.click(screen.getByRole('button', { name: '兑换积分码' }))
  await userEvent.type(
    await screen.findByPlaceholderText('输入您的兑换码'),
    'OMX-GIFT-10'
  )
  await userEvent.click(screen.getByRole('button', { name: '兑换额度' }))
  await waitFor(() =>
    expect(postSpy).toHaveBeenCalledWith('/api/user/topup', {
      key: 'OMX-GIFT-10',
    })
  )

  // Configure balance alert via bell button: input 25 credits -> saved as 1,250,000 raw quota
  await userEvent.click(screen.getByRole('button', { name: '设置余额提醒' }))
  const thresholdInput = await screen.findByLabelText('当余额低于')
  expect(thresholdInput).toHaveValue(10)
  await userEvent.clear(thresholdInput)
  await userEvent.type(thresholdInput, '25')
  await userEvent.click(screen.getByRole('button', { name: '保存设置' }))

  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith(
      '/api/user/setting',
      expect.objectContaining({
        notify_type: 'email',
        quota_warning_threshold: 1250000,
        notification_email: 'old@example.com',
        record_ip_log: true,
      })
    )
  )
  expect(await screen.findByText('低于 25 积分 时通过邮箱提醒')).toBeVisible()
})

it('updates the Buy button, supports arrow-key radio navigation, avoids duplicate custom reset calls, and syncs across two-phase loading commits', async () => {
  const onSelectPreset = vi.fn()
  const onTopupAmountChange = vi.fn()
  const firstPreset = { value: 10 }
  const secondPreset = { value: 300, discount: 0.95 }
  const commonProps = {
    topupInfo: {
      enable_online_topup: false,
      enable_stripe_topup: true,
      pay_methods: [{ name: 'Stripe', type: 'stripe', min_topup: 10 }],
      min_topup: 10,
      stripe_min_topup: 10,
      amount_options: [10, 300],
      discount: { 300: 0.95 },
    },
    presetAmounts: [firstPreset, secondPreset],
    priceRatio: 7.3,
    paymentAmount: 73,
    calculating: false,
    selectedPaymentMethod: { name: 'Stripe', type: 'stripe', min_topup: 10 },
    onPaymentMethodChange: vi.fn(),
    onPurchase: vi.fn(),
    paymentLoading: null,
    onSelectPreset,
    onTopupAmountChange,
  }

  const { rerender } = render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading
        selectedPreset={null}
        topupAmount={0}
      />
    </I18nextProvider>
  )

  // Commit 2 (mirrors Wallet): useTopupInfo finishes loading before Wallet's init effect sets minTopup
  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading={false}
        selectedPreset={null}
        topupAmount={0}
        paymentAmount={0}
      />
    </I18nextProvider>
  )
  // Commit 3: Wallet's init effect applies minTopup (25) with no matching preset
  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading={false}
        selectedPreset={null}
        topupAmount={25}
        paymentAmount={182.5}
      />
    </I18nextProvider>
  )
  const customInput = await screen.findByRole('spinbutton')
  await waitFor(() => expect(customInput).toHaveValue(25))
  expect(customInput).toHaveAttribute('placeholder', '最低 10')
  expect(customInput).toHaveAttribute('min', '10')
  expect(screen.getByText('$182.5')).toBeVisible()
  expect(screen.getByRole('button', { name: '购买 ($25)' })).toBeEnabled()

  // Arrow-key navigation moves across RadioGroupItems without trapping custom input
  const radios = screen.getAllByRole('radio')
  expect(radios[2]).toHaveAttribute('aria-checked', 'true')
  await userEvent.click(radios[0])
  expect(onSelectPreset).toHaveBeenCalledWith(firstPreset)

  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading={false}
        selectedPreset={10}
        topupAmount={10}
      />
    </I18nextProvider>
  )
  await waitFor(() => expect(customInput).toHaveValue(null))
  expect(screen.getByText('自动计算')).toBeVisible()
  expect(screen.getByRole('button', { name: '购买 ($10)' })).toBeEnabled()

  radios[0].focus()
  await userEvent.keyboard('{ArrowDown}')
  expect(onSelectPreset).toHaveBeenCalledWith(secondPreset)

  // ArrowDown onto custom radio must keep focus on the radio (not trap in number input)
  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading={false}
        selectedPreset={300}
        topupAmount={300}
      />
    </I18nextProvider>
  )
  radios[1].focus()
  await userEvent.keyboard('{ArrowDown}')
  expect(radios[2]).toHaveFocus()
  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading={false}
        selectedPreset={null}
        topupAmount={0}
      />
    </I18nextProvider>
  )
  onSelectPreset.mockClear()
  await userEvent.keyboard('{ArrowUp}')
  expect(onSelectPreset).toHaveBeenCalledWith(secondPreset)

  // Clicking the custom radio row from a preset fires onTopupAmountChange(0) exactly once
  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading={false}
        selectedPreset={10}
        topupAmount={10}
        selectedPaymentMethod={{
          name: 'Stripe',
          type: 'stripe',
          min_topup: 20,
        }}
      />
    </I18nextProvider>
  )
  expect(customInput).toHaveAttribute('placeholder', '最低 20')
  expect(customInput).toHaveAttribute('min', '20')
  onTopupAmountChange.mockClear()
  await userEvent.click(radios[2])
  expect(onTopupAmountChange).toHaveBeenCalledTimes(1)
  expect(onTopupAmountChange).toHaveBeenCalledWith(0)

  await userEvent.type(customInput, '5')
  expect(onTopupAmountChange).toHaveBeenCalledWith(5)
  rerender(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        {...commonProps}
        loading={false}
        selectedPreset={null}
        topupAmount={5}
        selectedPaymentMethod={{
          name: 'Stripe',
          type: 'stripe',
          min_topup: 20,
        }}
      />
    </I18nextProvider>
  )
  expect(screen.getByText('最低 20')).toBeVisible()
  const buyButton = screen.getByRole('button', { name: '购买 ($5)' })
  expect(buyButton).toBeDisabled()
  expect(buyButton).toHaveAttribute('aria-describedby')
})

it('renders monthly usage quota from /api/log/self/stat using the current month window', async () => {
  const getSpy = vi
    .spyOn(api, 'get')
    .mockImplementation(async (url: string) => {
      if (url === '/api/status') {
        return {
          data: {
            success: true,
            data: {
              display_in_currency: false,
              quota_display_type: 'CUSTOM',
              custom_currency_symbol: '积分',
              custom_currency_exchange_rate: 10,
              usd_exchange_rate: 7.3,
              quota_per_unit: 500000,
            },
          },
        }
      }
      if (url === '/api/user/self') {
        return {
          data: {
            success: true,
            data: {
              id: 1,
              username: 'tester',
              quota: 3261750,
              used_quota: 5000000,
              request_count: 10,
              aff_quota: 0,
              aff_history_quota: 0,
              aff_count: 0,
              group: 'default',
            },
          },
        }
      }
      if (url === '/api/log/self/stat') {
        return {
          data: { success: true, data: { quota: 1840350, rpm: 0, tpm: 0 } },
        }
      }
      if (url === '/api/user/topup/info') {
        return {
          data: {
            success: true,
            data: {
              enable_online_topup: false,
              enable_stripe_topup: true,
              enable_redemption: false,
              pay_methods: [{ name: 'Stripe', type: 'stripe', min_topup: 10 }],
              min_topup: 10,
              stripe_min_topup: 10,
              amount_options: [10],
              discount: {},
            },
          },
        }
      }
      if (url === '/api/user/aff') {
        return { data: { success: true, data: 'REF001' } }
      }
      return { data: { success: true, data: [] } }
    })

  renderWallet()

  expect(await screen.findByText('36.81')).toBeVisible()
  const statCall = getSpy.mock.calls.find(
    (call) => call[0] === '/api/log/self/stat'
  )
  expect(statCall).toBeDefined()
  const params = (
    statCall?.[1] as {
      params?: { start_timestamp: number; end_timestamp: number }
    }
  )?.params
  const now = new Date()
  const expectedStart = Math.floor(
    new Date(now.getFullYear(), now.getMonth(), 1).getTime() / 1000
  )
  expect(params?.start_timestamp).toBe(expectedStart)
  expect(params?.end_timestamp).toBeGreaterThanOrEqual(expectedStart)
  const redeemBtn = screen.getByRole('button', { name: '兑换积分码' })
  expect(redeemBtn).toBeDisabled()
  expect(redeemBtn).toHaveAttribute('aria-describedby')
  const transferBtn = screen.getByRole('button', { name: '转移到余额' })
  expect(transferBtn).toBeDisabled()
  expect(transferBtn).toHaveAttribute('aria-describedby')
})
