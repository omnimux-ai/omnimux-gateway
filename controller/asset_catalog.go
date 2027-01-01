package controller

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/gin-gonic/gin"
)

func assetFailure(c *gin.Context, status int, message string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"success": false, "message": message})
}

func readAssetDirectory(c *gin.Context, surface string) (*referencetemplates.AssetCatalog, *referencetemplates.SurfaceIndex) {
	if markets, present := c.GetQueryArray("market"); present {
		market := markets[0]
		if len(markets) != 1 || market != referencetemplates.MarketCN && market != referencetemplates.MarketNonCN ||
			surface == "app" && market != referencetemplates.MarketCN ||
			surface != "app" && !strings.HasSuffix(c.FullPath(), "/items") {
			assetFailure(c, http.StatusBadRequest, "unsupported asset market")
			return nil, nil
		}
	}
	catalog, err := referencetemplates.CurrentCatalog(c.Request.Context())
	if err != nil {
		assetFailure(c, http.StatusServiceUnavailable, "asset catalog is unavailable")
		return nil, nil
	}
	view := catalog.Surface(surface)
	if view == nil {
		assetFailure(c, http.StatusBadRequest, "unsupported surface")
		return nil, nil
	}
	if version := c.Query("version"); version != "" && version != view.Version {
		assetFailure(c, http.StatusConflict, "asset catalog has changed")
		return nil, nil
	}
	return catalog, view
}

// List representations can change while the published catalog version stays
// fixed. Rotate this namespace when ordering or exposed facets change.
const assetBrowseCacheNamespace = "browse-weight-v1\x00"

func assetNotModified(c *gin.Context, version string) bool {
	sum := sha256.Sum256([]byte("market-v1\x00" + version + "\x00" + c.Request.URL.RequestURI()))
	tag := fmt.Sprintf(`W/"%x"`, sum[:16])
	c.Header("Cache-Control", "public, max-age=60, stale-while-revalidate=300")
	c.Header("ETag", tag)
	if !common.ETagMatches(c.GetHeader("If-None-Match"), tag) {
		return false
	}
	c.Status(http.StatusNotModified)
	return true
}

func GetAssetCatalog(c *gin.Context) {
	if _, view := readAssetDirectory(c, c.DefaultQuery("surface", "web")); view != nil && !assetNotModified(c, assetBrowseCacheNamespace+view.Version) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
	}
}

func GetAssetCollections(c *gin.Context) {
	if _, view := readAssetDirectory(c, c.DefaultQuery("surface", "web")); view != nil && !assetNotModified(c, view.Version) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"version": view.Version, "collections": view.Collections}})
	}
}

func GetAssetSnapshot(c *gin.Context) {
	if c.Query("surface") != "desktop" {
		assetFailure(c, http.StatusBadRequest, "desktop surface required")
		return
	}
	if _, view := readAssetDirectory(c, "desktop"); view != nil && !assetNotModified(c, view.Version) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"version": view.Version, "categories": view.Categories, "items": view.Items, "collections": view.Collections, "presets": view.Presets}})
	}
}

func GetAssetItem(c *gin.Context) {
	surface := c.DefaultQuery("surface", "web")
	catalog, view := readAssetDirectory(c, surface)
	if view == nil {
		return
	}
	item, found := catalog.FindVisible(c.Param("id"), surface)
	if !found {
		assetFailure(c, http.StatusNotFound, "asset not found")
		return
	}
	if !assetNotModified(c, view.Version) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"version": view.Version, "item": item}})
	}
}

var assetShuffleSeed = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func GetAssetItems(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, sizeErr := strconv.Atoi(c.DefaultQuery("page_size", "24"))
	if err != nil || sizeErr != nil || page < 1 || pageSize < 1 || pageSize > 60 {
		assetFailure(c, http.StatusBadRequest, "invalid asset pagination")
		return
	}
	// URL.Query silently discards malformed fields, including duplicate seeds.
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		assetFailure(c, http.StatusBadRequest, "invalid asset query")
		return
	}
	seed := query.Get("shuffle_seed")
	if query.Has("shuffle_seed") && (len(query["shuffle_seed"]) != 1 || !assetShuffleSeed.MatchString(seed)) {
		assetFailure(c, http.StatusBadRequest, "invalid asset shuffle seed")
		return
	}
	_, view := readAssetDirectory(c, c.DefaultQuery("surface", "web"))
	if view == nil {
		return
	}
	facets := map[string]string{}
	for k, values := range query {
		if key, ok := strings.CutPrefix(k, "facet."); ok && key != "" && len(values) > 0 {
			facets[key] = values[0]
		}
	}
	filter := referencetemplates.AssetFilter{
		QueryFilter: referencetemplates.QueryFilter{
			Q: c.Query("q"), Variant: c.Query("variant"), Modality: c.Query("modality"), Facets: facets, Page: page, PageSize: pageSize,
		},
		Category: c.Query("category"), Subcategory: c.Query("subcategory"), Usage: c.Query("usage"),
		MediaType: c.Query("media_type"), Market: c.Query("market"), Collection: c.Query("collection"),
		ShuffleSeed: seed,
	}
	if !assetNotModified(c, assetBrowseCacheNamespace+view.Version) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": view.Search(filter)})
	}
}

func ResolveAssets(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var req struct {
		Surface string                        `json:"surface"`
		Items   []referencetemplates.AssetRef `json:"items"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	if err != nil || common.Unmarshal(body, &req) != nil || len(req.Items) < 1 || len(req.Items) > 60 {
		assetFailure(c, http.StatusBadRequest, "expected 1 to 60 asset references")
		return
	}
	if req.Surface == "" {
		req.Surface = c.DefaultQuery("surface", "web")
	} else if surface, present := c.GetQuery("surface"); present && surface != req.Surface {
		assetFailure(c, http.StatusBadRequest, "conflicting asset surfaces")
		return
	}
	catalog, view := readAssetDirectory(c, req.Surface)
	if view == nil {
		return
	}
	results := make([]referencetemplates.ResolvedAsset, len(req.Items))
	for i, ref := range req.Items {
		if ref.AssetID == "" || ref.Revision == "" || ref.Usage == "" {
			assetFailure(c, http.StatusBadRequest, "incomplete asset reference")
			return
		}
		resolved, found := catalog.Resolve(req.Surface, ref)
		if !found {
			assetFailure(c, http.StatusNotFound, "asset reference is unavailable")
			return
		}
		results[i] = resolved
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"version": view.Version, "items": results}})
}
