package controller

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/gin-gonic/gin"
)

// GetReferenceTemplates serves the pluggable built-in reference template catalog.
func GetReferenceTemplates(c *gin.Context) {
	slot := referencetemplates.Slot(strings.TrimSpace(c.Query("slot")))
	if slot != "" && !referencetemplates.ValidSlot(slot) {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "unsupported reference template slot",
		})
		return
	}

	facets := make(map[string]string)
	knownFacets := referencetemplates.KnownFacetKeys()
	for key, values := range c.Request.URL.Query() {
		if len(values) == 0 {
			continue
		}
		val := strings.TrimSpace(values[0])
		if val == "" {
			continue
		}
		if facetKey, ok := strings.CutPrefix(key, "facet."); ok && facetKey != "" {
			facets[facetKey] = val
			continue
		}
		if _, known := knownFacets[key]; known {
			facets[key] = val
		}
	}

	queryText := strings.TrimSpace(c.Query("q"))
	variant := strings.TrimSpace(c.Query("variant"))
	modality := strings.TrimSpace(c.Query("modality"))
	page := parsePositiveIntQuery(c.Query("page"))
	pageSize := parsePositiveIntQuery(c.Query("page_size"))

	view, err := referencetemplates.QueryCatalog(referencetemplates.QueryFilter{
		Slot:     slot,
		Q:        queryText,
		Variant:  variant,
		Modality: modality,
		Facets:   facets,
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "failed to load reference templates",
		})
		return
	}

	hasher := sha256.New()
	_, _ = fmt.Fprintf(hasher, "%s%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d", assetBrowseCacheNamespace, view.ETag, slot, variant, modality, queryText, view.Page, view.PageSize)
	facetKeys := make([]string, 0, len(facets))
	for k := range facets {
		facetKeys = append(facetKeys, k)
	}
	slices.Sort(facetKeys)
	for _, k := range facetKeys {
		_, _ = fmt.Fprintf(hasher, "\x00%s=%s", k, facets[k])
	}
	etag := fmt.Sprintf(`"%s-%x"`, view.ETag, hasher.Sum(nil)[:4])
	c.Header("ETag", etag)
	c.Header("Cache-Control", "public, max-age=60, must-revalidate")
	if common.ETagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    view,
	})
}

// GetReferenceTemplateByID serves metadata for a single reference template by ID.
func GetReferenceTemplateByID(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	view, err := referencetemplates.GetTemplate(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "reference template not found",
		})
		return
	}
	encoded, err := common.Marshal(view)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "failed to encode reference template",
		})
		return
	}
	etag := fmt.Sprintf(`"%s"`, influencerPresetDigest(encoded))
	c.Header("ETag", etag)
	c.Header("Cache-Control", "public, max-age=60, must-revalidate")
	if common.ETagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    view,
	})
}

func parsePositiveIntQuery(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	val, err := strconv.Atoi(trimmed)
	if err != nil || val <= 0 {
		return 0
	}
	return val
}

// GetReferenceTemplateAsset streams one validated template image asset or redirects
// to the trusted CDN asset URL (supports GET and HEAD).
func GetReferenceTemplateAsset(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	variant := strings.TrimSpace(c.Param("variant"))
	asset, err := referencetemplates.GetWebAsset(id, variant)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}

	c.Header("ETag", asset.ETag)
	c.Header("Cache-Control", "public, max-age=60, must-revalidate")
	c.Header("X-Content-Type-Options", "nosniff")
	if common.ETagMatches(c.GetHeader("If-None-Match"), asset.ETag) {
		c.Status(http.StatusNotModified)
		return
	}

	if asset.CDNURL != "" {
		c.Redirect(http.StatusFound, asset.CDNURL)
		return
	}

	c.Header("Content-Type", asset.ContentType)
	c.Header("Content-Length", strconv.Itoa(len(asset.Bytes)))
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	c.Data(http.StatusOK, asset.ContentType, asset.Bytes)
}
