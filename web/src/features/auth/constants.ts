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
import { z } from 'zod'

import { accountPasswordSchema } from '@/lib/password-policy'

// ============================================================================
// Form Schemas
// ============================================================================

export const loginFormSchema = z.object({
  username: z.string().min(1, 'Please enter your username or email'),
  password: z.string().min(1, 'Please enter your password'),
})

export const registerFormSchema = z.object({
  email: z
    .string()
    .min(1, 'Please enter your email')
    .email('Please enter a valid email address'),
  password: accountPasswordSchema,
})

export const forgotPasswordFormSchema = z.object({
  email: z.string().email({
    message: 'Please enter a valid email address',
  }),
})

export const otpFormSchema = z.object({
  otp: z.string().min(1, 'Please enter a code.'),
})

// ============================================================================
// Validation Constants
// ============================================================================

export const PASSWORD_MIN_LENGTH = 8
export const PASSWORD_MAX_LENGTH = 20
export const OTP_LENGTH = 6
export const BACKUP_CODE_LENGTH = 9 // XXXX-XXXX format
export const BACKUP_CODE_REGEX = /^[A-Z0-9]{4}-[A-Z0-9]{4}$/i
export const OTP_REGEX = /^\d{6}$/
export const CN_MOBILE_REGEX = /^1[3-9]\d{9}$/

// ============================================================================
// Countdown Constants
// ============================================================================

export const EMAIL_VERIFICATION_COUNTDOWN = 30 // seconds
export const SMS_VERIFICATION_COUNTDOWN = 60 // seconds
export const PASSWORD_RESET_COUNTDOWN = 30 // seconds

// ============================================================================
// OAuth Constants
// ============================================================================

export const OAUTH_POPUP_CALLBACK_MESSAGE = 'oauth:popup:callback'
export const OAUTH_POPUP_RESULT_MESSAGE = 'oauth:popup:result'
export const TELEGRAM_BIND_RESULT_MESSAGE = 'telegram:binding:result'

// ============================================================================
// Shared Mobile Auth Surface Styles (DESIGN.md v2.3.0 tokens)
// ============================================================================

export const AUTH_PRIMARY_BUTTON_CLASS =
  'h-12 w-full justify-center gap-2 rounded-full bg-foreground text-background hover:bg-foreground/90 text-sm font-semibold'

export const AUTH_SECONDARY_BUTTON_CLASS =
  'h-11 w-full justify-center gap-2 rounded-full border-border bg-transparent text-foreground hover:bg-muted/60 text-sm font-medium'

export const AUTH_INPUT_CLASS =
  'h-12 rounded-(--radius-card) border-border/80 bg-card px-4 text-base sm:text-sm'

export const AUTH_SMS_PHONE_INPUT_CLASS =
  'h-12 rounded-(--radius-card) border-border/80 bg-card ps-[72px] pe-4 text-base tabular-nums sm:text-sm'

export const AUTH_SMS_CODE_INPUT_CLASS =
  'h-12 rounded-(--radius-card) border-border/80 bg-card ps-4 pe-28 text-base tabular-nums sm:text-sm'

export const AUTH_PASSWORD_INPUT_CLASS =
  'h-12 rounded-(--radius-card) border-border/80 bg-card ps-4 pe-12 text-base sm:text-sm'

export const AUTH_PASSWORD_TOGGLE_CLASS =
  'end-1 size-11 rounded-(--radius-chip)'
