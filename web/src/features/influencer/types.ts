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
import type { BillingQuote, BillingUsageSchema } from '@/features/pricing/types'
import type { ReferenceTemplatePin } from '@/features/reference-templates'

import type { BrowserVideoMetadata } from './lib/browser-video-metadata'

export interface InfluencerOption {
  id: string
  label_en: string
  visibleIn: string[]
  slot?: string | null
  swatch?: string | null
  imageUrl?: string | null
}

export interface InfluencerCategory {
  id: string
  label_en: string
  kind: 'media' | 'color' | 'text'
  max: number
  options: InfluencerOption[]
}

export interface InfluencerTaxonomy {
  version: number
  source: string
  tier_group: {
    options: InfluencerOption[]
    comingSoonImageUrls: string[]
  }
  category_priority: string[]
  categories: InfluencerCategory[]
  prompt_map: {
    tiers: Record<string, string>
    categories: Record<string, { id: string; fragment: string }[]>
    animal_categories?: Record<string, { id: string; fragment: string }[]>
  }
}

export type Selection = Record<string, string[]>

/**
 * The categories the visitor owns by hand. A lock survives rolls and tier
 * switches, and it is only ever written by a manual pick — never derived from
 * a whole look, or the dice would have nothing left to roll.
 */
export type LookLocks = Record<string, string[]>

export type ImageMode = 'text' | 'reference' | 'edit' | 'masked_edit'

export interface SheetParams {
  model: string
  group?: string
  tier: string
  selection: Selection
  brief: string
  seed?: number
  size?: string
  image_url?: string
  image_mode?: ImageMode
  mask_url?: string
  edit_instruction?: string
}

export interface PricingRow {
  model_name: string
  description?: string
  icon?: string
  tags?: string[]
  vendor_id: number
  quota_type: number // 0 per-token, 1 per-call
  model_ratio?: number
  model_price?: number
  billing_mode?: string
  billing_expr?: string
  billing_usage_schema?: BillingUsageSchema
  enable_groups?: string[]
  supported_endpoint_types?: string[]
}

export interface PricingResponse {
  success: boolean
  data: PricingRow[]
  vendors: { id: number; name: string; description?: string; icon?: string }[]
  group_ratio?: Record<string, number>
  usable_group?: Record<string, unknown>
}

export interface TaskRecord {
  id: number
  task_id: string
  action?: string
  group?: string
  status: string
  /** Optional workbench phase on a local generation: analyzing or generating. */
  stage?: 'analyzing' | 'generating'
  /** Server-owned original-result reconciliation; never authorizes another submission. */
  result_unverified?: boolean
  fail_reason?: string
  progress?: string
  quota?: number
  created_at?: string
  submit_time?: number
  finish_time?: number
  properties?: {
    input?: string
    origin_model_name?: string
    upstream_model_name?: string
  }
  artifacts?: {
    key?: string
    type?: string
    mime_type?: string
    thumbnail_url?: string
    thumbnail_width?: number
    thumbnail_height?: number
    content_url?: string
    url?: string
    /** Server-observed media facts of a generated video artifact; absent for
     * older tasks and non-video artifacts. */
    video_metadata?: BrowserVideoMetadata
  }[]
  /** Stored first-frame cover of a video task, present once the gateway holds
   * its own copy; the grid paints it before playback starts. */
  thumbnail_url?: string
  thumbnail_width?: number
  thumbnail_height?: number
  poster_url?: string
  result_url?: string
  legacy_content_url?: string
}

export interface InfluencerTaskMeta {
  tier: string
  selection: Selection
  brief?: string
  seed?: number
  size?: string
  image_url?: string
  image_mode?: ImageMode
  mask_url?: string
  edit_instruction?: string
  /** `multiview` marks a turnaround sheet derived from another task. A row
   * without a kind is a plain character sheet. */
  kind?: InfluencerTaskKind
  /** Set on a multiview row: the character sheet it was derived from. */
  parent_task_id?: string
  /** Image styling fields (`kind === 'styling'`). */
  model?: string
  subject_images?: string[]
  subject_pins?: (ReferenceTemplatePin | null)[]
  references?: StylingReferenceMeta[]
  view_mode?: StylingViewModeId
  framing?: StylingFramingId
  aspect_ratio?: StylingAspectRatio
  user_prompt?: string
}

export type InfluencerTaskKind =
  | 'sheet'
  | 'multiview'
  | 'motion'
  | 'styling'
  | 'image_upscale'
  | 'video_upscale'

export type ImageSubMode = 'design' | 'styling'

export type StylingRefSlot =
  | 'costume'
  | 'pose'
  | 'scene'
  | 'style'
  | 'lighting'
  | 'hair'
  | 'accessory'
  | 'furniture'
  | 'animal'

export type StylingAspectRatio = '3:4' | '9:16' | '1:1' | '16:9' | '3:2' | '4:3'

export type StylingFramingId = 'closeup' | 'half_body' | 'full_body'

export type StylingViewModeId =
  | 'portrait'
  | 'multiview_6'
  | 'outfit_sheet'
  | 'grey_studio_4'
  | 'white_grid_6'
  | 'classic_sheet'
  | 'dual_sheet'
  | 'turnaround_3'
  | 'multiview_8'
  | 'expression_4'

export interface StylingReferenceMeta {
  slot: StylingRefSlot
  url: string
  thumbUrl?: string
  template_id?: string
  revision?: string
  variant?: string
  title?: string
  prompt_only?: boolean
}

export interface StylingQuickPick {
  kind: 'template' | 'option'
  slot: StylingRefSlot
  id: string
  source: 'personal' | 'popular' | 'curated' | 'catalog'
  title: string
  title_zh?: string
  title_key?: string
  thumb_url: string
  url: string
  revision?: string
  variant?: string
  prompt_only?: boolean
  option_id?: string
}

export interface StylingQuickPicksResponse {
  catalog_version: string
  limit: number
  slots: Partial<Record<StylingRefSlot, StylingQuickPick[]>>
}

export interface StylingOptionItem {
  id: string
  label_en: string
  fragment?: string
  imageUrl?: string
  swatch?: string
}

export interface StylingCategoryItem {
  id: string
  label_en: string
  kind?: 'media' | 'color' | 'text'
  max: number
  default_open: boolean
  default_option?: string
  template_slot?: StylingRefSlot
  options: StylingOptionItem[]
}

export interface StylingFramingOption {
  id: StylingFramingId
  label_en: string
}

export interface StylingViewModeOption {
  id: StylingViewModeId
  label_en: string
  allowed_aspect_ratios: StylingAspectRatio[]
  default_aspect_ratio: StylingAspectRatio
}

export interface StylingTaxonomy {
  version: number
  aspect_ratios: StylingAspectRatio[]
  view_modes?: StylingViewModeOption[]
  framings: StylingFramingOption[]
  category_priority: string[]
  categories: StylingCategoryItem[]
}

export interface StylingPreset {
  framing: StylingFramingId
  aspectRatio: StylingAspectRatio
  references: Partial<Record<StylingRefSlot, StylingReferenceMeta>>
  selection: Selection
  userPrompt?: string
}

/** The right pane shows either the inspiration library or this user's history. */
export type InfluencerSource = 'explore' | 'history'

/**
 * The inspiration library's shelves: character presets, styling presets,
 * motion presets and community-trend clips.
 */
export type InfluencerExploreTab =
  | 'influencers'
  | 'styling'
  | 'presets'
  | 'trends'

/**
 * One mirrored motion preset or community-trend clip from
 * `data/motion-explore.json`. The `videoUrl` is a public HTTPS clip the
 * gateway pulls as the driving reference, so "Use" needs no download round
 * trip through the browser.
 */
export interface MotionExplorePreset {
  id: string
  title: string
  description?: string
  /** Optional generation supplement; an empty string keeps description display-only. */
  prompt?: string
  /** `motion` = clone the movement; `replace` = swap the person in the scene. */
  mode: MotionMode
  videoUrl: string
  referenceVideoUrl?: string
  videoMetadata?: BrowserVideoMetadata
  thumbPath: string
  durationSec: number
  jobSetType: string
}

/**
 * One artwork of an inspiration preset. `path` is either a site-root path (a
 * mirrored static snapshot shipped with the build) or a same-origin gateway URL
 * (a row published into the library by an administrator, served back from our
 * own storage).
 */
export interface ExplorePresetAsset {
  path: string
  width: number
  height: number
}

/**
 * One inspiration preset: a ready-made character look plus the sheet
 * parameters that rebuild it. Mirrored from the upstream preset catalogue, so
 * every `selection` entry is known to resolve against our own taxonomy.
 */
export interface ExplorePreset {
  id: string
  name: string
  /** Card artwork, portrait-ish and variable in ratio. */
  thumbnail?: ExplorePresetAsset
  preview: ExplorePresetAsset
  /** The full character sheet, shown enlarged in the preview dialog. */
  sheet: ExplorePresetAsset
  tier: string
  selection: Selection
  brief?: string
  seed?: number
  /** Set on rows an administrator published into the library from their own
   * history; the static mirror omits it. */
  published?: boolean
  /** Publication time in epoch seconds, on published rows only. */
  createdAt?: number
}

/**
 * One row of the published inspiration library (`GET /api/influencer/presets`).
 * The gateway owns the assets and the parameters are copied from the source
 * task, so a published entry never depends on the upstream render surviving.
 */
export interface PublishedPresetRow {
  /** `pub-<row id>`. */
  id: string
  name: string
  tier: string
  selection: Selection
  brief?: string
  seed?: number
  thumbnail?: ExplorePresetAsset
  preview: ExplorePresetAsset
  sheet: ExplorePresetAsset
  /** Publication time in epoch seconds. */
  created_at: number
  published: true
}

/** A readable row of the preset's parameters, for the preview dialog sidebar. */
export interface PresetParamRow {
  categoryId: string
  label: string
  options: string[]
}

/** The workbench's three surfaces: character builder, video form, and HD upscale. */
export type WorkbenchMode = 'image' | 'video' | 'upscale'

/**
 * How the driving video is used. `motion` clones the body movement and keeps
 * the character's identity; `replace` keeps the video's pixels and swaps the
 * person standing in them. `recreate` only decomposes the clip's narrative and
 * pacing, then generates from the caller's own reference images and the
 * server-compiled prompt — the clip never reaches the generation model.
 */
export type MotionMode = 'motion' | 'replace' | 'recreate'

/**
 * A built-in video template. `thumbUrl` stays absent while the pack is
 * placeholder-only, and the strip then draws its own tile instead of a broken
 * image.
 */
export interface MotionPreset {
  id: string
  /** An i18n key resolved through `t()` at render time, so it lives in
   * `src/i18n/static-keys.ts` — the literal scanner cannot see it here. */
  nameKey: string
  mode: MotionMode
  /** Display description, separate from instructions sent to generation. */
  description?: string
  /** Generation supplement joined with an enabled personal prompt. */
  prompt: string
  thumbUrl?: string
  /** The template's public clip URL; the gateway fetches it as the driving
   * reference. Absent while a placeholder pack has no real clip yet. */
  videoUrl?: string
  /** Full-quality generation input; videoUrl remains the lightweight preview. */
  referenceVideoUrl?: string
  videoMetadata?: BrowserVideoMetadata
  durationSec: number
}

export type MotionVisualStyle = {
  id: string
  nameKey: string
  summaryKey: string
  prompt: string
  mode: 'motion'
  /** Display-only style cover; never attached as a character or style input. */
  previewImageUrl?: string
  /** Display-only style preview; never replaces the user's reference video. */
  previewVideoUrl?: string
}

export type MotionStyleChoice = MotionPreset | MotionVisualStyle

/**
 * One file travelling from the reference picker's multi-select input to the
 * form. It keeps its own local preview and progress so a batch stays readable
 * while three transfers run at once.
 */
export interface PendingCharacterUpload {
  id: string
  fileName: string
  /** Local object URL; revoked once the entry leaves the queue. */
  previewUrl: string
  /** 0–100 transfer progress for this file. */
  progress: number
  status: 'waiting' | 'uploading' | 'error'
}

/** The character image that goes into the motion form. */
export interface MotionCharacterSource {
  /** Public URL used for selection identity and submission. */
  url: string
  /** Historical artifact display address; uploads keep their original URL. */
  previewUrl?: string
  fileName: string
  characterType?: 'human' | 'cat' | 'dog'
  sourceTaskId?: string
}

/**
 * What fills the video slot. A built-in template carries its motion on the
 * server and is referenced by id; an upload carries the clip's own public URL.
 * Both mean "the slot is filled" to the submit gate, and the second phase sends
 * whichever one is present.
 */
export type MotionAspectRatio = '16:9' | '9:16' | '1:1' | '4:3' | '3:4' | '21:9'

export interface MotionVideoMetadata {
  /** Versioned complete browser result, bound to the source URL in its record. */
  version?: 1
  browserMetadata?: BrowserVideoMetadata
  rawDurationSec: number
  durationSec: number
  width: number
  height: number
  /** The clip's own display ratio when it matches a standard value — input
   * metadata. Null for a legal input the current output service cannot preserve. */
  aspectRatio: MotionAspectRatio | null
}

export type MotionVideoSource =
  | { kind: 'preset'; presetId: string; nameKey: string }
  | {
      kind: 'upload'
      url: string
      fileName: string
      metadata?: MotionVideoMetadata
    }
  | {
      kind: 'remote'
      url: string
      name: string
      previewUrl?: string
      taskId?: string
      artifactKey?: string
      metadata?: MotionVideoMetadata
    }

export type UpscaleMediaType = 'image' | 'video'

export interface UpscaleImageModelOption {
  id: string
  available: boolean
  max_images: number
  resolutions?: string[]
  default_resolution?: string
  output_formats?: string[]
  scale_factor?: number
  min_width?: number
  max_width?: number
  min_height?: number
  max_height?: number
  max_bytes?: number
  formats?: string[]
  billing_quote?: BillingQuote
}

export interface UpscaleVideoModelOption {
  id: string
  available: boolean
  resolutions: string[]
  default_resolution?: string
  supports_resolution_limit: boolean
  resolution_limit_min?: number
  resolution_limit_max?: number
  fps_min: number
  fps_max: number
  bitrate_levels: string[]
  bitrate_min_kbps: number
  bitrate_max_kbps: number
  scenes?: string[]
  enhance_styles?: string[]
  require_sdr: boolean
  min_short_edge: number
  max_short_edge: number
  min_long_edge: number
  max_long_edge: number
  billing_quote?: BillingQuote
}

export interface UpscaleOptionsPayload {
  availability: {
    image_upscale: boolean
    video_upscale: boolean
  }
  upscale: {
    image: {
      default_model: string
      models: UpscaleImageModelOption[]
    }
    video: {
      default_model: string
      max_input_bytes: number
      max_input_seconds: number
      containers: string[]
      models: UpscaleVideoModelOption[]
    }
  }
}

export interface UpscaleSubmitBody {
  media_type: UpscaleMediaType
  model?: string
  source_task_id?: string
  image_url?: string
  image_urls?: string[]
  video_url?: string
  resolution?: string
  resolution_limit?: number
  output_format?: string
  fps?: number
  bitrate_level?: string
  bitrate?: number
  scene?: string
  enhance_style?: string
}

export interface UpscaleTaskMeta {
  media_type: UpscaleMediaType
  model?: string
  source_task_id?: string
  image_url?: string
  image_urls?: string[]
  video_url?: string
  resolution?: string
  resolution_limit?: number
  output_format?: string
  fps?: number
  bitrate_level?: string
  bitrate?: number
  scene?: string
  enhance_style?: string
}

export interface InfluencerOptionsImageModel {
  id: string
  available: boolean
  supports_reference?: boolean
  max_reference_images?: number
  resolutions?: string[]
  default_resolution?: string
  aspect_ratios?: string[]
  versions?: string[]
  default_version?: string
  billing_quote?: BillingQuote
}

export interface InfluencerOptionsVideoResolution {
  aspect_ratios?: MotionAspectRatio[]
  available: boolean
  billing_quote?: BillingQuote
  recreate_available?: boolean
  recreate_billing_quote?: BillingQuote
}

export interface InfluencerWebOptions {
  version?: number
  availability?: Record<string, boolean>
  character?: {
    models?: InfluencerOptionsImageModel[]
  }
  styling?: {
    default_model?: string
    models?: InfluencerOptionsImageModel[]
  }
  video?: {
    resolutions?: Record<string, InfluencerOptionsVideoResolution>
    min_seconds?: number
    max_seconds?: number
  }
}
