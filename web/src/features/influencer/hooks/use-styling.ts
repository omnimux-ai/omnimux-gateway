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

import { useCallback, useEffect, useState } from 'react'

import {
  MAX_STYLING_SUBJECTS,
  defaultStylingOpenGroups,
  defaultStylingSelection,
  referencesRecordToList,
  stylingReferencesFromArray,
} from '../lib/styling'
import type {
  Selection,
  StylingAspectRatio,
  StylingFramingId,
  StylingPreset,
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
} from '../types'

export interface StylingSubjectItem {
  url: string
  title?: string
  source?: 'upload' | 'history' | 'template'
}

export interface StylingState {
  subjectImages: StylingSubjectItem[]
  references: Partial<Record<StylingRefSlot, StylingReferenceMeta>>
  selection: Selection
  openGroups: string[]
  framing: StylingFramingId
  aspectRatio: StylingAspectRatio
  promptOpen: boolean
  userPrompt: string
  preferredModel: string
}

export function useStyling(taxonomy?: StylingTaxonomy) {
  const [state, setState] = useState<StylingState>(() => ({
    subjectImages: [],
    references: {},
    selection: defaultStylingSelection(taxonomy),
    openGroups: defaultStylingOpenGroups(taxonomy),
    framing: 'half_body',
    aspectRatio: '3:4',
    promptOpen: false,
    userPrompt: '',
    preferredModel: '',
  }))

  useEffect(() => {
    if (!taxonomy) return
    setState((prev) => {
      const nextSelection = { ...defaultStylingSelection(taxonomy), ...prev.selection }
      return {
        ...prev,
        selection: nextSelection,
      }
    })
  }, [taxonomy])

  const addSubjectImages = useCallback((items: StylingSubjectItem[]) => {
    setState((prev) => {
      const next = [...prev.subjectImages]
      for (const item of items) {
        const cleanUrl = item.url.trim()
        if (!cleanUrl || next.some((existing) => existing.url === cleanUrl)) {
          continue
        }
        if (next.length >= MAX_STYLING_SUBJECTS) break
        next.push({ ...item, url: cleanUrl })
      }
      return { ...prev, subjectImages: next }
    })
  }, [])

  const removeSubjectImage = useCallback((url: string) => {
    setState((prev) => ({
      ...prev,
      subjectImages: prev.subjectImages.filter((item) => item.url !== url),
    }))
  }, [])

  const setReference = useCallback(
    (slot: StylingRefSlot, ref: StylingReferenceMeta | null) => {
      setState((prev) => {
        const next = { ...prev.references }
        if (!ref) {
          delete next[slot]
        } else {
          next[slot] = ref
        }
        return { ...prev, references: next }
      })
    },
    []
  )

  const toggleGroup = useCallback((catId: string) => {
    setState((prev) => {
      const exists = prev.openGroups.includes(catId)
      return {
        ...prev,
        openGroups: exists
          ? prev.openGroups.filter((id) => id !== catId)
          : [...prev.openGroups, catId],
      }
    })
  }, [])

  const pickOption = useCallback(
    (catId: string, optionId: string, max = 1) => {
      setState((prev) => {
        const current = prev.selection[catId] ?? []
        const exists = current.includes(optionId)
        let nextList: string[]
        if (exists) {
          nextList = current.filter((id) => id !== optionId)
        } else if (max <= 1) {
          nextList = [optionId]
        } else {
          nextList =
            current.length >= max
              ? [...current.slice(1), optionId]
              : [...current, optionId]
        }
        const nextSelection = { ...prev.selection }
        if (nextList.length === 0) {
          delete nextSelection[catId]
        } else {
          nextSelection[catId] = nextList
        }
        return { ...prev, selection: nextSelection }
      })
    },
    []
  )

  const setFraming = useCallback((framing: StylingFramingId) => {
    setState((prev) => ({ ...prev, framing }))
  }, [])

  const setAspectRatio = useCallback((aspectRatio: StylingAspectRatio) => {
    setState((prev) => ({ ...prev, aspectRatio }))
  }, [])

  const setPromptOpen = useCallback((promptOpen: boolean) => {
    setState((prev) => ({ ...prev, promptOpen }))
  }, [])

  const setUserPrompt = useCallback((userPrompt: string) => {
    setState((prev) => ({ ...prev, userPrompt }))
  }, [])

  const setPreferredModel = useCallback((preferredModel: string) => {
    setState((prev) => ({ ...prev, preferredModel }))
  }, [])

  const resetParams = useCallback(() => {
    setState((prev) => ({
      ...prev,
      references: {},
      selection: defaultStylingSelection(taxonomy),
      openGroups: defaultStylingOpenGroups(taxonomy),
      framing: 'half_body',
      aspectRatio: '3:4',
      promptOpen: false,
      userPrompt: '',
    }))
  }, [taxonomy])

  /**
   * Apply a curated styling lookbook preset while preserving the user's own
   * subject reference photo(s) so one-click look trials never wipe their photo.
   */
  const applyPreset = useCallback(
    (preset: StylingPreset) => {
      setState((prev) => ({
        ...prev,
        references: { ...preset.references },
        selection: {
          ...defaultStylingSelection(taxonomy),
          ...preset.selection,
        },
        framing: preset.framing,
        aspectRatio: preset.aspectRatio,
        userPrompt: preset.userPrompt ?? '',
        promptOpen: Boolean(preset.userPrompt?.trim()),
      }))
    },
    [taxonomy]
  )

  const recreateFromMeta = useCallback(
    (input: {
      subjectImages?: string[]
      references?: StylingReferenceMeta[]
      selection?: Selection
      framing?: StylingFramingId
      aspectRatio?: StylingAspectRatio
      userPrompt?: string
      model?: string
    }) => {
      setState((prev) => ({
        ...prev,
        subjectImages: (input.subjectImages ?? [])
          .filter(Boolean)
          .slice(0, MAX_STYLING_SUBJECTS)
          .map((url) => ({ url, source: 'history' })),
        references: stylingReferencesFromArray(input.references),
        selection: input.selection
          ? { ...input.selection }
          : defaultStylingSelection(taxonomy),
        framing: input.framing ?? 'half_body',
        aspectRatio: input.aspectRatio ?? '3:4',
        userPrompt: input.userPrompt ?? '',
        promptOpen: Boolean(input.userPrompt?.trim()),
        preferredModel: input.model ?? prev.preferredModel,
      }))
    },
    [taxonomy]
  )

  const restyleFromResult = useCallback(
    (imageUrl: string) => {
      const clean = imageUrl.trim()
      if (!clean) return
      setState((prev) => ({
        ...prev,
        subjectImages: [{ url: clean, source: 'history' }],
        references: {},
        selection: defaultStylingSelection(taxonomy),
        openGroups: defaultStylingOpenGroups(taxonomy),
        framing: 'half_body',
        aspectRatio: '3:4',
        promptOpen: false,
        userPrompt: '',
      }))
    },
    [taxonomy]
  )

  return {
    state,
    addSubjectImages,
    removeSubjectImage,
    setReference,
    toggleGroup,
    pickOption,
    setFraming,
    setAspectRatio,
    setPromptOpen,
    setUserPrompt,
    setPreferredModel,
    resetParams,
    applyPreset,
    recreateFromMeta,
    restyleFromResult,
    referencesList: referencesRecordToList(state.references),
  }
}
