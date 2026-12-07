package router

import (
	_ "embed"
	"html"
	"slices"
	"strings"
)

//go:embed umami-before-send.js
var umamiBeforeSendScript string

const umamiBeforeSendFn = "__omnimuxUmamiBeforeSend"

func isValidUmamiDomain(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if host != "localhost" && !strings.Contains(host, ".") {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for i := range len(label) {
			ch := label[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return false
			}
		}
	}
	return true
}

func normalizeUmamiDomains(raw string) string {
	var domains []string
	for token := range strings.SplitSeq(raw, ",") {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(token)), ".")
		if !isValidUmamiDomain(host) || slices.Contains(domains, host) {
			continue
		}
		domains = append(domains, host)
	}
	return strings.Join(domains, ",")
}

// fork: inject Umami only after SPA fragments and complete documents are assembled.
// Keep the existing environment contract and upstream ownership marker.
func injectWebUmami(page []byte, siteID, scriptURL, domains string) []byte {
	const placeholder = "<!--umami-->"
	const attribution = "<!--Umami QuantumNous-->"
	document := string(page)
	if strings.Contains(document, attribution) {
		return []byte(strings.ReplaceAll(document, placeholder, ""))
	}
	analytics := attribution + "\n"
	if siteID != "" {
		if scriptURL == "" {
			scriptURL = "https://analytics.umami.is/script.js"
		}
		var attrs strings.Builder
		attrs.WriteString(` defer src="`)
		attrs.WriteString(html.EscapeString(scriptURL))
		attrs.WriteString(`" data-website-id="`)
		attrs.WriteString(html.EscapeString(siteID))
		attrs.WriteByte('"')
		if normalizedDomains := normalizeUmamiDomains(domains); normalizedDomains != "" {
			attrs.WriteString(` data-domains="`)
			attrs.WriteString(html.EscapeString(normalizedDomains))
			attrs.WriteByte('"')
		}
		attrs.WriteString(` data-before-send="`)
		attrs.WriteString(umamiBeforeSendFn)
		attrs.WriteByte('"')
		analytics = `<script>` + strings.TrimSpace(umamiBeforeSendScript) + `</script><script` + attrs.String() + `></script>` + analytics
	}
	if strings.Contains(document, placeholder) {
		document = strings.Replace(document, placeholder, analytics, 1)
		return []byte(strings.ReplaceAll(document, placeholder, ""))
	}
	if before, after, ok := strings.Cut(document, "</head>"); ok {
		return []byte(before + analytics + "</head>" + after)
	}
	// An older fallback shell can lack head markers and must remain usable.
	return []byte(document + analytics)
}

func (pages *webSearchPages) injectUmami(siteID, scriptURL, domains string) {
	for path, page := range pages.public {
		pages.public[path] = injectWebUmami(page, siteID, scriptURL, domains)
	}
	pages.private = injectWebUmami(pages.private, siteID, scriptURL, domains)
	pages.unavailable = injectWebUmami(pages.unavailable, siteID, scriptURL, domains)
	pages.notFound = injectWebUmami(pages.notFound, "", "", "")
}
