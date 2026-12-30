package controller

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/webp"
)

const (
	influencerPublishElementMinDimPx    = 300
	influencerPublishElementMaxDimPx    = 8192
	influencerPublishElementMaxImgBytes = 16 << 20
	influencerPublishElementMaxWorkers  = 2
	influencerPublishElementPollEvery   = 2500 * time.Millisecond
	influencerPublishElementTaskTimeout = 3 * time.Minute
	influencerPublishExtractJobTimeout  = 8 * time.Minute
)

// canonicalPublishExtractElements defines the display and normalization order
// for the six admin template-publish extraction checkboxes.
var canonicalPublishExtractElements = []string{
	"hair",
	"accessory",
	"makeup",
	"costume",
	"scene",
	"furniture",
}

// InfluencerPublishExtractedElement reports the per-element extraction and cloud
// asset ingestion outcome attached to publish-link responses and async job rows.
type InfluencerPublishExtractedElement struct {
	Element  string `json:"element"`
	Status   string `json:"status"` // queued | running | ingested | skipped | failed
	AssetID  string `json:"asset_id,omitempty"`
	Title    string `json:"title,omitempty"`
	ThumbURL string `json:"thumb_url,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// publishElementExtractRequest carries the inputs needed to extract one studio
// reference image for a single element slot from a sampled video frame.
type publishElementExtractRequest struct {
	Surface    string
	TemplateID string
	Slot       string
	Prompt     string
	FrameBytes []byte
	UserID     int
	Driver     storage.StorageDriver
	GinCtx     *gin.Context
}

// influencerPublishExtractElementImageFn runs one element image extraction.
// Tests replace it to stay network-free and provider-free.
var influencerPublishExtractElementImageFn = runExplorePublishElementExtractImage

func normalizeAdminPublishExtractElements(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	selected := make(map[string]bool, len(raw))
	for _, entry := range raw {
		key := strings.ToLower(strings.TrimSpace(entry))
		if key == "" {
			continue
		}
		switch key {
		case "outfit":
			key = "costume"
		case "prop":
			key = "furniture"
		}
		if !slices.Contains(canonicalPublishExtractElements, key) {
			return nil, fmt.Errorf("unsupported extract_elements value: %s", entry)
		}
		selected[key] = true
	}
	if len(selected) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(selected))
	for _, key := range canonicalPublishExtractElements {
		if selected[key] {
			out = append(out, key)
		}
	}
	return out, nil
}

func initialExtractedElementStates(elements []string) []InfluencerPublishExtractedElement {
	if len(elements) == 0 {
		return nil
	}
	out := make([]InfluencerPublishExtractedElement, len(elements))
	for i, key := range elements {
		out[i] = InfluencerPublishExtractedElement{
			Element: key,
			Status:  "queued",
		}
	}
	return out
}

func cloneExtractedElements(items []InfluencerPublishExtractedElement) []InfluencerPublishExtractedElement {
	if items == nil {
		return nil
	}
	return slices.Clone(items)
}

func sanitizeExtractReason(raw, fallback string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\u00b7", " "))
	if cleaned == "" {
		return fallback
	}
	runes := []rune(cleaned)
	if len(runes) > 60 {
		cleaned = strings.TrimSpace(string(runes[:60]))
	}
	return cleaned
}

func sniffExtractedElementImage(data []byte) (mimeType, ext string, width, height int, err error) {
	if len(data) == 0 || len(data) > influencerPublishElementMaxImgBytes {
		return "", "", 0, 0, errors.New("提取图片体积异常")
	}
	cfg, format, decErr := image.DecodeConfig(bytes.NewReader(data))
	if decErr != nil {
		return "", "", 0, 0, errors.New("提取图片无法解码")
	}
	switch strings.ToLower(format) {
	case "png":
		mimeType, ext = "image/png", "png"
	case "jpeg", "jpg":
		mimeType, ext = "image/jpeg", "jpg"
	case "webp":
		mimeType, ext = "image/webp", "webp"
	default:
		return "", "", 0, 0, errors.New("提取图片格式不支持")
	}
	if cfg.Width < influencerPublishElementMinDimPx || cfg.Height < influencerPublishElementMinDimPx ||
		cfg.Width > influencerPublishElementMaxDimPx || cfg.Height > influencerPublishElementMaxDimPx {
		return "", "", cfg.Width, cfg.Height, errors.New("提取图片尺寸不满足素材库要求")
	}
	return mimeType, ext, cfg.Width, cfg.Height, nil
}

func buildDynamicExtractedAssetID(slot, templateID, imgSHA256 string) string {
	tplDigest := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(templateID))))
	tplShort := hex.EncodeToString(tplDigest[:4])
	imgShort := imgSHA256
	if len(imgShort) > 8 {
		imgShort = imgShort[:8]
	}
	id := "dyn-" + slot + "-" + tplShort + "-" + imgShort
	if len(id) > 64 {
		id = id[:64]
	}
	return strings.ToLower(id)
}

func runExplorePublishElementExtractImage(ctx context.Context, req publishElementExtractRequest) ([]byte, error) {
	if req.Driver == nil {
		return nil, errors.New("存储服务不可用")
	}
	if len(req.FrameBytes) == 0 {
		return nil, errors.New("缺少可用的视频帧画面")
	}
	if req.GinCtx == nil || model.DB == nil {
		return nil, errors.New("生图队列服务暂不可用")
	}
	resolvedGroup, routeOK := resolveInfluencerCLIImageModelGroupForSurface(req.GinCtx, styleExtractModel, service.InfluencerSurface(req.Surface))
	if !routeOK || resolvedGroup == "" {
		return nil, errors.New("素材提取生图通道暂不可用")
	}

	var randBuf [6]byte
	_, _ = rand.Read(randBuf[:])
	tmpKey := fmt.Sprintf("influencer/publish-extract-tmp/%s-%s-%s.jpg", req.TemplateID, req.Slot, hex.EncodeToString(randBuf[:]))
	if _, err := req.Driver.Upload(ctx, tmpKey, req.FrameBytes, "image/jpeg"); err != nil {
		return nil, errors.New("上传参考帧失败")
	}
	defer func() {
		delCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = req.Driver.Delete(delCtx, tmpKey)
	}()

	sourceURL := strings.TrimSpace(req.Driver.GetPublicURL(tmpKey))
	if sourceURL == "" || !strings.HasPrefix(strings.ToLower(sourceURL), "https://") {
		return nil, errors.New("参考帧公网地址不可用")
	}

	out := map[string]any{
		"model":      styleExtractModel,
		"prompt":     req.Prompt,
		"image_urls": []string{sourceURL},
		"size":       styleExtractAspectRatio,
		"resolution": styleExtractResolution,
		"version":    styleExtractModelVersion,
		"n":          1,
	}
	meta := map[string]any{
		"kind":        influencerTaskKindStyleExtract,
		"dimension":   req.Slot,
		"model":       styleExtractModel,
		"surface":     req.Surface,
		"image_url":   sourceURL,
		"image_urls":  []string{sourceURL},
		"size":        styleExtractAspectRatio,
		"resolution":  strings.ToUpper(styleExtractResolution),
		"source_kind": "video_frame",
	}

	task, err := buildInfluencerGenerationTask(req.UserID, resolvedGroup, "/pg/images/edits", ActionInfluencerSheet, out, meta, "")
	if err != nil {
		return nil, errors.New("创建提取任务失败")
	}
	task.PrivateData.GenerationQueue.Routing = &model.GenerationRoutingPolicy{
		Mode:        model.GenerationRoutingGroup,
		Groups:      []string{resolvedGroup},
		MaxAttempts: influencerGenerationAttemptLimit(),
	}
	if service.UsesSharedAppBilling(service.InfluencerSurface(req.Surface)) {
		task.PrivateData.GenerationQueue.BillingSurface = "app"
	}
	if apiErr := checkInfluencerGenerationFunding(req.GinCtx, task, out, meta); apiErr != nil {
		return nil, errors.New("账号额度校验未通过，无法提取素材")
	}
	if err := task.InsertWithContext(ctx); err != nil {
		return nil, errors.New("提交提取任务失败")
	}
	if _, _, err := service.EnqueueSystemTask(model.SystemTaskTypeGenerationQueue, nil); err != nil {
		common.SysError("publish-link element extract wakeup failed: " + err.Error())
	}

	pollCtx, cancel := context.WithTimeout(ctx, influencerPublishElementTaskTimeout)
	defer cancel()
	ticker := time.NewTicker(influencerPublishElementPollEvery)
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			return nil, errors.New("素材提取超时")
		case <-ticker.C:
			current, exists, qErr := model.GetByTaskId(req.UserID, task.TaskID)
			if qErr != nil || !exists || current == nil {
				continue
			}
			if current.Status == model.TaskStatusFailure {
				return nil, errors.New(sanitizeExtractReason(current.FailReason, "素材提取任务失败"))
			}
			if current.Status != model.TaskStatusSuccess {
				continue
			}
			return readExtractedElementTaskImage(pollCtx, req.GinCtx, current)
		}
	}
}

func readExtractedElementTaskImage(ctx context.Context, ginCtx *gin.Context, task *model.Task) ([]byte, error) {
	keys := []string{"image"}
	if artifacts, err := projectTaskArtifacts(task); err == nil {
		for _, art := range artifacts {
			if art.Type == "image" && art.Key != "" && !slices.Contains(keys, art.Key) {
				keys = append(keys, art.Key)
			}
		}
	}
	for _, key := range keys {
		if data, _, err := service.ReadTaskArtifact(ctx, task, key, influencerPublishElementMaxImgBytes); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	if taskHasPluginExecution(task) {
		if adaptor, err := initTaskArtifactAdaptor(task); err == nil {
			if provider, ok := adaptor.(relaychannel.TaskContentRequestProvider); ok {
				for _, key := range keys {
					descriptor, dErr := provider.BuildContentRequest(ctx, task, key, relaychannel.TaskArtifactClientRequest{Method: http.MethodGet})
					if dErr != nil || descriptor == nil {
						continue
					}
					if buffered, bErr := fetchTaskMediaForPersistContext(ctx, ginCtx, task, descriptor, influencerPublishElementMaxImgBytes, nil); bErr == nil && buffered != nil && len(buffered.data) > 0 {
						return buffered.data, nil
					}
				}
			}
		}
	}
	rawURL := strings.TrimSpace(task.GetRawUpstreamURL())
	if rawURL == "" {
		return nil, errors.New("提取任务未返回图片结果")
	}
	if err := service.CheckInfluencerReferenceURL(rawURL); err != nil {
		return nil, errors.New("提取结果地址校验失败")
	}
	client := service.NewInfluencerReferenceHTTPClient()
	defer client.CloseIdleConnections()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("拉取提取图片失败")
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, errors.New("拉取提取图片失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取提取图片失败 (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, influencerPublishElementMaxImgBytes+1))
	if err != nil || len(data) == 0 || len(data) > influencerPublishElementMaxImgBytes {
		return nil, errors.New("提取图片下载异常")
	}
	return data, nil
}

func extractAndIngestTemplateElements(
	ctx context.Context,
	in explorePublishPipelineInput,
	templateID string,
	videoPath string,
	prepared service.PreparedTemplateMedia,
	recognized []service.RecognizedTemplateElement,
	onProgress func([]InfluencerPublishExtractedElement),
) []InfluencerPublishExtractedElement {
	requested := in.extractElements
	if len(requested) == 0 {
		return nil
	}

	byElement := make(map[string]service.RecognizedTemplateElement, len(recognized))
	for _, item := range recognized {
		byElement[item.Element] = item
	}

	states := initialExtractedElementStates(requested)
	var stateMu sync.Mutex
	emit := func() {
		if onProgress == nil {
			return
		}
		stateMu.Lock()
		snapshot := cloneExtractedElements(states)
		stateMu.Unlock()
		onProgress(snapshot)
	}

	type workItem struct {
		idx        int
		slot       string
		elem       service.RecognizedTemplateElement
		frameBytes []byte
		prompt     string
	}
	work := make([]workItem, 0, len(requested))
	for i, slot := range requested {
		elem, found := byElement[slot]
		if !found || !elem.Visible {
			reason := "画面中该元素不明显或被遮挡"
			if found && strings.TrimSpace(elem.SkipReason) != "" {
				reason = sanitizeExtractReason(elem.SkipReason, reason)
			}
			states[i].Status = "skipped"
			states[i].Reason = reason
			continue
		}
		prompt, ok := elementExtractPromptForSlot(slot)
		if !ok {
			states[i].Status = "skipped"
			states[i].Reason = "暂不支持该元素类型提取"
			continue
		}

		frameIdx := max(0, elem.BestFrameIndex-1)
		var frameBytes []byte
		if videoPath != "" && frameIdx < len(prepared.SampledFrameTimes) {
			if hiRes, err := service.ExtractHighResTemplateFrame(ctx, videoPath, prepared.SampledFrameTimes[frameIdx]); err == nil && len(hiRes) > 0 {
				frameBytes = hiRes
			}
		}
		if len(frameBytes) == 0 && frameIdx < len(prepared.SampledFrames) {
			frameBytes = prepared.SampledFrames[frameIdx]
		}
		if len(frameBytes) == 0 {
			frameBytes = prepared.CoverBytes
		}
		if len(frameBytes) == 0 {
			states[i].Status = "failed"
			states[i].Reason = "未获取到可用的视频参考帧"
			continue
		}
		work = append(work, workItem{idx: i, slot: slot, elem: elem, frameBytes: frameBytes, prompt: prompt})
	}
	emit()

	if len(work) == 0 {
		return states
	}

	sem := make(chan struct{}, influencerPublishElementMaxWorkers)
	var wg sync.WaitGroup
	var assetsMu sync.Mutex
	ingestedAssets := make([]referencetemplates.Asset, 0, len(work))
	ingestedIdxByAssetID := make(map[string]int, len(work))

	for _, w := range work {
		wg.Go(func() {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				stateMu.Lock()
				states[w.idx].Status = "failed"
				states[w.idx].Reason = "提取任务超时"
				stateMu.Unlock()
				emit()
				return
			}

			stateMu.Lock()
			states[w.idx].Status = "running"
			stateMu.Unlock()
			emit()

			imgBytes, err := influencerPublishExtractElementImageFn(ctx, publishElementExtractRequest{
				Surface:    in.surface,
				TemplateID: templateID,
				Slot:       w.slot,
				Prompt:     w.prompt,
				FrameBytes: w.frameBytes,
				UserID:     in.userID,
				Driver:     in.driver,
				GinCtx:     in.ginCtx,
			})
			if err != nil {
				stateMu.Lock()
				states[w.idx].Status = "failed"
				states[w.idx].Reason = sanitizeExtractReason(err.Error(), "素材提取失败")
				stateMu.Unlock()
				emit()
				return
			}

			mimeType, ext, width, height, sniffErr := sniffExtractedElementImage(imgBytes)
			if sniffErr != nil {
				stateMu.Lock()
				states[w.idx].Status = "failed"
				states[w.idx].Reason = sniffErr.Error()
				stateMu.Unlock()
				emit()
				return
			}

			imgSum := sha256.Sum256(imgBytes)
			imgSHA := hex.EncodeToString(imgSum[:])
			revision := imgSHA[:16]
			assetID := buildDynamicExtractedAssetID(w.slot, templateID, imgSHA)

			mediaKey := fmt.Sprintf("asset-catalog/v1/media/dyn/%s/%s.%s", assetID, revision, ext)
			mediaURL, okURL := referencetemplates.CatalogMediaPublicURL(in.driver, mediaKey)
			if !okURL {
				stateMu.Lock()
				states[w.idx].Status = "failed"
				states[w.idx].Reason = "素材库媒体地址未配置"
				stateMu.Unlock()
				emit()
				return
			}
			if _, err := in.driver.Upload(ctx, mediaKey, imgBytes, mimeType); err != nil {
				stateMu.Lock()
				states[w.idx].Status = "failed"
				states[w.idx].Reason = "上传提取素材失败"
				stateMu.Unlock()
				emit()
				return
			}

			thumbURL := ""
			if thumb, tErr := service.GenerateImageThumbnail(ctx, imgBytes); tErr == nil && thumb != nil && len(thumb.Data) > 0 {
				thumbKey := fmt.Sprintf("asset-catalog/v1/thumbs/dyn/%s/%s.webp", assetID, revision)
				if candidateURL, okThumb := referencetemplates.CatalogMediaPublicURL(in.driver, thumbKey); okThumb {
					if _, uErr := in.driver.Upload(ctx, thumbKey, thumb.Data, "image/webp"); uErr == nil {
						thumbURL = candidateURL
					}
				}
			}

			asset := referencetemplates.Asset{
				TemplateView: referencetemplates.TemplateView{
					ID:             assetID,
					Slot:           referencetemplates.Slot(w.slot),
					Title:          w.elem.TitleEN,
					TitleZH:        w.elem.TitleZH,
					Tags:           w.elem.Tags,
					Facets:         map[string]string{"gender": "female", "source": "template_extract"},
					Aspect:         styleExtractAspectRatio,
					Safety:         "sfw",
					Origin:         "admin-video-extract",
					DefaultVariant: "front",
					ThumbURL:       thumbURL,
					Variants: []referencetemplates.VariantView{
						{
							Key:    "front",
							Label:  "Front",
							URL:    mediaURL,
							SHA256: imgSHA,
							Width:  width,
							Height: height,
							Format: ext,
						},
					},
				},
				Market:      referencetemplates.MarketCN,
				Revision:    revision,
				Category:    w.slot,
				SubCategory: w.elem.SubCategory,
				MediaType:   "image",
				MediaURL:    mediaURL,
				Usages:      []string{"preview", w.slot, "save", "share"},
				Surfaces:    []string{"app", "web", "desktop", "cli"},
			}

			assetsMu.Lock()
			ingestedAssets = append(ingestedAssets, asset)
			ingestedIdxByAssetID[assetID] = w.idx
			assetsMu.Unlock()

			stateMu.Lock()
			states[w.idx].AssetID = assetID
			states[w.idx].Title = w.elem.TitleZH
			if thumbURL != "" {
				states[w.idx].ThumbURL = thumbURL
			} else {
				states[w.idx].ThumbURL = mediaURL
			}
			stateMu.Unlock()
		})
	}
	wg.Wait()

	if len(ingestedAssets) > 0 {
		if err := referencetemplates.UpsertDynamicAssets(ctx, in.driver, ingestedAssets); err != nil {
			common.SysError("publish-link dynamic asset upsert failed: " + err.Error())
			stateMu.Lock()
			for _, asset := range ingestedAssets {
				idx := ingestedIdxByAssetID[asset.ID]
				states[idx].Status = "failed"
				states[idx].Reason = "写入云端素材库失败"
				states[idx].AssetID = ""
			}
			stateMu.Unlock()
		} else {
			stateMu.Lock()
			for _, asset := range ingestedAssets {
				idx := ingestedIdxByAssetID[asset.ID]
				states[idx].Status = "ingested"
				states[idx].Reason = ""
			}
			stateMu.Unlock()
		}
	}
	emit()
	return states
}
