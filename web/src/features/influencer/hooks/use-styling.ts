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

import { useCallback, useEffect, useMemo, useState } from 'react'

import {
  MAX_STYLING_SUBJECTS,
  defaultStylingOpenGroups,
  defaultStylingSelection,
  referencesRecordToList,
  stylingReferencesFromArray,
} from '../lib/styling'
import type {
  LookLocks,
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
  locks: LookLocks
  openGroups: string[]
  framing: StylingFramingId
  aspectRatio: StylingAspectRatio
  promptOpen: boolean
  userPrompt: string
  preferredModel: string
}

function initialStylingState(taxonomy?: StylingTaxonomy): StylingState {
  return {
    subjectImages: [],
    references: {},
    selection: defaultStylingSelection(taxonomy),
    locks: {},
    openGroups: defaultStylingOpenGroups(taxonomy),
    framing: 'half_body',
    aspectRatio: '3:4',
    promptOpen: false,
    userPrompt: '',
    preferredModel: '',
  }
}

export function useStyling(taxonomy?: StylingTaxonomy) {
  const [state, setState] = useState<StylingState>(() =>
    initialStylingState(taxonomy)
  )

  useEffect(() => {
    if (!taxonomy) return
    setState((prev) => ({
      ...prev,
      selection: { ...defaultStylingSelection(taxonomy), ...prev.selection },
    }))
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
        const nextLocks = { ...prev.locks }
        if (nextList.length === 0) {
          delete nextSelection[catId]
          delete nextLocks[catId]
        } else {
          nextSelection[catId] = nextList
          nextLocks[catId] = nextList
        }
        return { ...prev, selection: nextSelection, locks: nextLocks }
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

  const rollableCount = useMemo(() => {
    if (!taxonomy) return 0
    return taxonomy.categories.filter(
      (cat) => cat.options.length > 0 && !state.locks[cat.id]?.length
    ).length
  }, [taxonomy, state.locks])

  const randomize = useCallback(() => {
    if (!taxonomy) return
    setState((prev) => {
      const next: Selection = {}
      for (const cat of taxonomy.categories) {
        if (!cat.options.length) continue
        const pinned = prev.locks[cat.id]
        if (pinned?.length) {
          next[cat.id] = [...pinned]
          continue
        }
        const expressive = cat.options.filter((o) => o.id !== 'keep_original')
        const pool = expressive.length > 0 ? expressive : cat.options
        const pick = pool[Math.floor(Math.random() * pool.length)]
        if (pick) {
          next[cat.id] = [pick.id]
        }
      }
      return {
        ...prev,
        selection: next,
      }
    })
  }, [taxonomy])

  const resetParams = useCallback(() => {
    setState((prev) => ({
      ...prev,
      references: {},
      selection: defaultStylingSelection(taxonomy),
      locks: {},
      openGroups: defaultStylingOpenGroups(taxonomy),
      framing: 'half_body',
      aspectRatio: '3:4',
      promptOpen: false,
      userPrompt: '',
      preferredModel: '',
    }))
  }, [taxonomy])

  const resetAll = useCallback(() => {
    setState(initialStylingState(taxonomy))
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
        locks: {},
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
        locks: {},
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
        locks: {},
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
    locks: state.locks,
    rollableCount,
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
    randomize,
    resetParams,
    resetAll,
    applyPreset,
    recreateFromMeta,
    restyleFromResult,
    referencesList: referencesRecordToList(state.references),
  }
}
