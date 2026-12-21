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

import { assert, describe, expect, it } from 'vitest'

import {
  communityTrendPresets,
  exploreToMotionPreset,
  motionExplorePresets,
  motionPresetApplyBlockedKey,
  motionTemplatePresets,
} from '../lib/motion-explore'

describe('motion template generation instructions', () => {
  it('keeps the replacement shelf descriptions visible without sending them as task instructions', () => {
    const replacement = motionTemplatePresets().filter(
      (preset) => preset.mode === 'replace'
    )

    expect(replacement).toHaveLength(10)
    for (const preset of replacement) {
      expect(preset.description).toBe('Explore this object replacement preset.')
      expect(preset.prompt).toBe('')
      const original = motionExplorePresets().find(
        (item) => item.id === preset.id
      )
      expect(preset.videoUrl).toBe(original?.videoUrl)
      expect(preset.referenceVideoUrl).toBe(original?.referenceVideoUrl)
    }
  })

  it('retains community replacement instructions when mapping a community clip', () => {
    const community = communityTrendPresets().find(
      (preset) => preset.mode === 'replace'
    )
    assert(community, 'The community replacement fixture must exist')

    expect(exploreToMotionPreset(community).prompt).toBe(community.description)
  })

  it('retains motion template instructions when no separate generation instruction is provided', () => {
    const motion = motionExplorePresets().find(
      (preset) => preset.mode === 'motion'
    )
    assert(motion, 'The motion template fixture must exist')

    expect(exploreToMotionPreset(motion).prompt).toBe(motion.description)
  })

  it('embeds verified video metadata across all 59 catalog entries and matches 1080p apply eligibility', () => {
    const all = [...motionExplorePresets(), ...communityTrendPresets()]
    expect(all).toHaveLength(59)
    const blocked: { id: string; key: string }[] = []
    for (const item of all) {
      const meta = item.videoMetadata
      assert(meta, `${item.title} must carry embedded videoMetadata`)
      expect(Number.isFinite(meta.duration) && meta.duration > 0).toBe(true)
      expect(
        Number.isFinite(meta.video_duration) && meta.video_duration > 0
      ).toBe(true)
      expect(Number.isInteger(meta.width) && meta.width > 0).toBe(true)
      expect(Number.isInteger(meta.height) && meta.height > 0).toBe(true)
      expect(Number.isInteger(meta.size_bytes) && meta.size_bytes > 0).toBe(
        true
      )
      expect(exploreToMotionPreset(item).videoMetadata).toEqual(meta)
      const key = motionPresetApplyBlockedKey(item)
      if (key) blocked.push({ id: item.id, key })
    }

    const nightFuel = all.find((item) => item.title === 'Night Fuel Drive')
    assert(nightFuel, 'Night Fuel Drive must be present in catalog')
    expect(motionPresetApplyBlockedKey(nightFuel)).toBeUndefined()
    const refItems = all.filter((entry) => entry.referenceVideoUrl)
    expect(refItems).toHaveLength(43)
    for (const item of all) {
      expect(item.videoUrl, item.title).toMatch(
        /^https:\/\/files\.omnimux\.ai\/influencer\/motion\//
      )
    }
    for (const item of refItems) {
      expect(item.referenceVideoUrl, item.title).toMatch(
        /^https:\/\/files\.omnimux\.ai\/influencer\/motion\/[0-9a-f]{16}\.mp4$/
      )
    }

    expect(blocked).toEqual([
      {
        id: '14aeef88-284f-4a50-83b3-979893207ab6',
        key: 'The current service cannot preserve this reference frame at the selected resolution. Choose another video or resolution.',
      },
      {
        id: 'e3e35192-5570-488e-bb55-dc2073a84e62',
        key: 'Video pixel count must be between 407696 and 8295044.',
      },
      {
        id: 'b494f897-2d61-4d57-8cf3-3c4d1a78e784',
        key: 'Video pixel count must be between 407696 and 8295044.',
      },
      {
        id: '016532fa-cb9e-4473-9bc4-f623a2ef340b',
        key: 'Video pixel count must be between 407696 and 8295044.',
      },
      {
        id: '8dae4939-0d27-4c1f-807e-255ab025a89a',
        key: 'Video duration must be between 5 and 30 seconds.',
      },
    ])
  })
})
