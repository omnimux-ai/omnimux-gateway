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
import type { SystemStatus } from '../types'

export interface WebAuthCapabilities {
  passwordLoginEnabled: boolean
  passwordRegisterEnabled: boolean
  smsAuthEnabled: boolean
  wechatOpenWebEnabled: boolean
  isUnifiedPasswordlessMode: boolean
}

export function resolveWebAuthCapabilities(
  status: SystemStatus | null | undefined
): WebAuthCapabilities {
  const passwordLoginEnabled =
    (status?.password_login_enabled ??
      status?.data?.password_login_enabled ??
      true) !== false
  const passwordRegisterEnabled =
    (status?.password_register_enabled ??
      status?.data?.password_register_enabled ??
      true) !== false
  const smsAuthEnabled = Boolean(
    status?.sms_auth_enabled ?? status?.data?.sms_auth_enabled
  )
  const wechatOpenWebEnabled = Boolean(
    status?.wechat_open_web_enabled ?? status?.data?.wechat_open_web_enabled
  )
  const isUnifiedPasswordlessMode =
    !passwordLoginEnabled &&
    !passwordRegisterEnabled &&
    (smsAuthEnabled || wechatOpenWebEnabled)

  return {
    passwordLoginEnabled,
    passwordRegisterEnabled,
    smsAuthEnabled,
    wechatOpenWebEnabled,
    isUnifiedPasswordlessMode,
  }
}
