import type { SearchPageManifest } from './runtime'

/** Browser-safe search metadata manifest emitted at build time, loaded lazily by app-main. */
export const browserSearchPages: SearchPageManifest = import.meta.env
  .OMNIMUX_SEARCH_PAGES
