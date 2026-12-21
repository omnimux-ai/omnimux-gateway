// fork: the homepage is the desktop landing page (2026-10-27), so the public
// description leads with the desktop workflow. The character studio keeps its
// own description below for /ai-influencer-studio and the About page.
export const HOMEPAGE_DESCRIPTION =
  'Your local AI content commerce team. Break down viral product videos and remake them with your product and AI character. Pay-as-you-go, no subscription.'

export const HOMEPAGE_STEPS = [
  'Break a reference video into its hook, selling points and buying guide.',
  'Generate a new video from a product image or recreate the reference.',
  'Review the result, then publish it or schedule it from the desktop app.',
] as const

export const PRODUCT_DESCRIPTION =
  'OmniMux helps you create AI characters, build multi-view reference sheets, and generate character videos from reference clips.'

export const ABOUT_TITLE = 'About OmniMux'
export const ABOUT_TUTORIAL_TITLE = 'How to create a character video'
export const ABOUT_STEPS = [
  'Create a character from a description or feature choices in the workspace.',
  'Generate a multi-view reference sheet from your own successfully generated character image.',
  'Choose or upload a reference video, generate your character video, then review and download the result.',
] as const
export const ABOUT_RIGHTS =
  'Use only images, videos, likenesses, and voices you are authorized to use. Generated results may vary.'
// fork: crawler-facing billing sentence used by prerendered metadata and summaries.
// Keep ABOUT_PRICING decoupled so visible /about copy remains unchanged.
export const SEARCH_PRICING =
  'Pay-as-you-go credits with volume top-up discounts, no subscription required. Check current model rates before you generate.'
export const ABOUT_PRICING =
  'Top up credits and pay per generation. No subscription; trial packs are paid. Check current prices before you generate.'
