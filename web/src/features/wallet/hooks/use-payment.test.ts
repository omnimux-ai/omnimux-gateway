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
import { act, render, renderHook, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { createElement } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { SubscriptionPurchaseDialog } from '@/features/subscriptions/components/dialogs/subscription-purchase-dialog'
import type { PlanRecord } from '@/features/subscriptions/types'
import en from '@/i18n/locales/en.json'
import { api } from '@/lib/api'

import { PAYMENT_TYPES } from '../constants'
import { useCreemPayment } from './use-creem-payment'
import { requestPaymentAmount, usePayment } from './use-payment'
import { useWaffoPancakePayment } from './use-waffo-pancake-payment'
import { useWaffoPayment } from './use-waffo-payment'

describe('payment amount routing', () => {
  test('uses the dedicated Waffo amount calculator', async () => {
    const calls: string[] = []
    const amount = await requestPaymentAmount(120, PAYMENT_TYPES.WAFFO, {
      regular: async () => {
        calls.push('regular')
        return { success: true, data: '1' }
      },
      stripe: async () => {
        calls.push('stripe')
        return { success: true, data: '2' }
      },
      waffo: async (request) => {
        calls.push(`waffo:${request.amount}`)
        return { success: true, data: '18.75' }
      },
      waffoPancake: async () => {
        calls.push('pancake')
        return { success: true, data: '4' }
      },
    })

    expect(amount).toBe(18.75)
    expect(calls).toEqual(['waffo:120'])
  })
})

describe('same-tab async payment redirects', () => {
  const originalLocation = window.location
  let mockLocation: { href: string }
  let openSpy: ReturnType<typeof vi.spyOn>
  let errorToastSpy: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    mockLocation = { href: 'https://app.omnimux.test/wallet' }
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: mockLocation,
    })
    openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
    vi.spyOn(toast, 'success').mockImplementation(() => '')
    errorToastSpy = vi.spyOn(toast, 'error').mockImplementation(() => '')
  })

  afterEach(() => {
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: originalLocation,
    })
  })

  test('redirects Stripe, Creem, Waffo, and Waffo Pancake wallet hooks in the current tab', async () => {
    const postSpy = vi.spyOn(api, 'post')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { pay_link: 'https://checkout.stripe.test/wallet' },
      },
    })
    const stripeHook = renderHook(() => usePayment())
    let ok = await act(() =>
      stripeHook.result.current.processPayment(25, PAYMENT_TYPES.STRIPE)
    )
    expect(ok).toBe(true)
    expect(mockLocation.href).toBe('https://checkout.stripe.test/wallet')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { checkout_url: 'https://creem.test/checkout' },
      },
    })
    const creemHook = renderHook(() => useCreemPayment())
    ok = await act(() =>
      creemHook.result.current.processCreemPayment('prod_creem_1')
    )
    expect(ok).toBe(true)
    expect(mockLocation.href).toBe('https://creem.test/checkout')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { payment_url: 'https://waffo.test/pay' },
      },
    })
    const waffoHook = renderHook(() => useWaffoPayment())
    ok = await act(() => waffoHook.result.current.processWaffoPayment(50, 0))
    expect(ok).toBe(true)
    expect(mockLocation.href).toBe('https://waffo.test/pay')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { checkout_url: 'https://pancake.test/pay' },
      },
    })
    const pancakeHook = renderHook(() => useWaffoPancakePayment())
    ok = await act(() =>
      pancakeHook.result.current.processWaffoPancakePayment(80)
    )
    expect(ok).toBe(true)
    expect(mockLocation.href).toBe('https://pancake.test/pay')

    expect(openSpy).not.toHaveBeenCalled()
    expect(errorToastSpy).not.toHaveBeenCalled()
  })

  test('rejects unsafe redirect URLs across wallet payment hooks', async () => {
    const postSpy = vi.spyOn(api, 'post')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { pay_link: 'javascript:alert(1)' },
      },
    })
    const stripeHook = renderHook(() => usePayment())
    expect(
      await act(() =>
        stripeHook.result.current.processPayment(25, PAYMENT_TYPES.STRIPE)
      )
    ).toBe(false)

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { checkout_url: 'javascript:alert(1)' },
      },
    })
    const creemHook = renderHook(() => useCreemPayment())
    expect(
      await act(() =>
        creemHook.result.current.processCreemPayment('prod_creem_1')
      )
    ).toBe(false)

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { payment_url: 'javascript:alert(1)' },
      },
    })
    const waffoHook = renderHook(() => useWaffoPayment())
    expect(
      await act(() => waffoHook.result.current.processWaffoPayment(50, 0))
    ).toBe(false)

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { checkout_url: 'javascript:alert(1)' },
      },
    })
    const pancakeHook = renderHook(() => useWaffoPancakePayment())
    expect(
      await act(() => pancakeHook.result.current.processWaffoPancakePayment(80))
    ).toBe(false)

    expect(mockLocation.href).toBe('https://app.omnimux.test/wallet')
    expect(openSpy).not.toHaveBeenCalled()
    expect(errorToastSpy).toHaveBeenCalledTimes(4)
  })

  test('redirects Stripe, Creem, and Waffo Pancake subscription checkouts in the current tab and rejects unsafe URLs', async () => {
    const i18n = createInstance()
    await i18n.use(initReactI18next).init({
      lng: 'en',
      fallbackLng: false,
      nsSeparator: false,
      resources: { en },
      interpolation: { escapeValue: false },
    })

    const plan: PlanRecord = {
      plan: {
        id: 7,
        title: 'Pro Plan',
        price_amount: 19,
        currency: 'USD',
        duration_unit: 'month',
        duration_value: 1,
        quota_reset_period: 'monthly',
        enabled: true,
        sort_order: 1,
        allow_balance_pay: true,
        allow_wallet_overflow: true,
        max_purchase_per_user: 0,
        total_amount: 500_000,
        stripe_price_id: 'price_123',
        creem_product_id: 'prod_123',
        waffo_pancake_product_id: 'wp_123',
      },
    }

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const onOpenChange = vi.fn()

    render(
      createElement(
        QueryClientProvider,
        { client: queryClient },
        createElement(
          I18nextProvider,
          { i18n },
          createElement(SubscriptionPurchaseDialog, {
            open: true,
            onOpenChange,
            plan,
            enableStripe: true,
            enableCreem: true,
            enableWaffoPancake: true,
            userQuota: 0,
          })
        )
      )
    )

    const user = userEvent.setup()
    const postSpy = vi.spyOn(api, 'post')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { pay_link: 'https://checkout.stripe.test/sub' },
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Stripe' }))
    expect(mockLocation.href).toBe('https://checkout.stripe.test/sub')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { checkout_url: 'https://creem.test/sub' },
      },
    })
    await user.click(screen.getByRole('button', { name: 'Creem' }))
    expect(mockLocation.href).toBe('https://creem.test/sub')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { checkout_url: 'https://pancake.test/sub' },
      },
    })
    await user.click(screen.getByRole('button', { name: 'Waffo Pancake' }))
    expect(mockLocation.href).toBe('https://pancake.test/sub')

    postSpy.mockResolvedValueOnce({
      data: {
        success: true,
        message: 'success',
        data: { pay_link: 'javascript:alert(1)' },
      },
    })
    await user.click(screen.getByRole('button', { name: 'Stripe' }))
    expect(mockLocation.href).toBe('https://pancake.test/sub')
    expect(errorToastSpy).toHaveBeenCalledWith('Invalid payment redirect URL')

    expect(openSpy).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalled()
  })
})
