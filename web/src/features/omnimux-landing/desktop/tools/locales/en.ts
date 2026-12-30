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
import { TOOL_PATHS, type ToolKind, type ToolPageContent } from '../paths'

const EN_FAQ: ToolPageContent['faq'] = [
  {
    q: 'Do I need to sign up or install anything?',
    a: 'No. A single public link is parsed right in your browser, and the first use runs a one-time Cloudflare check. Downloading a whole photo post as a ZIP requires signing in.',
  },
  {
    q: 'How many times can I use it per day?',
    a: 'Daily usage is limited to prevent abuse and resets at 00:00 UTC. Signing in provides a higher daily allowance.',
  },
  {
    q: 'Which links are supported?',
    a: 'Public TikTok video and photo post links, including vm.tiktok.com and vt.tiktok.com short links and share text that contains a link. Private, friends-only, removed or region-restricted posts cannot be parsed.',
  },
  {
    q: 'What format are the downloaded files?',
    a: 'Videos are MP4. Photo posts keep the original image format provided by TikTok (JPEG or WebP), numbered in post order.',
  },
  {
    q: 'Can I use the downloads commercially or repost them?',
    a: 'The copyright belongs to the original creator. Only save content you have the right to use, and credit the source when you use it as a reference. For commercially usable material, regenerate it with your own character in OmniMux.',
  },
  {
    q: 'Do you keep the links I parse?',
    a: 'To prevent abuse we briefly record request counts and post IDs for limits and caching. We do not store the video files. See the privacy policy for details.',
  },
]

const EN_TRANSCRIPT_FAQ: ToolPageContent['faq'] = [
  {
    q: 'Where do the transcripts come from?',
    a: 'OmniMux reads the published WebVTT caption tracks included in a public TikTok video post. Both creator captions and TikTok auto captions appear when available.',
  },
  {
    q: 'Why does a video show no native captions?',
    a: 'Music-only clips, videos with captions disabled by the creator, and photo slideshows have no subtitle track on TikTok. In that case, you can copy the post description or save the MP4.',
  },
  {
    q: 'Do I need to sign up or install anything?',
    a: 'No. Public links extract right in your browser with a one-time Cloudflare check; signing in unlocks one-click AI translation and breakdown.',
  },
  {
    q: 'How many times can I use it per day?',
    a: 'Daily usage is limited and shared across TikTok tools to prevent abuse, resetting at 00:00 UTC. Signing in provides a higher daily allowance.',
  },
  {
    q: 'Which transcript export formats are supported?',
    a: 'Copy timestamped lines or plain text directly, or export standard TXT, SRT, and VTT subtitle files.',
  },
  {
    q: 'Do you store the videos or captions I parse?',
    a: 'We do not store the video files. Post metadata is cached briefly up to 30 minutes alongside daily request counts to prevent abuse. See the privacy policy for details.',
  },
]

export const en: Record<ToolKind, ToolPageContent> = {
  video: {
    path: TOOL_PATHS.en.video,
    title: 'TikTok Video Downloader — Save Videos as MP4 | OmniMux',
    description:
      'Paste a public TikTok video link and save it as an MP4 in your browser. Then recreate the post as an AI product video in OmniMux.',
    h1: 'TikTok Video Downloader',
    subtitle: 'Paste a public TikTok video link and save it as MP4',
    stepsTitle: 'Save a TikTok video in 3 steps',
    steps: [
      {
        title: 'Copy the link',
        body: 'On the TikTok video, tap Share → Copy link. Short and full links both work.',
      },
      {
        title: 'Paste and parse',
        body: 'Paste it into the box above and click Parse.',
      },
      {
        title: 'Save',
        body: 'Preview it, then download the MP4 to your device.',
      },
    ],
    faqTitle: 'FAQ',
    faq: EN_FAQ,
    related: [
      { label: 'TikTok Photo Downloader', href: TOOL_PATHS.en.photo },
      {
        label: 'TikTok Transcript Generator',
        href: TOOL_PATHS.en.transcript,
      },
      {
        label: 'TikTok Profile Picture Downloader',
        href: TOOL_PATHS.en.avatar,
      },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
    ],
  },
  photo: {
    path: TOOL_PATHS.en.photo,
    title: 'TikTok Photo Downloader — Original Slideshows | OmniMux',
    description:
      'Save original-quality images from a public TikTok photo slideshow in order, right in your browser. Then recreate the post as an AI product video in OmniMux.',
    h1: 'TikTok Photo Downloader',
    subtitle:
      'Paste a public TikTok photo post link and save the original images in order',
    stepsTitle: 'Save TikTok photos in 3 steps',
    steps: [
      {
        title: 'Copy the link',
        body: 'On the TikTok photo post, tap Share → Copy link.',
      },
      {
        title: 'Paste and parse',
        body: 'Paste it into the box above and click Parse.',
      },
      {
        title: 'Save',
        body: 'Save images one by one, or sign in to download them all as a ZIP.',
      },
    ],
    faqTitle: 'FAQ',
    faq: EN_FAQ,
    related: [
      { label: 'TikTok Video Downloader', href: TOOL_PATHS.en.video },
      {
        label: 'TikTok Transcript Generator',
        href: TOOL_PATHS.en.transcript,
      },
      {
        label: 'TikTok Profile Picture Downloader',
        href: TOOL_PATHS.en.avatar,
      },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
    ],
  },
  transcript: {
    path: TOOL_PATHS.en.transcript,
    title: 'TikTok Transcript Generator — Extract Captions | OmniMux',
    description:
      'Paste a public TikTok video link to extract timestamped captions, copy plain text, or export TXT, SRT, and VTT files in your browser.',
    h1: 'TikTok Transcript Generator',
    subtitle:
      'Paste a public TikTok video link to extract captions with timestamps or plain text',
    stepsTitle: 'Extract a TikTok transcript in 3 steps',
    steps: [
      {
        title: 'Copy the video link',
        body: 'On the TikTok video, tap Share → Copy link, or paste the share text.',
      },
      {
        title: 'Extract captions',
        body: 'Click Get transcript to load published TikTok caption tracks and switch languages.',
      },
      {
        title: 'Copy or export',
        body: 'Switch between timestamps and plain text, filter lines, or download TXT, SRT, and VTT.',
      },
    ],
    faqTitle: 'FAQ',
    faq: EN_TRANSCRIPT_FAQ,
    related: [
      { label: 'TikTok Video Downloader', href: TOOL_PATHS.en.video },
      { label: 'TikTok Photo Downloader', href: TOOL_PATHS.en.photo },
      {
        label: 'TikTok Profile Picture Downloader',
        href: TOOL_PATHS.en.avatar,
      },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
    ],
  },
  avatar: {
    path: TOOL_PATHS.en.avatar,
    title: 'TikTok Profile Picture Downloader — HD Avatar | OmniMux',
    description:
      'Enter a public TikTok @username, profile URL, or share short link to preview and download the original high-definition square profile picture.',
    h1: 'TikTok Profile Picture Downloader',
    subtitle:
      'Enter a public @username, profile URL, or share link to save the original HD avatar',
    stepsTitle: 'Save a TikTok profile picture in 3 steps',
    steps: [
      {
        title: 'Copy handle or link',
        body: 'Copy the @username, profile URL, or any vm.tiktok.com share link from the creator account.',
      },
      {
        title: 'Fetch HD avatar',
        body: 'Paste it into the input box above and click Get avatar to load the original square image.',
      },
      {
        title: 'Save original image',
        body: 'Preview full size in your browser, then save the clean file directly to your device.',
      },
    ],
    faqTitle: 'FAQ',
    faq: [
      {
        q: 'Do I need to sign up or install anything?',
        a: 'No. Public profile lookups run right in your browser after a one-time Cloudflare check, and daily usage is shared across TikTok tools with a reset at 00:00 UTC.',
      },
      {
        q: 'Can I download avatars from private accounts?',
        a: 'No. Only publicly accessible TikTok profiles can be queried. Private, removed, or restricted accounts are not supported.',
      },
      {
        q: 'Why is an avatar sometimes smaller than 1080×1080?',
        a: 'The tool returns the largest original square file uploaded by the account owner. If the owner uploaded a smaller photo, it is not artificially upscaled.',
      },
      {
        q: 'Who owns the rights to a downloaded profile picture?',
        a: 'All rights belong to the original account owner. Save images only for authorized use or reference, and do not impersonate others or clone likenesses without permission.',
      },
      {
        q: 'Do you store the profile pictures or links I look up?',
        a: 'No image files are stored. Basic metadata is cached briefly up to 30 minutes alongside daily request counts to prevent abuse. See the privacy policy for details.',
      },
    ],
    related: [
      { label: 'TikTok Photo Downloader', href: TOOL_PATHS.en.photo },
      { label: 'TikTok Video Downloader', href: TOOL_PATHS.en.video },
      {
        label: 'TikTok Transcript Generator',
        href: TOOL_PATHS.en.transcript,
      },
      { label: 'All Tools', href: '/tools' },
      { label: 'AI Influencer Studio', href: '/ai-influencer-studio' },
    ],
  },
}
