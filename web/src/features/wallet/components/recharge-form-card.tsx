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
import { Link } from '@tanstack/react-router'
import { CreditCard, Info, Loader2 } from 'lucide-react'
import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { IconAlipay, IconStripe, IconWeChat } from '@/assets/brand-icons'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  DEFAULT_ESTIMATE_SECONDS,
  REFERENCE_CLIP_CREDITS,
} from '@/features/pricing/lib/video-cost-estimate'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatCurrencyFromUSD,
  formatLocalCurrencyAmount,
  getCurrencyDisplay,
} from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { PAYMENT_ICON_COLORS, PAYMENT_TYPES } from '../constants'
import {
  calculatePresetPricing,
  getMinTopupAmount,
  getPaymentIcon,
} from '../lib'
import type {
  CreemProduct,
  PaymentMethod,
  PresetAmount,
  TopupInfo,
  WaffoPayMethod,
} from '../types'
import { CreemProductsSection } from './creem-products-section'

// fork: pay-as-you-go is the only credit product, so the wallet sells credits
// again. Keep the switch so a future pause stays one-line reversible.
const CREDIT_TOPUP_ENABLED = true
const REFERENCE_CREDITS_PER_SECOND =
  REFERENCE_CLIP_CREDITS / DEFAULT_ESTIMATE_SECONDS

function formatPayAmount(amount: number): string {
  return formatLocalCurrencyAmount(amount, {
    abbreviate: false,
    digitsLarge: 2,
    digitsSmall: 2,
  })
}

function formatCreditAmount(amountUSD: number, locale?: string): string {
  const { meta } = getCurrencyDisplay()
  if (meta.kind === 'custom') {
    const numberOnly = formatCurrencyFromUSD(amountUSD, {
      abbreviate: false,
      digitsLarge: 0,
      digitsSmall: 2,
      showSymbol: false,
      locale,
    })
    return `${numberOnly} ${meta.symbol}`
  }
  return formatCurrencyFromUSD(amountUSD, {
    abbreviate: false,
    digitsLarge: 0,
    digitsSmall: 2,
    locale,
  })
}

function formatBuyButtonAmount(
  amountUSD: number,
  locale: string | undefined
): string {
  return formatCreditAmount(amountUSD, locale)
}

interface RechargeFormCardProps {
  topupInfo: TopupInfo | null
  presetAmounts: PresetAmount[]
  selectedPreset: number | null
  onSelectPreset: (preset: PresetAmount) => void
  topupAmount: number
  onTopupAmountChange: (amount: number) => void
  paymentAmount: number
  calculating: boolean
  selectedPaymentMethod?: PaymentMethod
  onPaymentMethodChange?: (method: PaymentMethod) => void
  onPurchase?: () => void
  paymentLoading: string | null
  loading?: boolean
  priceRatio?: number
  usdExchangeRate?: number
  creemProducts?: CreemProduct[]
  enableCreemTopup?: boolean
  onCreemProductSelect?: (product: CreemProduct) => void
  enableWaffoTopup?: boolean
  waffoPayMethods?: WaffoPayMethod[]
  waffoMinTopup?: number
  onWaffoMethodSelect?: (method: WaffoPayMethod, index: number) => void
  enableWaffoPancakeTopup?: boolean
}

export function RechargeFormCard(props: RechargeFormCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const priceRatio = props.priceRatio ?? 1
  const usdExchangeRate = props.usdExchangeRate ?? 1
  const [localCustomAmount, setLocalCustomAmount] = useState(() =>
    props.selectedPreset === null && props.topupAmount > 0
      ? String(props.topupAmount)
      : ''
  )
  const customInputRef = useRef<HTMLInputElement | null>(null)
  const pendingInitialCustomSyncRef = useRef(Boolean(props.loading))
  const suppressNextFocusSelectRef = useRef(false)
  const buyDisabledDescId = useId()

  useEffect(() => {
    if (props.loading) {
      pendingInitialCustomSyncRef.current = true
      return
    }
    if (props.selectedPreset !== null) {
      pendingInitialCustomSyncRef.current = false
      setLocalCustomAmount('')
      return
    }
    if (pendingInitialCustomSyncRef.current && props.topupAmount > 0) {
      pendingInitialCustomSyncRef.current = false
      setLocalCustomAmount(String(props.topupAmount))
    }
  }, [props.loading, props.selectedPreset, props.topupAmount])

  const handleCustomSelect = (focusInput = false) => {
    if (focusInput === false && suppressNextFocusSelectRef.current) {
      suppressNextFocusSelectRef.current = false
      return
    }
    pendingInitialCustomSyncRef.current = false
    if (props.selectedPreset !== null) {
      const numValue = Number.parseInt(localCustomAmount, 10)
      props.onTopupAmountChange(
        Number.isFinite(numValue) && numValue >= 0 ? numValue : 0
      )
    }
    if (focusInput && document.activeElement !== customInputRef.current) {
      suppressNextFocusSelectRef.current = true
      customInputRef.current?.focus()
      suppressNextFocusSelectRef.current = false
    }
  }

  const handleRadioValueChange = (value: unknown) => {
    if (typeof value !== 'string') return
    if (value === 'custom') {
      handleCustomSelect(false)
      return
    }
    const matched = props.presetAmounts.find(
      (preset) => String(preset.value) === value
    )
    if (matched) {
      props.onSelectPreset(matched)
    }
  }

  const handleAmountChange = (value: string) => {
    pendingInitialCustomSyncRef.current = false
    setLocalCustomAmount(value)
    const numValue = Number.parseInt(value, 10) || 0
    if (numValue >= 0) {
      props.onTopupAmountChange(numValue)
    }
  }

  const hasConfigurableTopup =
    props.topupInfo?.enable_online_topup ||
    props.topupInfo?.enable_stripe_topup ||
    props.enableWaffoTopup ||
    props.enableWaffoPancakeTopup
  const hasAnyTopup = hasConfigurableTopup || props.enableCreemTopup
  const payMethods = props.topupInfo?.pay_methods ?? []
  const hasStandardPaymentMethods = payMethods.length > 0
  const hasWaffoPaymentMethods =
    Array.isArray(props.waffoPayMethods) && props.waffoPayMethods.length > 0
  const minTopup = getMinTopupAmount(props.topupInfo)
  const stripeCnWallets = Boolean(props.topupInfo?.stripe_cn_wallets)
  const activeMethod = props.selectedPaymentMethod ?? payMethods[0]
  const isStripeCnMethod = (method: PaymentMethod) =>
    method.type === PAYMENT_TYPES.STRIPE && stripeCnWallets
  const effectiveMinTopup = Math.max(activeMethod?.min_topup || 0, minTopup)
  const belowMinAmount =
    Boolean(activeMethod) && effectiveMinTopup > props.topupAmount
  const buyDisabled =
    !activeMethod || belowMinAmount || Boolean(props.paymentLoading)
  const buyDisabledReason = belowMinAmount
    ? t('Minimum topup amount: {{amount}}', { amount: effectiveMinTopup })
    : undefined
  const buyAmountLabel = formatBuyButtonAmount(
    Math.max(0, props.topupAmount),
    locale
  )
  const isCustomSelected = props.selectedPreset === null
  const isCustomMode = getCurrencyDisplay().meta.kind === 'custom'
  const customPlaceholder = String(effectiveMinTopup)

  const renderEstimateText = (amountUsd: number): string | null => {
    if (!isCustomMode) return null
    const credits = amountUsd * usdExchangeRate
    if (credits <= 0) return null
    const clips = Math.floor(credits / REFERENCE_CLIP_CREDITS)
    if (clips >= 1) {
      return t('About {{count}} 15s Seedance 2.5 videos', {
        count: formatNumber(clips, locale),
      })
    }
    const seconds = Math.floor(credits / REFERENCE_CREDITS_PER_SECOND)
    if (seconds >= 1) {
      return t('About {{seconds}}s of Seedance 2.5 video', {
        seconds: formatNumber(seconds, locale),
      })
    }
    return null
  }

  const renderMethodContent = (method: PaymentMethod) => {
    if (isStripeCnMethod(method)) {
      return (
        <span
          role='img'
          className='inline-flex items-center gap-1.5'
          aria-label={t('WeChat Pay / Alipay')}
        >
          <IconWeChat
            className='size-4'
            style={{ color: PAYMENT_ICON_COLORS[PAYMENT_TYPES.WECHAT] }}
            aria-hidden='true'
          />
          <span
            className='text-muted-foreground text-xs font-normal'
            aria-hidden='true'
          >
            {t('or')}
          </span>
          <IconAlipay
            className='size-4'
            style={{ color: PAYMENT_ICON_COLORS[PAYMENT_TYPES.ALIPAY] }}
            aria-hidden='true'
          />
        </span>
      )
    }
    return (
      <span className='inline-flex min-w-0 items-center gap-2'>
        <span aria-hidden='true' className='inline-flex shrink-0'>
          {getPaymentIcon(method.type, 'size-4', method.icon, method.name)}
        </span>
        <span className='truncate'>{method.name}</span>
      </span>
    )
  }

  if (props.loading) {
    return (
      <Card data-card-hover='false' className='gap-4 rounded-2xl p-4 sm:p-5'>
        <Skeleton className='h-5 w-28' />
        <div className='divide-y rounded-2xl border'>
          {['r1', 'r2', 'r3', 'r4', 'r5', 'r6', 'custom'].map((key) => (
            <div key={key} className='flex items-center justify-between p-4'>
              <Skeleton className='h-5 w-28' />
              <Skeleton className='h-4 w-20' />
              <Skeleton className='hidden h-4 w-44 sm:block' />
            </div>
          ))}
        </div>
        <div className='flex items-center justify-between pt-1'>
          <Skeleton className='h-10 w-36 rounded-lg' />
          <Skeleton className='h-10 w-40 rounded-lg' />
        </div>
      </Card>
    )
  }

  let customReadout: React.ReactNode = (
    <span className='text-muted-foreground text-[13px] whitespace-nowrap'>
      {t('Auto-calculated')}
    </span>
  )
  if (isCustomSelected && localCustomAmount.trim() !== '') {
    if (props.calculating) {
      customReadout = <Skeleton className='h-4 w-16' />
    } else if (belowMinAmount) {
      customReadout = (
        <span className='text-destructive text-[13px] whitespace-nowrap'>
          {t('Min {{amount}}', {
            amount: String(effectiveMinTopup),
          })}
        </span>
      )
    } else if (props.topupAmount > 0) {
      customReadout = (
        <div className='flex flex-col items-end leading-tight'>
          <span className='text-foreground text-[13px] font-medium whitespace-nowrap tabular-nums'>
            {formatCreditAmount(props.topupAmount, locale)}
          </span>
          {props.paymentAmount > 0 ? (
            <span className='text-muted-foreground font-mono text-xs whitespace-nowrap tabular-nums'>
              {formatPayAmount(props.paymentAmount)}
            </span>
          ) : null}
        </div>
      )
    }
  }

  return (
    <Card data-card-hover='false' className='gap-5 rounded-2xl p-4 sm:p-5'>
      <h2 className='text-foreground text-base font-semibold'>
        {t('Select an amount')}
      </h2>

      {CREDIT_TOPUP_ENABLED && hasAnyTopup ? (
        <div className='space-y-5'>
          {hasConfigurableTopup ? (
            <>
              <RadioGroup
                aria-label={t('Select an amount')}
                value={
                  props.selectedPreset === null
                    ? 'custom'
                    : String(props.selectedPreset)
                }
                onValueChange={handleRadioValueChange}
                className='bg-background/60 gap-0 divide-y overflow-hidden rounded-2xl border'
              >
                {props.presetAmounts.map((preset) => {
                  const discount =
                    preset.discount ||
                    props.topupInfo?.discount?.[preset.value] ||
                    1.0
                  const {
                    originalPrice,
                    actualPrice,
                    savedAmount,
                    hasDiscount,
                  } = calculatePresetPricing(
                    preset.value,
                    priceRatio,
                    discount,
                    usdExchangeRate
                  )
                  const isSelected = props.selectedPreset === preset.value
                  const creditLabel = formatCreditAmount(preset.value, locale)
                  const payLabel = formatPayAmount(actualPrice)
                  const offPercent = hasDiscount
                    ? Math.round((1 - discount) * 100)
                    : 0
                  const estimateText = renderEstimateText(preset.value)
                  const radioId = `wallet-preset-${preset.value}`

                  return (
                    <div
                      key={preset.value}
                      onClick={(e) => {
                        if (
                          e.target instanceof Element &&
                          e.target.closest(
                            '[data-slot="radio-group-item"], input[type="radio"]'
                          )
                        ) {
                          return
                        }
                        props.onSelectPreset(preset)
                      }}
                      className={cn(
                        'hover:bg-foreground/[0.04] relative grid cursor-pointer grid-cols-[minmax(0,1fr)_auto_28px] items-center gap-x-2 gap-y-1 px-4 py-3 transition-colors first:rounded-t-2xl last:rounded-b-2xl sm:grid-cols-[minmax(140px,1.1fr)_minmax(100px,0.85fr)_minmax(0,1.65fr)_32px] sm:gap-3 sm:px-5 sm:py-4',
                        isSelected && 'bg-foreground/[0.04]'
                      )}
                    >
                      {isSelected ? (
                        <span
                          aria-hidden='true'
                          className='bg-foreground absolute inset-y-0 left-0 w-[3px]'
                        />
                      ) : null}

                      <div className='col-start-1 row-start-1 flex min-w-0 items-center gap-3'>
                        <RadioGroupItem
                          id={radioId}
                          value={String(preset.value)}
                          aria-label={`${payLabel} ${creditLabel}`}
                          onClick={(e) => e.stopPropagation()}
                          className='data-checked:border-foreground data-checked:bg-foreground data-checked:text-background dark:data-checked:bg-foreground border-muted-foreground/50'
                        />
                        <div className='flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5'>
                          <span className='text-foreground font-mono text-base font-semibold tabular-nums'>
                            {payLabel}
                          </span>
                          {hasDiscount && offPercent > 0 ? (
                            <span className='text-success text-xs font-semibold whitespace-nowrap'>
                              {t('Save {{off}}%', { off: offPercent })}
                            </span>
                          ) : null}
                        </div>
                      </div>

                      <div className='text-foreground col-start-2 row-start-1 text-right text-[13px] font-medium whitespace-nowrap tabular-nums sm:text-left sm:text-sm'>
                        {creditLabel}
                      </div>

                      <div className='text-muted-foreground col-span-2 col-start-1 row-start-2 truncate pl-7 text-xs sm:col-span-1 sm:col-start-3 sm:row-start-1 sm:pl-0 sm:text-[13px]'>
                        {estimateText}
                      </div>

                      <div
                        className='col-start-3 row-span-2 row-start-1 flex justify-end self-center sm:col-start-4 sm:row-span-1'
                        onClick={(e) => e.stopPropagation()}
                        onKeyDown={(e) => e.stopPropagation()}
                      >
                        <Popover>
                          <PopoverTrigger
                            render={
                              <Button
                                type='button'
                                variant='ghost'
                                size='icon-sm'
                                aria-label={t('View calculation details')}
                                className='text-muted-foreground hover:text-foreground rounded-full'
                              >
                                <Info className='size-4' aria-hidden='true' />
                              </Button>
                            }
                          />
                          <PopoverContent
                            align='end'
                            side='top'
                            className='w-64 gap-2 rounded-xl p-3 text-xs'
                          >
                            <div className='flex items-center justify-between gap-2'>
                              <span className='text-muted-foreground'>
                                {t('Face value')}
                              </span>
                              <span className='font-mono font-semibold tabular-nums'>
                                {formatPayAmount(originalPrice)}
                              </span>
                            </div>
                            <div className='flex items-center justify-between gap-2'>
                              <span className='text-muted-foreground'>
                                {t('Discount savings')}
                              </span>
                              <span
                                className={cn(
                                  'font-mono font-semibold tabular-nums',
                                  hasDiscount &&
                                    savedAmount > 0 &&
                                    'text-success'
                                )}
                              >
                                {hasDiscount && savedAmount > 0
                                  ? `-${formatPayAmount(savedAmount)}`
                                  : t('No discount')}
                              </span>
                            </div>
                            <div className='flex items-center justify-between gap-2'>
                              <span className='text-muted-foreground'>
                                {t('Credits received')}
                              </span>
                              <span className='font-mono font-semibold tabular-nums'>
                                {creditLabel}
                              </span>
                            </div>
                            {estimateText ? (
                              <p className='text-muted-foreground border-t pt-2 leading-relaxed'>
                                {t(
                                  'Estimates use Seedance 2.5 (120 credits per 15s clip). Actual charges follow task records.'
                                )}
                              </p>
                            ) : null}
                          </PopoverContent>
                        </Popover>
                      </div>
                    </div>
                  )
                })}

                <div
                  onClick={(e) => {
                    if (
                      e.target instanceof Element &&
                      e.target.closest(
                        '[data-slot="radio-group-item"], input[type="radio"]'
                      )
                    ) {
                      return
                    }
                    handleCustomSelect(true)
                  }}
                  className={cn(
                    'hover:bg-foreground/[0.04] relative grid cursor-pointer grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-2 first:rounded-t-2xl last:rounded-b-2xl px-4 py-3 transition-colors sm:grid-cols-[minmax(140px,1.1fr)_minmax(0,1.9fr)_minmax(84px,auto)] sm:gap-3 sm:px-5 sm:py-4',
                    isCustomSelected && 'bg-foreground/[0.04]'
                  )}
                >
                  {isCustomSelected ? (
                    <span
                      aria-hidden='true'
                      className='bg-foreground absolute inset-y-0 left-0 w-[3px] rounded-bl-2xl'
                    />
                  ) : null}

                  <div className='col-start-1 row-start-1 flex min-w-0 items-center gap-3'>
                    <RadioGroupItem
                      id='wallet-preset-custom'
                      value='custom'
                      aria-label={t('Custom Amount')}
                      onClick={(e) => e.stopPropagation()}
                      className='data-checked:border-foreground data-checked:bg-foreground data-checked:text-background dark:data-checked:bg-foreground border-muted-foreground/50'
                    />
                    <Label
                      htmlFor='topup-amount'
                      className='text-foreground cursor-pointer text-sm font-medium whitespace-nowrap'
                    >
                      {t('Custom Amount')}
                    </Label>
                  </div>

                  <div
                    className='col-span-2 col-start-1 row-start-2 sm:col-span-1 sm:col-start-2 sm:row-start-1'
                    onClick={(e) => e.stopPropagation()}
                    onKeyDown={(e) => e.stopPropagation()}
                  >
                    <Input
                      ref={customInputRef}
                      id='topup-amount'
                      type='number'
                      value={localCustomAmount}
                      onFocus={() => handleCustomSelect(false)}
                      onChange={(e) => handleAmountChange(e.target.value)}
                      min={effectiveMinTopup}
                      placeholder={t('Min {{amount}}', {
                        amount: customPlaceholder,
                      })}
                      aria-invalid={
                        isCustomSelected &&
                        localCustomAmount.trim() !== '' &&
                        belowMinAmount
                      }
                      className='bg-card h-10 font-mono text-sm'
                    />
                  </div>

                  <div className='col-start-2 row-start-1 flex justify-end sm:col-start-3'>
                    {customReadout}
                  </div>
                </div>
              </RadioGroup>

              <div className='space-y-2.5'>
                <Label className='text-muted-foreground text-xs font-medium'>
                  {t('Payment Method')}
                </Label>
                {hasStandardPaymentMethods && activeMethod ? (
                  <div className='flex flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between'>
                    <div className='flex flex-wrap items-center gap-3'>
                      {payMethods.length === 1 ? (
                        <div className='bg-background/60 inline-flex h-10 items-center gap-2 rounded-lg border px-3.5 text-sm font-medium'>
                          {renderMethodContent(activeMethod)}
                        </div>
                      ) : (
                        <Select
                          value={activeMethod.type}
                          onValueChange={(value) => {
                            const next = payMethods.find(
                              (method) => method.type === value
                            )
                            if (next) {
                              props.onPaymentMethodChange?.(next)
                            }
                          }}
                        >
                          <SelectTrigger
                            aria-label={t('Payment Method')}
                            className='h-10 min-w-40 px-3.5 text-sm data-[size=default]:h-10'
                          >
                            <SelectValue>
                              {renderMethodContent(activeMethod)}
                            </SelectValue>
                          </SelectTrigger>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              {payMethods.map((method) => (
                                <SelectItem
                                  key={method.type}
                                  value={method.type}
                                >
                                  {renderMethodContent(method)}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      )}

                      {isStripeCnMethod(activeMethod) ? (
                        <span
                          className='text-muted-foreground inline-flex items-center gap-1.5 text-xs'
                          title={t(
                            'Stripe Checkout also supports cards and Apple Pay'
                          )}
                        >
                          <IconStripe
                            className='size-3.5'
                            style={{
                              color: PAYMENT_ICON_COLORS[PAYMENT_TYPES.STRIPE],
                            }}
                            aria-hidden='true'
                          />
                          <CreditCard className='size-3.5' aria-hidden='true' />
                          <span>{t('More')}</span>
                        </span>
                      ) : null}
                    </div>

                    {(() => {
                      const isDirectBuyLoading =
                        props.paymentLoading === activeMethod.type
                      const buyButton = (
                        <Button
                          type='button'
                          onClick={() => props.onPurchase?.()}
                          disabled={buyDisabled}
                          title={buyDisabledReason}
                          aria-describedby={
                            buyDisabledReason ? buyDisabledDescId : undefined
                          }
                          aria-busy={isDirectBuyLoading}
                          className='bg-foreground text-background hover:bg-foreground/90 h-10 w-full rounded-lg px-6 font-semibold sm:w-auto sm:min-w-44'
                        >
                          {isDirectBuyLoading ? (
                            <>
                              <Loader2
                                className='mr-2 size-4 animate-spin'
                                aria-hidden='true'
                              />
                              {t('Opening checkout…')}
                            </>
                          ) : (
                            t('Buy ({{amount}})', { amount: buyAmountLabel })
                          )}
                        </Button>
                      )

                      return buyDisabledReason ? (
                        <TooltipProvider>
                          <span id={buyDisabledDescId} className='sr-only'>
                            {buyDisabledReason}
                          </span>
                          <Tooltip>
                            <TooltipTrigger
                              render={
                                <span
                                  className='inline-flex w-full sm:w-auto'
                                  tabIndex={0}
                                >
                                  {buyButton}
                                </span>
                              }
                            />
                            <TooltipContent>{buyDisabledReason}</TooltipContent>
                          </Tooltip>
                        </TooltipProvider>
                      ) : (
                        buyButton
                      )
                    })()}
                  </div>
                ) : null}
                {!hasStandardPaymentMethods && !hasWaffoPaymentMethods ? (
                  <Alert>
                    <AlertDescription>
                      {t(
                        'No payment methods available. Please contact administrator.'
                      )}
                    </AlertDescription>
                  </Alert>
                ) : null}
              </div>

              {props.enableWaffoTopup &&
              hasWaffoPaymentMethods &&
              props.onWaffoMethodSelect ? (
                <div className='space-y-2.5 border-t pt-4'>
                  <Label className='text-muted-foreground text-xs font-medium'>
                    {t('Waffo Payment')}
                  </Label>
                  <div className='grid grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-3'>
                    {props.waffoPayMethods?.map((method, index) => {
                      const loadingKey = `waffo-${index}`
                      const methodKey = `${method.payMethodType ?? 'unknown'}-${method.payMethodName ?? method.name}`
                      const waffoMin = props.waffoMinTopup || 0
                      const belowMin = waffoMin > props.topupAmount
                      const disabledReason = belowMin
                        ? t('Minimum topup amount: {{amount}}', {
                            amount: waffoMin,
                          })
                        : undefined
                      const disabledLabel = belowMin
                        ? `${t('Minimum:')} ${waffoMin}`
                        : undefined

                      let methodIcon = getPaymentIcon('waffo')
                      if (props.paymentLoading === loadingKey) {
                        methodIcon = (
                          <Loader2
                            className='size-4 animate-spin'
                            aria-hidden='true'
                          />
                        )
                      } else if (method.icon) {
                        methodIcon = (
                          <img
                            src={method.icon}
                            alt={method.name}
                            className='size-4 object-contain'
                          />
                        )
                      }

                      const button = (
                        <Button
                          key={methodKey}
                          variant='outline'
                          onClick={() =>
                            props.onWaffoMethodSelect?.(method, index)
                          }
                          disabled={belowMin || Boolean(props.paymentLoading)}
                          title={disabledReason}
                          aria-label={
                            disabledReason
                              ? `${method.name}. ${disabledReason}`
                              : method.name
                          }
                          className='min-h-14 min-w-0 justify-start gap-2 rounded-lg px-3 py-2 text-left'
                        >
                          {methodIcon}
                          <span className='flex min-w-0 flex-col items-start gap-0.5'>
                            <span className='max-w-full truncate'>
                              {method.name}
                            </span>
                            {disabledLabel ? (
                              <span className='text-muted-foreground max-w-full truncate text-[11px] leading-4 font-normal'>
                                {disabledLabel}
                              </span>
                            ) : null}
                          </span>
                        </Button>
                      )

                      return belowMin ? (
                        <TooltipProvider key={methodKey}>
                          <Tooltip>
                            <TooltipTrigger render={button} />
                            <TooltipContent>{disabledReason}</TooltipContent>
                          </Tooltip>
                        </TooltipProvider>
                      ) : (
                        button
                      )
                    })}
                  </div>
                </div>
              ) : null}

              <p className='text-muted-foreground text-center text-xs'>
                {t('By paying, you agree to the')}{' '}
                <Link
                  to='/refunds'
                  className='text-foreground/80 hover:text-foreground underline underline-offset-4'
                >
                  {t('Refund Policy')}
                </Link>{' '}
                {t('and')}{' '}
                <Link
                  to='/terms'
                  className='text-foreground/80 hover:text-foreground underline underline-offset-4'
                >
                  {t('Terms of Service')}
                </Link>
              </p>
            </>
          ) : null}
        </div>
      ) : (
        <Alert>
          <AlertDescription>
            {t(
              'Online topup is not enabled. Please use redemption code or contact administrator.'
            )}
          </AlertDescription>
        </Alert>
      )}

      {CREDIT_TOPUP_ENABLED &&
      props.enableCreemTopup &&
      Array.isArray(props.creemProducts) &&
      props.creemProducts.length > 0 &&
      props.onCreemProductSelect ? (
        <div className='space-y-2.5 border-t pt-4'>
          <Label className='text-muted-foreground text-xs font-medium'>
            {t('Creem Payment')}
          </Label>
          <CreemProductsSection
            products={props.creemProducts}
            onProductSelect={props.onCreemProductSelect}
          />
        </div>
      ) : null}
    </Card>
  )
}
