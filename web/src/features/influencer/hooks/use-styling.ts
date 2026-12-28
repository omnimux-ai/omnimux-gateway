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

import type { ReferenceTemplatePin } from '@/features/reference-templates'

import {
  MAX_STYLING_SUBJECTS,
  STYLING_REF_SLOTS,
  defaultStylingOpenGroups,
  defaultStylingSelection,
  referencesRecordToList,
  resolveStylingViewMode,
  stylingReferencesFromArray,
  visibleStylingOptions,
} from '../lib/styling'
import type {
  LookLocks,
  Selection,
  StylingAspectRatio,
  StylingPreset,
  StylingQuickPick,
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
  StylingViewModeId,
} from '../types'

export interface StylingSubjectItem {
  url: string
  pin?: ReferenceTemplatePin
  title?: string
  source?: 'upload' | 'history' | 'template'
}

export interface StylingState {
  subjectImages: StylingSubjectItem[]
  /** Active visual references included in generation submission and prompt priority. */
  references: Partial<Record<StylingRefSlot, StylingReferenceMeta>>
  /** Template or custom cards pinned in the trailing category slot (may be dimmed when overridden by a built-in card). */
  pinnedReferences: Partial<Record<StylingRefSlot, StylingReferenceMeta>>
  /** Template slots populated by Randomize rather than explicit user selection (eligible to re-roll). */
  randomizedRefSlots: Partial<Record<StylingRefSlot, boolean>>
  selection: Selection
  locks: LookLocks
  openGroups: string[]
  viewMode: StylingViewModeId
  lastSingleAspectRatio: StylingAspectRatio
  aspectRatio: StylingAspectRatio
  promptOpen: boolean
  userPrompt: string
  preferredModel: string
}

function isStylingRefSlot(catId: string): catId is StylingRefSlot {
  return (STYLING_REF_SLOTS as readonly string[]).includes(catId)
}

function sanitizeStylingSelection(
  sel: Selection,
  refs?: Partial<Record<StylingRefSlot, StylingReferenceMeta>>
): Selection {
  const clean: Selection = {}
  for (const [catId, list] of Object.entries(sel)) {
    if (isStylingRefSlot(catId) && refs?.[catId]) continue
    const filtered = list.filter((id) => id !== 'keep_original')
    if (filtered.length > 0) clean[catId] = filtered
  }
  return clean
}

function initialStylingState(taxonomy?: StylingTaxonomy): StylingState {
  return {
    subjectImages: [],
    references: {},
    pinnedReferences: {},
    randomizedRefSlots: {},
    selection: defaultStylingSelection(taxonomy),
    locks: {},
    openGroups: defaultStylingOpenGroups(taxonomy),
    viewMode: 'portrait',
    lastSingleAspectRatio: '3:4',
    aspectRatio: '3:4',
    promptOpen: false,
    userPrompt: '',
    preferredModel: '',
  }
}

export function useStyling(
  taxonomy?: StylingTaxonomy,
  quickPicks?: Partial<Record<StylingRefSlot, StylingQuickPick[]>>,
  resolvePickTitle?: (pick: StylingQuickPick) => string
) {
  const [state, setState] = useState<StylingState>(() =>
    initialStylingState(taxonomy)
  )

  useEffect(() => {
    if (!taxonomy) return
    setState((prev) => ({
      ...prev,
      selection: sanitizeStylingSelection(
        { ...defaultStylingSelection(taxonomy), ...prev.selection },
        prev.references
      ),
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

  const clearSubjectImages = useCallback(() => {
    setState((prev) => ({
      ...prev,
      subjectImages: [],
    }))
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
        const nextRefs = { ...prev.references }
        const nextPinned = { ...prev.pinnedReferences }
        const nextRandomized = { ...prev.randomizedRefSlots }
        delete nextRandomized[slot]
        if (!ref) {
          delete nextRefs[slot]
          delete nextPinned[slot]
          return {
            ...prev,
            references: nextRefs,
            pinnedReferences: nextPinned,
            randomizedRefSlots: nextRandomized,
          }
        }
        nextRefs[slot] = ref
        nextPinned[slot] = ref
        const nextSelection = { ...prev.selection }
        const nextLocks = { ...prev.locks }
        delete nextSelection[slot]
        delete nextLocks[slot]
        const nextOpenGroups = prev.openGroups.includes(slot)
          ? prev.openGroups
          : [...prev.openGroups, slot]
        return {
          ...prev,
          references: nextRefs,
          pinnedReferences: nextPinned,
          randomizedRefSlots: nextRandomized,
          selection: nextSelection,
          locks: nextLocks,
          openGroups: nextOpenGroups,
        }
      })
    },
    []
  )

  const activatePinnedReference = useCallback((slot: StylingRefSlot) => {
    setState((prev) => {
      const pinned = prev.pinnedReferences[slot]
      if (!pinned) return prev
      const nextSelection = { ...prev.selection }
      const nextLocks = { ...prev.locks }
      delete nextSelection[slot]
      delete nextLocks[slot]
      const nextRandomized = { ...prev.randomizedRefSlots }
      delete nextRandomized[slot]
      return {
        ...prev,
        references: { ...prev.references, [slot]: pinned },
        randomizedRefSlots: nextRandomized,
        selection: nextSelection,
        locks: nextLocks,
      }
    })
  }, [])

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

  const pickOption = useCallback((catId: string, optionId: string, max = 1) => {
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
        return { ...prev, selection: nextSelection, locks: nextLocks }
      }
      nextSelection[catId] = nextList
      nextLocks[catId] = nextList
      if (isStylingRefSlot(catId) && prev.references[catId]) {
        const nextRefs = { ...prev.references }
        const nextRandomized = { ...prev.randomizedRefSlots }
        delete nextRefs[catId]
        delete nextRandomized[catId]
        return {
          ...prev,
          references: nextRefs,
          randomizedRefSlots: nextRandomized,
          selection: nextSelection,
          locks: nextLocks,
        }
      }
      return { ...prev, selection: nextSelection, locks: nextLocks }
    })
  }, [])

  const setViewMode = useCallback(
    (viewMode: StylingViewModeId) => {
      setState((prev) => {
        const mode = resolveStylingViewMode(viewMode, taxonomy)
        const lastSingle =
          prev.viewMode === 'portrait' && viewMode !== 'portrait'
            ? prev.aspectRatio
            : prev.lastSingleAspectRatio
        let nextRatio = mode.defaultAspectRatio
        if (viewMode === 'portrait') {
          nextRatio = lastSingle
        } else if (mode.allowedAspectRatios.includes(prev.aspectRatio)) {
          nextRatio = prev.aspectRatio
        }
        return {
          ...prev,
          viewMode,
          lastSingleAspectRatio: lastSingle,
          aspectRatio: nextRatio,
        }
      })
    },
    [taxonomy]
  )

  const setAspectRatio = useCallback((aspectRatio: StylingAspectRatio) => {
    setState((prev) => ({
      ...prev,
      aspectRatio,
      lastSingleAspectRatio:
        prev.viewMode === 'portrait' ? aspectRatio : prev.lastSingleAspectRatio,
    }))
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
    return taxonomy.categories.filter((cat) => {
      const hasDynamic = Boolean(
        cat.template_slot && quickPicks?.[cat.template_slot]?.length
      )
      if (!hasDynamic && !visibleStylingOptions(cat).length) return false
      if (
        cat.template_slot &&
        state.references[cat.template_slot] &&
        !state.randomizedRefSlots[cat.template_slot]
      ) {
        return false
      }
      return !state.locks[cat.id]?.length
    }).length
  }, [
    taxonomy,
    quickPicks,
    state.locks,
    state.references,
    state.randomizedRefSlots,
  ])

  const randomize = useCallback(() => {
    if (!taxonomy) return
    setState((prev) => {
      const next: Selection = {}
      const nextRefs = { ...prev.references }
      const nextPinned = { ...prev.pinnedReferences }
      const nextRandomized = { ...prev.randomizedRefSlots }
      for (const cat of taxonomy.categories) {
        const slot = cat.template_slot
        if (slot && prev.references[slot] && !prev.randomizedRefSlots[slot]) {
          continue
        }
        const pinned = prev.locks[cat.id]
        if (pinned?.length) {
          next[cat.id] = [...pinned]
          continue
        }
        const slotPicks = slot ? (quickPicks?.[slot] ?? []).slice(0, 8) : []
        if (slot && slotPicks.length > 0) {
          const picked = slotPicks[Math.floor(Math.random() * slotPicks.length)]
          if (!picked) continue
          if (picked.kind === 'option') {
            delete nextRefs[slot]
            delete nextPinned[slot]
            delete nextRandomized[slot]
            next[cat.id] = [picked.option_id || picked.id]
          } else {
            const title = resolvePickTitle
              ? resolvePickTitle(picked)
              : picked.title_key || picked.title || picked.title_zh || picked.id
            const ref: StylingReferenceMeta = {
              slot,
              url: picked.url,
              thumbUrl: picked.thumb_url,
              template_id: picked.id,
              revision: picked.revision,
              variant: picked.variant,
              title,
              prompt_only: picked.prompt_only,
            }
            nextRefs[slot] = ref
            nextPinned[slot] = ref
            nextRandomized[slot] = true
          }
          continue
        }
        const options = visibleStylingOptions(cat)
        if (!options.length) continue
        const pick = options[Math.floor(Math.random() * options.length)]
        if (pick) {
          next[cat.id] = [pick.id]
        }
      }
      return {
        ...prev,
        selection: next,
        references: nextRefs,
        pinnedReferences: nextPinned,
        randomizedRefSlots: nextRandomized,
      }
    })
  }, [taxonomy, quickPicks, resolvePickTitle])

  const resetParams = useCallback(() => {
    setState((prev) => ({
      ...prev,
      references: {},
      pinnedReferences: {},
      randomizedRefSlots: {},
      selection: defaultStylingSelection(taxonomy),
      locks: {},
      openGroups: defaultStylingOpenGroups(taxonomy),
      viewMode: 'portrait',
      lastSingleAspectRatio: '3:4',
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
      setState((prev) => {
        const nextRefs = { ...preset.references }
        return {
          ...prev,
          references: nextRefs,
          pinnedReferences: { ...nextRefs },
          randomizedRefSlots: {},
          selection: {
            ...defaultStylingSelection(taxonomy),
            ...sanitizeStylingSelection(preset.selection, nextRefs),
          },
          locks: {},
          viewMode: 'portrait',
          lastSingleAspectRatio: preset.aspectRatio,
          aspectRatio: preset.aspectRatio,
          userPrompt: preset.userPrompt ?? '',
          promptOpen: Boolean(preset.userPrompt?.trim()),
        }
      })
    },
    [taxonomy]
  )

  const recreateFromMeta = useCallback(
    (input: {
      subjectImages?: string[]
      subjectPins?: (ReferenceTemplatePin | null)[]
      references?: StylingReferenceMeta[]
      selection?: Selection
      viewMode?: StylingViewModeId
      aspectRatio?: StylingAspectRatio
      userPrompt?: string
      model?: string
    }) => {
      setState((prev) => {
        const nextRefs = stylingReferencesFromArray(input.references)
        const nextViewMode = input.viewMode ?? 'portrait'
        const modeSpec = resolveStylingViewMode(nextViewMode, taxonomy)
        const rawRatio = input.aspectRatio ?? modeSpec.defaultAspectRatio
        const nextRatio = modeSpec.allowedAspectRatios.includes(rawRatio)
          ? rawRatio
          : modeSpec.defaultAspectRatio
        return {
          ...prev,
          subjectImages: (input.subjectImages ?? [])
            .filter(Boolean)
            .slice(0, MAX_STYLING_SUBJECTS)
            .map((url, index) => ({
              url,
              source: 'history',
              pin: input.subjectPins?.[index] ?? undefined,
            })),
          references: nextRefs,
          pinnedReferences: { ...nextRefs },
          randomizedRefSlots: {},
          selection: input.selection
            ? sanitizeStylingSelection(input.selection, nextRefs)
            : defaultStylingSelection(taxonomy),
          locks: {},
          viewMode: modeSpec.id,
          lastSingleAspectRatio:
            modeSpec.id === 'portrait' ? nextRatio : prev.lastSingleAspectRatio,
          aspectRatio: nextRatio,
          userPrompt: input.userPrompt ?? '',
          promptOpen: Boolean(input.userPrompt?.trim()),
          preferredModel: input.model ?? prev.preferredModel,
        }
      })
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
        pinnedReferences: {},
        randomizedRefSlots: {},
        selection: defaultStylingSelection(taxonomy),
        locks: {},
        openGroups: defaultStylingOpenGroups(taxonomy),
        viewMode: 'portrait',
        lastSingleAspectRatio: '3:4',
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
    clearSubjectImages,
    removeSubjectImage,
    setReference,
    activatePinnedReference,
    toggleGroup,
    pickOption,
    setViewMode,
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
