export interface SearchPageFragments {
  head: string
  summary: string
  /** Alternate locale URLs for sitemap generation; omitted from browser JSON. */
  alternates?: { hreflang: string; path: string }[]
  /** Server-only complete documents; never serialize these into application JS. */
  documentHtml?: string
}

export interface SearchPageManifest {
  pages: Record<string, SearchPageFragments>
  private: SearchPageFragments
}

/** Resolve route metadata fragments from the compiled search manifest. */
export function resolveSearchPage(
  manifest: SearchPageManifest,
  pathname: string
): SearchPageFragments {
  const path = pathname.split(/[?#]/, 1)[0].replace(/\/+$/, '') || '/'
  // Inspiration share links reuse the gallery metadata; the server renders a
  // share-specific head on the initial load.
  if (path.startsWith('/s/')) {
    return manifest.pages['/inspiration'] ?? manifest.private
  }
  return manifest.pages[path] ?? manifest.private
}
