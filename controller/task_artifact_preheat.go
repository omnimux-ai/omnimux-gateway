package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/service"
)

// fork: generated videos are persisted on first use, but a user should not pay
// that first fetch at playback time. A bounded background queue warms the
// newest video artifacts of a task list — video first, then its cover — so the
// media element opens straight from our own object store.
const (
	// taskVideoArtifactKey is the artifact key every video plugin projects.
	taskVideoArtifactKey = "video"
	// maxTaskVideoPersistBytes bounds one buffered video. A larger stream keeps
	// the upstream proxy path instead of being held in memory.
	maxTaskVideoPersistBytes int64 = 256 << 20
	// maxTaskVideoDerivedBytes bounds local ffprobe/ffmpeg extraction so large
	// upscaled videos stay persisted without stalling on derived cover/metadata work.
	maxTaskVideoDerivedBytes int64 = 64 << 20

	taskArtifactPreheatWorkers = 2
	taskArtifactPreheatQueue   = 32
	// taskVideoDerivedQueue stays tiny on purpose: each queued job pins one
	// buffered video until a worker takes it.
	taskVideoDerivedQueue           = 2
	taskArtifactPreheatListLimit    = 6
	taskArtifactPreheatTimeout      = 3 * time.Minute
	taskVideoDerivedTimeout         = 30 * time.Second
	motionPreSuccessMuxTimeout      = 90 * time.Second
	motionPreSuccessFaceLockTimeout = 180 * time.Second
	motionFaceLockMuxHeadroom       = 45 * time.Second
	motionFaceLockMinBudget         = 5 * time.Second

	// Poster probes answer the list request: they run concurrently and give up
	// together, so a slow object store cannot stretch the response.
	taskArtifactPosterProbeConcurrency = 8
	taskArtifactPosterProbeBudget      = 800 * time.Millisecond
)

type taskArtifactPreheatJob struct {
	task *model.Task
}

var scheduleTaskArtifactPreheat = preheatTaskArtifacts

var (
	taskArtifactPreheatOnce sync.Once
	taskArtifactPreheatCh   chan taskArtifactPreheatJob
	taskArtifactPreheatWG   sync.WaitGroup
	// taskArtifactPreheatInflight keeps one job per task: list polling repeats
	// every couple of seconds and must not queue the same video repeatedly.
	taskArtifactPreheatInflight sync.Map
)

func waitForTaskArtifactPreheatIdle() {
	taskArtifactPreheatWG.Wait()
}

func startTaskArtifactPreheat() {
	taskArtifactPreheatCh = make(chan taskArtifactPreheatJob, taskArtifactPreheatQueue)
	for i := 0; i < taskArtifactPreheatWorkers; i++ {
		go taskArtifactPreheatWorker()
	}
}

func taskArtifactPreheatWorker() {
	for job := range taskArtifactPreheatCh {
		func(task *model.Task) {
			defer taskArtifactPreheatWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), taskArtifactPreheatTimeout)
			if taskNativeMultiImagePreheatCandidate(task) {
				preheatTaskNativeImages(ctx, task)
			} else if err := preheatTaskVideoArtifact(ctx, task); err != nil {
				logger.LogWarn(ctx, fmt.Sprintf("task %s artifact preheat failed: %v", task.TaskID, err))
			}
			cancel()
			taskArtifactPreheatInflight.Delete(task.TaskID)
		}(job.task)
	}
}

// preheatTaskArtifacts schedules warming for the newest video tasks of one list
// response. It never blocks the request and silently drops work when the queue
// is full: a cold artifact is still persisted on first playback.
func preheatTaskArtifacts(tasks []*model.Task) {
	if len(tasks) == 0 {
		return
	}
	taskArtifactPreheatOnce.Do(startTaskArtifactPreheat)
	scheduled := 0
	for _, task := range tasks {
		if scheduled >= taskArtifactPreheatListLimit {
			return
		}
		if !taskArtifactPreheatCandidate(task) {
			continue
		}
		if _, loaded := taskArtifactPreheatInflight.LoadOrStore(task.TaskID, struct{}{}); loaded {
			continue
		}
		taskArtifactPreheatWG.Add(1)
		select {
		case taskArtifactPreheatCh <- taskArtifactPreheatJob{task: task}:
			scheduled++
		default:
			taskArtifactPreheatInflight.Delete(task.TaskID)
			taskArtifactPreheatWG.Done()
			return
		}
	}
}

func motionPreSuccessPostprocessTimeout() time.Duration {
	if service.InfluencerMotionFaceLockEnabled() {
		return motionPreSuccessFaceLockTimeout
	}
	return motionPreSuccessMuxTimeout
}

// applyDepthMotionFaceLockBytes runs optional post-generation face locking on human
// depth-motion outputs prior to audio muxing, failing open on any sidecar error.
func applyDepthMotionFaceLockBytes(ctx context.Context, task *model.Task, rawBytes []byte, rawMime string) ([]byte, string, string) {
	if !service.InfluencerMotionFaceLockEnabled() {
		return rawBytes, rawMime, service.MotionFaceLockStatusSkippedDisabled
	}
	var inputMeta struct {
		CharacterType    string   `json:"subject_character_type"`
		SubjectImageURL  string   `json:"subject_image_url"`
		SubjectImageURLs []string `json:"subject_image_urls"`
	}
	if strings.TrimSpace(task.Properties.Input) != "" {
		_ = common.Unmarshal([]byte(task.Properties.Input), &inputMeta)
	}
	charType := strings.ToLower(strings.TrimSpace(inputMeta.CharacterType))
	if charType != "" && charType != "human" {
		return rawBytes, rawMime, service.MotionFaceLockStatusSkippedNonHuman
	}
	srcURL := strings.TrimSpace(inputMeta.SubjectImageURL)
	if srcURL == "" && len(inputMeta.SubjectImageURLs) > 0 {
		srcURL = strings.TrimSpace(inputMeta.SubjectImageURLs[0])
	}
	if srcURL == "" || !strings.HasPrefix(strings.ToLower(srcURL), "https://") {
		return rawBytes, rawMime, service.MotionFaceLockStatusSkippedNoSource
	}
	lockCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		budget := time.Until(deadline) - motionFaceLockMuxHeadroom
		if budget < motionFaceLockMinBudget {
			logger.LogWarn(ctx, common.LogText("task %s motion face lock skipped (insufficient deadline headroom); preserving unlocked video (%s)", task.TaskID, service.MotionFaceLockStatusDegradedUnlocked))
			return rawBytes, rawMime, service.MotionFaceLockStatusDegradedUnlocked
		}
		var cancel context.CancelFunc
		lockCtx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	lockedBytes, status, err := service.InfluencerMotionFaceLocker(lockCtx, rawBytes, srcURL)
	if err != nil || len(lockedBytes) == 0 {
		logger.LogWarn(ctx, common.LogText("task %s motion face lock failed (%v); preserving unlocked video (%s)", task.TaskID, err, service.MotionFaceLockStatusDegradedUnlocked))
		return rawBytes, rawMime, service.MotionFaceLockStatusDegradedUnlocked
	}
	if status == service.MotionFaceLockStatusSkippedNoFace {
		return rawBytes, rawMime, status
	}
	return lockedBytes, "video/mp4", status
}

// muxDepthMotionVideoBytes restores the reference video's audio track onto a
// depth-motion video output when present.
func muxDepthMotionVideoBytes(ctx context.Context, task *model.Task, rawBytes []byte, rawMime string) ([]byte, string, string) {
	var inputMeta struct {
		PreparedVideoURL string `json:"prepared_video_url"`
		VideoURL         string `json:"video_url"`
	}
	if strings.TrimSpace(task.Properties.Input) != "" {
		_ = common.Unmarshal([]byte(task.Properties.Input), &inputMeta)
	}
	refURL := strings.TrimSpace(inputMeta.PreparedVideoURL)
	if refURL == "" {
		refURL = strings.TrimSpace(inputMeta.VideoURL)
	}

	finalBytes := rawBytes
	finalMime := rawMime
	muxStatus := service.MotionAudioMuxStatusDegradedSilent

	var lastMuxErr error
	for range 2 {
		if ctx.Err() != nil {
			lastMuxErr = ctx.Err()
			break
		}
		if refURL == "" {
			lastMuxErr = errors.New("missing prepared reference video URL")
			break
		}
		refBytes, refErr := service.ReadFrozenInfluencerReferenceVideo(ctx, task.UserId, refURL)
		if refErr != nil {
			lastMuxErr = refErr
			continue
		}
		muxedBytes, status, muxErr := service.InfluencerMotionAudioMuxer(ctx, rawBytes, refBytes)
		if muxErr != nil {
			lastMuxErr = muxErr
			continue
		}
		finalBytes = muxedBytes
		if status != service.MotionAudioMuxStatusSkippedNoAudio {
			finalMime = "video/mp4"
		}
		muxStatus = status
		lastMuxErr = nil
		break
	}
	if lastMuxErr != nil {
		logger.LogWarn(ctx, common.LogText("task %s motion audio mux failed (%v); persisting silent upstream video (%s)", task.TaskID, lastMuxErr, muxStatus))
	}
	return finalBytes, finalMime, muxStatus
}

// FinalizeCompletedTaskArtifactBeforeSuccess runs synchronously right before a
// depth-motion or synthesized post-upscale task transitions to SUCCESS so the
// durable artifact is stored before any client receives a completed video.
func FinalizeCompletedTaskArtifactBeforeSuccess(ctx context.Context, task *model.Task) error {
	if task == nil || task.Action != ActionInfluencerMotion {
		return nil
	}
	if pu := task.PrivateData.PostUpscale; pu != nil && (pu.State == model.PostUpscaleStateStage2Polling || pu.State == model.PostUpscaleStateStage2Finalizing) {
		claimTS, claimed, claimErr := claimPostUpscaleStage2Finalizing(ctx, task)
		if claimErr != nil {
			return claimErr
		}
		if !claimed {
			return service.ErrPostUpscaleClaimLost
		}
		pu.State = model.PostUpscaleStateStage2Finalizing
		pu.Stage2FinalizingAt = claimTS
		finalizeCtx, cancel := context.WithTimeout(ctx, motionPreSuccessMuxTimeout)
		defer cancel()
		if !(pu.Stage2ArtifactStored && service.IsTaskArtifactStored(task, taskVideoArtifactKey)) {
			descriptor, err := taskVideoContentDescriptor(finalizeCtx, task)
			if err != nil {
				_ = releasePostUpscaleStage2Finalizing(ctx, task, claimTS)
				return err
			}
			buffered, err := fetchTaskMediaForPersistContext(finalizeCtx, nil, task, descriptor, maxTaskVideoPersistBytes, nil)
			if err != nil {
				_ = releasePostUpscaleStage2Finalizing(ctx, task, claimTS)
				return err
			}
			if len(buffered.data) == 0 {
				_ = releasePostUpscaleStage2Finalizing(ctx, task, claimTS)
				return errors.New("upstream returned an empty video")
			}
			if _, err := service.PersistTaskArtifact(finalizeCtx, task, taskVideoArtifactKey, buffered.mimeType, buffered.data); err != nil {
				_ = releasePostUpscaleStage2Finalizing(ctx, task, claimTS)
				return err
			}
			if int64(len(buffered.data)) <= maxTaskVideoDerivedBytes {
				persistTaskOutputVideoMetadata(finalizeCtx, task, buffered.data)
				if err := service.PersistVideoArtifactPoster(finalizeCtx, task, buffered.data); err != nil {
					logger.LogWarn(finalizeCtx, common.LogText("task %s poster persist failed during Stage 2 finalize: %v", task.TaskID, err))
				}
			}
		}
		pu.Stage2ArtifactStored = true
		pu.State = model.PostUpscaleStateSucceeded
		pu.DeliveredResolution = pu.TargetResolution
		if pu.DeliveredResolution == "" {
			pu.DeliveredResolution = "1080p"
		}
		pu.Stage2CompletedAt = postUpscaleNow().Unix()
		return nil
	}
	if task.PrivateData.MotionPreparation == nil ||
		task.PrivateData.MotionPreparation.Path != model.GenerationMotionPathDepth {
		return nil
	}
	if service.IsTaskArtifactStored(task, taskVideoArtifactKey) {
		return nil
	}
	muxCtx, cancel := context.WithTimeout(ctx, motionPreSuccessPostprocessTimeout())
	defer cancel()

	descriptor, err := taskVideoContentDescriptor(muxCtx, task)
	if err != nil {
		return err
	}
	buffered, err := fetchTaskMediaForPersistContext(muxCtx, nil, task, descriptor, maxTaskVideoPersistBytes, nil)
	if err != nil {
		return err
	}
	if len(buffered.data) == 0 {
		return errors.New("upstream returned an empty video")
	}

	processedBytes, processedMime, faceLockStatus := applyDepthMotionFaceLockBytes(muxCtx, task, buffered.data, buffered.mimeType)
	task.PrivateData.MotionFaceLockStatus = faceLockStatus

	finalBytes, finalMime, muxStatus := muxDepthMotionVideoBytes(muxCtx, task, processedBytes, processedMime)
	task.PrivateData.MotionAudioMuxStatus = muxStatus

	if _, err := service.PersistTaskArtifact(muxCtx, task, taskVideoArtifactKey, finalMime, finalBytes); err != nil {
		return err
	}
	if int64(len(finalBytes)) <= maxTaskVideoDerivedBytes {
		persistTaskOutputVideoMetadata(muxCtx, task, finalBytes)
		if err := service.PersistVideoArtifactPoster(muxCtx, task, finalBytes); err != nil {
			logger.LogWarn(muxCtx, common.LogText("task %s poster persist failed during pre-success finalize: %v", task.TaskID, err))
		}
	}
	return nil
}

// ScheduleCompletedTaskArtifactPersist queues one newly succeeded task so its
// temporary upstream video or multi-layer image artifacts are copied into
// durable object storage immediately on completion rather than waiting for the
// first UI poll/playback.
func ScheduleCompletedTaskArtifactPersist(_ context.Context, task *model.Task) {
	isVideoCandidate := taskArtifactPreheatCandidate(task) && !task.IsImageTask() && task.Platform != constant.TaskPlatformSuno
	isMultiImageCandidate := taskNativeMultiImagePreheatCandidate(task)
	if !isVideoCandidate && !isMultiImageCandidate {
		return
	}
	taskArtifactPreheatOnce.Do(startTaskArtifactPreheat)
	if _, loaded := taskArtifactPreheatInflight.LoadOrStore(task.TaskID, struct{}{}); loaded {
		return
	}
	taskArtifactPreheatWG.Add(1)
	select {
	case taskArtifactPreheatCh <- taskArtifactPreheatJob{task: task}:
	default:
		taskArtifactPreheatInflight.Delete(task.TaskID)
		taskArtifactPreheatWG.Done()
	}
}

func taskNativeMultiImagePreheatCandidate(task *model.Task) bool {
	return task != nil &&
		task.Status == model.TaskStatusSuccess &&
		task.ResultRetrievable() &&
		!taskHasPluginExecution(task) &&
		legacyImageAvailable(task) &&
		len(task.GetRawUpstreamURLs()) > 1
}

// preheatTaskNativeImages copies every layer of a completed native multi-image
// task (such as layer decomposition) into durable object storage in order. A
// failure on one layer logs a warning and continues so remaining layers still
// persist before expiring upstream links vanish.
func preheatTaskNativeImages(ctx context.Context, task *model.Task) {
	for _, img := range legacyImageArtifacts(task, false) {
		if ctx.Err() != nil {
			logger.LogWarn(ctx, fmt.Sprintf("task %s image preheat cancelled at %s: %v", task.TaskID, img.key, ctx.Err()))
			return
		}
		if strings.TrimSpace(img.rawURL) == "" || service.IsTaskArtifactStored(task, img.key) {
			continue
		}
		descriptor := &relaychannel.TaskContentRequest{
			URL:            img.rawURL,
			Method:         http.MethodGet,
			Credentialless: true,
		}
		buffered, err := fetchTaskMediaForPersistContext(ctx, nil, task, descriptor, service.ImageThumbnailMaxInputBytes, nil)
		if err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("task %s artifact %s preheat fetch failed: %v", task.TaskID, img.key, err))
			continue
		}
		if len(buffered.data) == 0 {
			logger.LogWarn(ctx, fmt.Sprintf("task %s artifact %s preheat returned empty image", task.TaskID, img.key))
			continue
		}
		mimeType, ok := resolveSafeLegacyImageMIME(buffered.mimeType, buffered.data)
		if !ok {
			logger.LogWarn(ctx, fmt.Sprintf("task %s artifact %s preheat rejected unsupported image mime %q", task.TaskID, img.key, buffered.mimeType))
			continue
		}
		if _, err := service.PersistTaskArtifact(ctx, task, img.key, mimeType, buffered.data); err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("task %s artifact %s preheat persist failed: %v", task.TaskID, img.key, err))
		}
	}
}

func taskArtifactPreheatCandidate(task *model.Task) bool {
	return task != nil &&
		task.Status == model.TaskStatusSuccess &&
		task.ResultRetrievable() &&
		taskHasPluginExecution(task)
}

// preheatTaskVideoArtifact keeps our own copy of a finished video and its
// cover. When the video is already stored, only a missing cover is rebuilt,
// and that rebuild reads our copy instead of the upstream provider.
func preheatTaskVideoArtifact(ctx context.Context, task *model.Task) error {
	if artifacts, projErr := projectTaskArtifacts(task); projErr == nil {
		hasVideoKey := false
		for i := range artifacts {
			if artifacts[i].Key == taskVideoArtifactKey && artifacts[i].Type == "video" {
				hasVideoKey = true
				break
			}
		}
		if !hasVideoKey {
			return nil
		}
	}
	if service.IsTaskArtifactStored(task, taskVideoArtifactKey) {
		return ensureTaskVideoPoster(ctx, task)
	}
	descriptor, err := taskVideoContentDescriptor(ctx, task)
	if err != nil {
		return err
	}
	buffered, err := fetchTaskMediaForPersistContext(ctx, nil, task, descriptor, maxTaskVideoPersistBytes, nil)
	if err != nil {
		return err
	}
	if len(buffered.data) == 0 {
		return errors.New("upstream returned an empty video")
	}
	if _, err := service.PersistTaskArtifact(ctx, task, taskVideoArtifactKey, buffered.mimeType, buffered.data); err != nil {
		return err
	}
	if int64(len(buffered.data)) <= maxTaskVideoDerivedBytes {
		persistTaskOutputVideoMetadata(ctx, task, buffered.data)
		return service.PersistVideoArtifactPoster(ctx, task, buffered.data)
	}
	return nil
}

// persistTaskOutputVideoMetadata records generated-output media facts for the
// workbench motion tasks only. The probe runs off the request path over bytes
// that are already in memory and is best-effort: a failure leaves the task row
// and its completion success untouched, and the client keeps its fallback read.
func persistTaskOutputVideoMetadata(ctx context.Context, task *model.Task, video []byte) {
	if task == nil || task.Action != ActionInfluencerMotion {
		return
	}
	if err := service.PersistTaskOutputVideoMetadata(ctx, task, video); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("task %s output video metadata skipped: %v", task.TaskID, err))
	}
}

func ensureTaskVideoPoster(ctx context.Context, task *model.Task) error {
	if service.IsTaskPosterStored(task) {
		return nil
	}
	video, _, err := service.ReadTaskArtifact(ctx, task, taskVideoArtifactKey, maxTaskVideoDerivedBytes)
	if err != nil {
		if errors.Is(err, service.ErrTaskArtifactTooLarge) {
			return nil
		}
		return err
	}
	return service.PersistVideoArtifactPoster(ctx, task, video)
}

// taskVideoContentDescriptor asks the task plugin how to fetch the stored video
// from its provider, so the preheater uses the same route as a live playback.
func taskVideoContentDescriptor(ctx context.Context, task *model.Task) (*relaychannel.TaskContentRequest, error) {
	adaptor, err := initTaskArtifactAdaptor(task)
	if err != nil {
		return nil, err
	}
	provider, ok := adaptor.(relaychannel.TaskContentRequestProvider)
	if !ok {
		return nil, errors.New("artifact content plugin is unavailable")
	}
	descriptor, err := provider.BuildContentRequest(ctx, task, taskVideoArtifactKey, relaychannel.TaskArtifactClientRequest{
		Method: http.MethodGet,
	})
	if err != nil {
		return nil, err
	}
	if descriptor == nil {
		return nil, errors.New("artifact content plugin returned no request")
	}
	return descriptor, nil
}

// storedTaskPosterURLs reports the cover address of every task that already has
// a stored cover, probing concurrently and giving up on the shared budget.
func storedTaskPosterURLs(tasks []*model.Task) map[string]string {
	urls := make(map[string]string, len(tasks))
	if len(tasks) == 0 {
		return urls
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, taskArtifactPosterProbeConcurrency)
	deadline := time.Now().Add(taskArtifactPosterProbeBudget)
	for _, task := range tasks {
		if time.Now().After(deadline) {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(task *model.Task) {
			defer wg.Done()
			defer func() { <-slots }()
			if !service.IsTaskPosterStored(task) {
				return
			}
			url, err := service.BuildTaskArtifactContentURL(task.TaskID, service.TaskArtifactPosterKey)
			if err != nil {
				return
			}
			mu.Lock()
			urls[task.TaskID] = url
			mu.Unlock()
		}(task)
	}
	wg.Wait()
	return urls
}

type taskVideoDerivedJob struct {
	task  *model.Task
	video []byte
}

var (
	taskVideoDerivedOnce sync.Once
	taskVideoDerivedCh   chan taskVideoDerivedJob
	// enqueueTaskVideoDerivedWork is a variable so handler tests can observe the
	// first-play scheduling without waiting on the background worker.
	enqueueTaskVideoDerivedWork = enqueueTaskVideoDerived
)

// enqueueTaskVideoDerived stores a video's cover and its observed output media
// facts off the request path. A full queue drops the job on purpose: the
// preheater rebuilds a missing cover from our own stored copy, and metadata is
// best-effort with the client's existing fallback read.
func enqueueTaskVideoDerived(task *model.Task, video []byte) {
	if int64(len(video)) > maxTaskVideoDerivedBytes {
		return
	}
	taskVideoDerivedOnce.Do(startTaskVideoDerived)
	select {
	case taskVideoDerivedCh <- taskVideoDerivedJob{task: task, video: video}:
	default:
	}
}

func startTaskVideoDerived() {
	taskVideoDerivedCh = make(chan taskVideoDerivedJob, taskVideoDerivedQueue)
	for i := 0; i < taskArtifactPreheatWorkers; i++ {
		go taskVideoDerivedWorker()
	}
}

func taskVideoDerivedWorker() {
	for job := range taskVideoDerivedCh {
		ctx, cancel := context.WithTimeout(context.Background(), taskVideoDerivedTimeout)
		if err := service.PersistVideoArtifactPoster(ctx, job.task, job.video); err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("task %s poster persist failed: %v", job.task.TaskID, err))
		}
		persistTaskOutputVideoMetadata(ctx, job.task, job.video)
		cancel()
	}
}

// taskArtifactsContainVideo reports whether a projected artifact list carries a
// video, which is what makes a task worth warming.
func taskArtifactsContainVideo(artifacts []dto.TaskArtifactDto) bool {
	for i := range artifacts {
		if artifacts[i].Type == "video" {
			return true
		}
	}
	return false
}

// storedTaskPosterURL reports the cover address when the task already has one.
func storedTaskPosterURL(task *model.Task) string {
	if task == nil || !service.IsTaskPosterStored(task) {
		return ""
	}
	url, err := service.BuildTaskArtifactContentURL(task.TaskID, service.TaskArtifactPosterKey)
	if err != nil {
		return ""
	}
	return url
}
