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
import type { InterfaceLanguageCode } from './languages'

type TranslationNamespace = Record<string, unknown>
type LocaleFile = { translation: TranslationNamespace }

const namespaceOf = (file: LocaleFile): TranslationNamespace => file.translation

/**
 * Typecheck/Vitest fallback for `@i18n-split`. Production and dev builds alias
 * `@i18n-split` to the generated split loaders under `node_modules/.cache`.
 */
export const publicLocaleLoaders: Record<
  InterfaceLanguageCode,
  () => Promise<TranslationNamespace>
> = {
  en: () => import('./locales/en.json').then((mod) => namespaceOf(mod.default)),
  zhCN: () =>
    import('./locales/zh.json').then((mod) => namespaceOf(mod.default)),
  fr: () => import('./locales/fr.json').then((mod) => namespaceOf(mod.default)),
  ru: () => import('./locales/ru.json').then((mod) => namespaceOf(mod.default)),
  ja: () => import('./locales/ja.json').then((mod) => namespaceOf(mod.default)),
  vi: () => import('./locales/vi.json').then((mod) => namespaceOf(mod.default)),
  zhTW: () =>
    import('./locales/zh-TW.json').then((mod) => namespaceOf(mod.default)),
}

export const consoleLocaleLoaders: Record<
  InterfaceLanguageCode,
  () => Promise<TranslationNamespace>
> = {
  en: () => Promise.resolve({}),
  zhCN: () => Promise.resolve({}),
  fr: () => Promise.resolve({}),
  ru: () => Promise.resolve({}),
  ja: () => Promise.resolve({}),
  vi: () => Promise.resolve({}),
  zhTW: () => Promise.resolve({}),
}
