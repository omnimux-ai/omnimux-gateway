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
import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { getSelf } from '@/lib/api'

import { getMonthlyUsageStat } from './api'
import { AffiliateRewardsCard } from './components/affiliate-rewards-card'
import { BalanceAlertCard } from './components/balance-alert-card'
import { BalanceAlertDialog } from './components/dialogs/balance-alert-dialog'
import { BillingHistoryDialog } from './components/dialogs/billing-history-dialog'
import { CreemConfirmDialog } from './components/dialogs/creem-confirm-dialog'
import { PaymentConfirmDialog } from './components/dialogs/payment-confirm-dialog'
import { RedeemCodeDialog } from './components/dialogs/redeem-code-dialog'
import { TransferDialog } from './components/dialogs/transfer-dialog'
import { RechargeFormCard } from './components/recharge-form-card'
import { SocialSeatsCard } from './components/social-seats-card'
import { SubscriptionPlansCard } from './components/subscription-plans-card'
import { WalletStatsCard } from './components/wallet-stats-card'
import { DEFAULT_DISCOUNT_RATE, PAYMENT_TYPES } from './constants'
import {
  useTopupInfo,
  usePayment,
  useAffiliate,
  useRedemption,
  useCreemPayment,
  useWaffoPayment,
  useWaffoPancakePayment,
} from './hooks'
import {
  getDefaultPaymentType,
  getMinTopupAmount,
  dispatchSelectedPayment,
} from './lib'
import type {
  UserWalletData,
  PaymentMethod,
  PresetAmount,
  CreemProduct,
  WaffoPayMethod,
} from './types'

interface WalletProps {
  initialShowHistory?: boolean
}

export function Wallet(props: WalletProps) {
  const { t } = useTranslation()
  const [user, setUser] = useState<UserWalletData | null>(null)
  const [userLoading, setUserLoading] = useState(true)
  const [monthlyUsageQuota, setMonthlyUsageQuota] = useState<number | null>(
    null
  )
  const [monthlyUsageLoading, setMonthlyUsageLoading] = useState(true)
  const [topupAmount, setTopupAmount] = useState(0)
  const [selectedPreset, setSelectedPreset] = useState<number | null>(null)
  const [selectedPaymentMethod, setSelectedPaymentMethod] =
    useState<PaymentMethod>()
  const [pendingWaffoPayment, setPendingWaffoPayment] = useState<{
    method: PaymentMethod
    index: number
  } | null>(null)
  const [paymentLoading, setPaymentLoading] = useState<string | null>(null)
  const [confirmDialogOpen, setConfirmDialogOpen] = useState(false)
  const [transferDialogOpen, setTransferDialogOpen] = useState(false)
  const [billingDialogOpen, setBillingDialogOpen] = useState(false)
  const [redeemDialogOpen, setRedeemDialogOpen] = useState(false)
  const [alertDialogOpen, setAlertDialogOpen] = useState(false)
  const [redemptionCode, setRedemptionCode] = useState('')
  const [creemDialogOpen, setCreemDialogOpen] = useState(false)
  const [selectedCreemProduct, setSelectedCreemProduct] =
    useState<CreemProduct | null>(null)
  const [showSubscriptionPanel, setShowSubscriptionPanel] = useState(true)

  const { status } = useStatus()
  const { currency } = useSystemConfig()
  const { topupInfo, presetAmounts, loading: topupLoading } = useTopupInfo()

  // Display rate for recharge package amounts (system USD → shown unit).
  // CUSTOM uses customCurrencyExchangeRate (e.g. 10 credits per $1), not usdExchangeRate (CNY).
  const effectiveUsdExchangeRate = useMemo(() => {
    const displayType = currency?.quotaDisplayType
    if (displayType === 'USD') return 1
    if (displayType === 'CUSTOM') {
      const customRate = currency?.customCurrencyExchangeRate
      return customRate && customRate > 0 ? customRate : 1
    }
    // CNY / TOKENS fallback: usdExchangeRate (TOKENS path still multiplies for package cards)
    return currency?.usdExchangeRate && currency.usdExchangeRate > 0
      ? currency.usdExchangeRate
      : 1
  }, [
    currency?.quotaDisplayType,
    currency?.usdExchangeRate,
    currency?.customCurrencyExchangeRate,
  ])
  const {
    amount: paymentAmount,
    calculating,
    processing,
    calculatePaymentAmount,
    processPayment,
  } = usePayment()
  const {
    affiliateLink,
    loading: affiliateLoading,
    transferQuota,
    transferring,
  } = useAffiliate()
  const { redeeming, redeemCode } = useRedemption()
  const { processing: creemProcessing, processCreemPayment } = useCreemPayment()
  const { processing: waffoProcessing, processWaffoPayment } = useWaffoPayment()
  const { processing: pancakeProcessing, processWaffoPancakePayment } =
    useWaffoPancakePayment()

  // Fetch and refresh user data
  const fetchUser = useCallback(async () => {
    try {
      setUserLoading(true)
      const response = await getSelf()
      if (response.success && response.data) {
        setUser(response.data as UserWalletData)
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to fetch user data:', error)
    } finally {
      setUserLoading(false)
    }
  }, [])

  const fetchMonthlyUsage = useCallback(async () => {
    try {
      setMonthlyUsageLoading(true)
      const now = new Date()
      const monthStart = Math.floor(
        new Date(now.getFullYear(), now.getMonth(), 1).getTime() / 1000
      )
      const endTimestamp = Math.floor(now.getTime() / 1000)
      const response = await getMonthlyUsageStat(monthStart, endTimestamp)
      if (
        response.success &&
        response.data &&
        typeof response.data.quota === 'number' &&
        Number.isFinite(response.data.quota)
      ) {
        setMonthlyUsageQuota(response.data.quota)
      } else {
        setMonthlyUsageQuota(null)
      }
    } catch {
      setMonthlyUsageQuota(null)
    } finally {
      setMonthlyUsageLoading(false)
    }
  }, [])

  useEffect(() => {
    fetchUser()
    fetchMonthlyUsage()
  }, [fetchUser, fetchMonthlyUsage])

  useEffect(() => {
    if (props.initialShowHistory) {
      setBillingDialogOpen(true)
      window.history.replaceState({}, '', window.location.pathname)
    }
  }, [props.initialShowHistory])

  // Initialize topup amount and default payment method when topup info is loaded
  const topupAmountInitializedRef = useRef(false)
  useEffect(() => {
    if (topupInfo && !topupAmountInitializedRef.current) {
      topupAmountInitializedRef.current = true
      const firstMethod = topupInfo.pay_methods?.[0]
      const minTopup = Math.max(
        firstMethod?.min_topup || 0,
        getMinTopupAmount(topupInfo)
      )
      const defaultPreset =
        presetAmounts.find((preset) => preset.value >= minTopup) ?? null
      const initialAmount = defaultPreset ? defaultPreset.value : minTopup
      setTopupAmount(initialAmount)
      setSelectedPreset(defaultPreset ? defaultPreset.value : null)

      if (firstMethod) {
        setSelectedPaymentMethod(firstMethod)
      }

      // Calculate initial payment amount with default payment type
      const defaultPaymentType =
        firstMethod?.type || getDefaultPaymentType(topupInfo)
      calculatePaymentAmount(initialAmount, defaultPaymentType)
    }
  }, [topupInfo, presetAmounts, calculatePaymentAmount])

  // Get current payment type (selected or default)
  const getCurrentPaymentType = useCallback(() => {
    return selectedPaymentMethod?.type || getDefaultPaymentType(topupInfo)
  }, [selectedPaymentMethod, topupInfo])

  // Handle preset selection
  const handleSelectPreset = (preset: PresetAmount) => {
    setTopupAmount(preset.value)
    setSelectedPreset(preset.value)
    calculatePaymentAmount(preset.value, getCurrentPaymentType())
  }

  // Handle topup amount change
  const handleTopupAmountChange = (amount: number) => {
    setTopupAmount(amount)
    setSelectedPreset(null)
    calculatePaymentAmount(amount, getCurrentPaymentType())
  }

  // Switch the active payment method without launching checkout
  const handlePaymentMethodChange = (method: PaymentMethod) => {
    setSelectedPaymentMethod(method)
    calculatePaymentAmount(topupAmount, method.type)
  }

  // Initiate checkout asynchronously for the selected standard payment method
  const handleDirectPurchase = async () => {
    const activeMethod = selectedPaymentMethod ?? topupInfo?.pay_methods?.[0]
    if (!activeMethod || paymentLoading) return

    const effectiveMinTopup = Math.max(
      activeMethod.min_topup || 0,
      getMinTopupAmount(topupInfo)
    )
    if (topupAmount < effectiveMinTopup) return

    setSelectedPaymentMethod(activeMethod)
    setPaymentLoading(activeMethod.type)

    try {
      const success = await dispatchSelectedPayment(
        activeMethod,
        topupAmount,
        null,
        {
          regular: processPayment,
          waffo: processWaffoPayment,
          waffoPancake: processWaffoPancakePayment,
        }
      )
      if (success) {
        await fetchUser()
      }
    } finally {
      setPaymentLoading(null)
    }
  }

  // Handle Waffo payment confirmation without mutating the standard method bar
  const handlePaymentConfirm = async () => {
    if (!pendingWaffoPayment) return

    const success = await dispatchSelectedPayment(
      pendingWaffoPayment.method,
      topupAmount,
      pendingWaffoPayment.index,
      {
        regular: processPayment,
        waffo: processWaffoPayment,
        waffoPancake: processWaffoPancakePayment,
      }
    )

    if (success) {
      setConfirmDialogOpen(false)
      setPendingWaffoPayment(null)
      await fetchUser()
    }
  }

  // Handle redemption
  const handleRedeem = async (): Promise<boolean> => {
    const success = await redeemCode(redemptionCode)
    if (success) {
      setRedemptionCode('')
      await fetchUser()
    }
    return success
  }

  // Handle transfer
  const handleTransfer = async (amount: number) => {
    const success = await transferQuota(amount)
    if (success) {
      await fetchUser()
    }
    return success
  }

  // Handle Creem product selection
  const handleCreemProductSelect = (product: CreemProduct) => {
    setSelectedCreemProduct(product)
    setCreemDialogOpen(true)
  }

  // Handle Creem payment confirmation
  const handleCreemConfirm = async () => {
    if (!selectedCreemProduct) return

    const success = await processCreemPayment(selectedCreemProduct.productId)
    if (success) {
      setCreemDialogOpen(false)
      setSelectedCreemProduct(null)
      await fetchUser()
    }
  }

  const handleWaffoMethodSelect = async (
    method: WaffoPayMethod,
    index: number
  ) => {
    const loadingKey = `waffo-${index}`
    setPendingWaffoPayment({
      method: {
        name: method.name,
        type: PAYMENT_TYPES.WAFFO,
        icon: method.icon,
      },
      index,
    })
    setPaymentLoading(loadingKey)

    try {
      await calculatePaymentAmount(topupAmount, PAYMENT_TYPES.WAFFO)
      setConfirmDialogOpen(true)
    } finally {
      setPaymentLoading(null)
    }
  }

  const handleConfirmDialogOpenChange = (open: boolean) => {
    setConfirmDialogOpen(open)
    if (!open) {
      setPendingWaffoPayment(null)
      calculatePaymentAmount(topupAmount, getCurrentPaymentType())
    }
  }

  // Get discount rate for current topup amount
  const getDiscountRate = useCallback(() => {
    return topupInfo?.discount?.[topupAmount] || DEFAULT_DISCOUNT_RATE
  }, [topupInfo, topupAmount])

  const handleSubscriptionAvailabilityChange = useCallback(
    (available: boolean) => {
      setShowSubscriptionPanel(available)
    },
    []
  )

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Wallet')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='mx-auto flex w-full max-w-7xl flex-col gap-4 sm:gap-5'>
            <WalletStatsCard
              user={user}
              loading={userLoading}
              monthlyUsageQuota={monthlyUsageQuota}
              monthlyUsageLoading={monthlyUsageLoading}
              onOpenBilling={() => setBillingDialogOpen(true)}
              onOpenRedeem={() => setRedeemDialogOpen(true)}
              redemptionEnabled={topupInfo?.enable_redemption !== false}
            />

            <div className='grid grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_360px]'>
              <div id='wallet-add-funds' className='min-w-0 scroll-mt-4'>
                <RechargeFormCard
                  topupInfo={topupInfo}
                  presetAmounts={presetAmounts}
                  selectedPreset={selectedPreset}
                  onSelectPreset={handleSelectPreset}
                  topupAmount={topupAmount}
                  onTopupAmountChange={handleTopupAmountChange}
                  paymentAmount={paymentAmount}
                  calculating={calculating}
                  selectedPaymentMethod={selectedPaymentMethod}
                  onPaymentMethodChange={handlePaymentMethodChange}
                  onPurchase={handleDirectPurchase}
                  paymentLoading={paymentLoading}
                  loading={topupLoading}
                  priceRatio={(status?.price as number) || 1}
                  usdExchangeRate={effectiveUsdExchangeRate}
                  creemProducts={topupInfo?.creem_products}
                  enableCreemTopup={topupInfo?.enable_creem_topup}
                  onCreemProductSelect={handleCreemProductSelect}
                  enableWaffoTopup={topupInfo?.enable_waffo_topup}
                  waffoPayMethods={topupInfo?.waffo_pay_methods}
                  waffoMinTopup={topupInfo?.waffo_min_topup}
                  onWaffoMethodSelect={handleWaffoMethodSelect}
                  enableWaffoPancakeTopup={
                    topupInfo?.enable_waffo_pancake_topup
                  }
                />
              </div>

              <aside className='flex min-w-0 flex-col gap-4'>
                <AffiliateRewardsCard
                  user={user}
                  affiliateLink={affiliateLink}
                  onTransfer={() => setTransferDialogOpen(true)}
                  complianceConfirmed={
                    topupInfo?.payment_compliance_confirmed !== false
                  }
                  loading={affiliateLoading}
                />
                <BalanceAlertCard
                  userSetting={user?.setting}
                  loading={userLoading}
                  onOpenAlert={() => setAlertDialogOpen(true)}
                />
              </aside>
            </div>

            <SocialSeatsCard />

            {showSubscriptionPanel ? (
              <SubscriptionPlansCard
                topupInfo={topupInfo}
                onAvailabilityChange={handleSubscriptionAvailabilityChange}
                userQuota={user?.quota}
                onPurchaseSuccess={fetchUser}
              />
            ) : null}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <PaymentConfirmDialog
        open={confirmDialogOpen}
        onOpenChange={handleConfirmDialogOpenChange}
        onConfirm={handlePaymentConfirm}
        topupAmount={topupAmount}
        paymentAmount={paymentAmount}
        paymentMethod={pendingWaffoPayment?.method}
        calculating={calculating}
        processing={processing || waffoProcessing || pancakeProcessing}
        discountRate={getDiscountRate()}
        usdExchangeRate={effectiveUsdExchangeRate}
      />

      <TransferDialog
        open={transferDialogOpen}
        onOpenChange={setTransferDialogOpen}
        onConfirm={handleTransfer}
        availableQuota={user?.aff_quota ?? 0}
        transferring={transferring}
      />

      <BillingHistoryDialog
        open={billingDialogOpen}
        onOpenChange={setBillingDialogOpen}
      />

      <CreemConfirmDialog
        open={creemDialogOpen}
        onOpenChange={setCreemDialogOpen}
        onConfirm={handleCreemConfirm}
        product={selectedCreemProduct}
        processing={creemProcessing}
      />

      <RedeemCodeDialog
        open={redeemDialogOpen}
        onOpenChange={setRedeemDialogOpen}
        redemptionCode={redemptionCode}
        onRedemptionCodeChange={setRedemptionCode}
        onRedeem={handleRedeem}
        redeeming={redeeming}
        topupLink={topupInfo?.topup_link}
      />

      <BalanceAlertDialog
        open={alertDialogOpen}
        onOpenChange={setAlertDialogOpen}
        userSetting={user?.setting}
        onSaved={fetchUser}
      />
    </>
  )
}
