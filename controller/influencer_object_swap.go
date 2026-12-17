package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

var influencerObjectSwapPlanner = service.PlanInfluencerObjectSwapPrompt

type influencerVideoPlanMetadata struct {
	Mode              string   `json:"mode"`
	Prompt            string   `json:"prompt"`
	DurationSec       int      `json:"duration_sec"`
	ImageTags         []string `json:"subject_image_tags"`
	VerifiedIdentity  string   `json:"verified_subject_identity"`
	VideoURL          string   `json:"video_url"`
	VideoReferenceURL string   `json:"video_reference_url"`
	SubjectImageURLs  []string `json:"subject_image_urls"`
	Resolution        string   `json:"resolution"`
}

const influencerRecreateWebModeEnv = "INFLUENCER_RECREATE_WEB_MODE"

func influencerRecreateWebDirectEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(influencerRecreateWebModeEnv))) {
	case "three_turn", "legacy":
		return false
	default:
		return true
	}
}

// prepareInfluencerRecreatePrompt is the worker-side decomposition for a Web
// recreation task. A plan failure is returned to the queue so the task fails
// before any provider send and its unstarted reservation can be released.
func prepareInfluencerRecreatePrompt(ctx context.Context, task *model.Task, meta influencerVideoPlanMetadata, out map[string]any) error {
	// Prefer the server-resolved reference URL: it is the stable copy stored at
	// acceptance, while the original may be a history artifact URL whose access
	// query expires before the queue worker runs. Historical tasks predate that
	// field, so VideoURL remains the fallback.
	videoURL := strings.TrimSpace(meta.VideoReferenceURL)
	if videoURL == "" {
		videoURL = strings.TrimSpace(meta.VideoURL)
	}
	if videoURL == "" {
		// CLI's analyze-then-submit path already carries a compiled prompt and
		// has no reference clip in the generation task; keep its behavior.
		if strings.TrimSpace(meta.Prompt) != "" {
			return nil
		}
		return errors.New("爆款复刻参考视频不可读取，视频生成未开始")
	}
	if len(meta.SubjectImageURLs) == 0 {
		return errors.New("爆款复刻素材不完整，视频生成未开始")
	}
	plan, err := influencerRecreatePlanner(ctx, service.InfluencerRecreatePlanInput{
		VideoURL:   videoURL,
		Resolution: meta.Resolution,
		ImageURLs:  meta.SubjectImageURLs,
		ImageTags:  meta.ImageTags,
		UserPrompt: meta.Prompt,
		DirectMode: influencerRecreateWebDirectEnabled(),
	})
	if err != nil {
		if errors.Is(err, service.ErrInfluencerRecreateTimeout) || errors.Is(err, context.DeadlineExceeded) {
			return errors.New("参考视频拆解超时，视频生成未开始")
		}
		return err
	}
	if task != nil && len(plan.Traces) > 0 {
		if rawTraces, traceErr := common.Marshal(plan.Traces); traceErr == nil {
			task.PrivateData.PlannerTraces = rawTraces
			if model.DB != nil && task.ID > 0 {
				_ = model.DB.WithContext(ctx).Model(&model.Task{}).Where("id = ?", task.ID).Update("private_data", task.PrivateData).Error
			}
		}
	}
	if strings.TrimSpace(plan.Prompt) == "" {
		return errors.New("参考视频拆解未生成提示词，视频生成未开始")
	}
	if plan.DurationSec < service.InfluencerRecreateMinSeconds || plan.DurationSec > service.InfluencerRecreateMaxSeconds {
		return errors.New("参考视频拆解时长不可用，视频生成未开始")
	}
	out["prompt"] = plan.Prompt
	// Seedance 2.5 uses string `seconds` and `images`; preserve `duration` +
	// `image_urls` + `generate_audio` only if an in-flight legacy magi-2 task
	// finishes during a rolling upgrade.
	modelName, _ := out["model"].(string)
	normalizedModel := strings.ToLower(strings.TrimSpace(modelName))
	if normalizedModel == "seedance-2-5" || normalizedModel == "seedance-2.5" {
		out["seconds"] = strconv.Itoa(plan.DurationSec)
		out["images"] = meta.SubjectImageURLs
		delete(out, "duration")
		delete(out, "image_urls")
		delete(out, "generate_audio")
	} else {
		out["duration"] = plan.DurationSec
		out["image_urls"] = meta.SubjectImageURLs
		out["generate_audio"] = true
		delete(out, "seconds")
		delete(out, "images")
	}
	// The reference clip is decomposition material only; neither video nor
	// audio may travel to the provider. Clear legacy keys during rollout compat.
	delete(out, "video_urls")
	delete(out, "audio_urls")
	delete(out, "videos")
	delete(out, "audios")
	return nil
}

const defaultInfluencerVideoDailyPlans = 60

// influencerVideoDailyPlanLimit bounds daily internal multimodal planning
// calls per account in the queue worker; zero disables the Redis counter cap.
func influencerVideoDailyPlanLimit() int {
	raw := strings.TrimSpace(os.Getenv("INFLUENCER_VIDEO_DAILY_PLANS"))
	if raw == "" {
		return defaultInfluencerVideoDailyPlans
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return defaultInfluencerVideoDailyPlans
	}
	return value
}

func allowInfluencerVideoDailyPlan(parent context.Context, userID int) bool {
	limit := influencerVideoDailyPlanLimit()
	if limit <= 0 || !common.RedisEnabled || common.RDB == nil {
		return true
	}
	if userID <= 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	key := fmt.Sprintf("influencer:video:plan:%d:%s", userID, time.Now().Format("20060102"))
	count, err := common.RDB.Incr(ctx, key).Result()
	if err != nil {
		return true
	}
	if count == 1 {
		common.RDB.Expire(ctx, key, 48*time.Hour)
	}
	return count <= int64(limit)
}

// influencerVideoTaskNeedsPlanning reports the normalized planning mode and
// whether dispatch will execute a new multimodal planning call for this task.
func influencerVideoTaskNeedsPlanning(task *model.Task) (string, bool) {
	if task == nil {
		return "", false
	}
	var meta influencerVideoPlanMetadata
	if common.UnmarshalJsonStr(task.Properties.Input, &meta) != nil {
		return "", false
	}
	switch meta.Mode {
	case "motion":
		if task.PrivateData.MotionPreparation != nil {
			return "motion", false
		}
		return "motion", true
	case "replace":
		if task.PrivateData.ObjectSwapPreparation != nil &&
			task.PrivateData.ObjectSwapPreparation.State == model.GenerationObjectSwapReady &&
			strings.TrimSpace(task.PrivateData.ObjectSwapPreparation.Prompt) != "" {
			return "replace", false
		}
		return "replace", true
	case "recreate":
		if strings.TrimSpace(meta.VideoReferenceURL) != "" || strings.TrimSpace(meta.VideoURL) != "" {
			return "recreate", true
		}
		return "recreate", false
	default:
		return "", false
	}
}

// fork: both product entrances plan from the same frozen task before video submission.
func prepareInfluencerVideoPrompt(ctx context.Context, task *model.Task, out map[string]any, scanner *model.SystemTask, runnerID string) error {
	var meta influencerVideoPlanMetadata
	if task == nil || common.UnmarshalJsonStr(task.Properties.Input, &meta) != nil {
		return errors.New("对象替换信息不可读取，视频生成未开始")
	}
	switch meta.Mode {
	case "":
		// Historical queued tasks predate mode metadata and retain their
		// accepted request. New object-swap tasks always persist replace.
		return nil
	case "motion":
		return prepareInfluencerMotionPrompt(ctx, task, out, scanner, runnerID)
	case "recreate":
		// fork: Web recreation carries the clip in task input; the planner runs
		// here, after enqueue and before any provider send. CLI submits a
		// compiled prompt without a clip and never reaches this branch.
		return prepareInfluencerRecreatePrompt(ctx, task, meta, out)
	case "replace":
	default:
		return errors.New("视频生成类型不可读取，任务未开始")
	}

	videos, videoOK := influencerMediaURLs(out, "video_urls", "videos")
	images, imageOK := influencerMediaURLs(out, "image_urls", "images")
	if !videoOK || len(videos) != 1 || !imageOK || len(images) == 0 {
		return errors.New("对象替换素材不完整，视频生成未开始")
	}
	in := service.InfluencerObjectSwapPlanInput{DurationSec: meta.DurationSec, ImageTags: meta.ImageTags, UserPrompt: meta.Prompt, VerifiedIdentity: meta.VerifiedIdentity, VideoURL: videos[0], ImageURLs: images}
	preparation, begun, err := model.BeginGenerationObjectSwapPreparation(ctx, task, scanner, runnerID)
	if err != nil {
		return errors.New("素材理解准备状态不可确认，视频生成未开始")
	}
	if !begun {
		if preparation != nil && preparation.State == model.GenerationObjectSwapReady && strings.TrimSpace(preparation.Prompt) != "" {
			out["prompt"] = preparation.Prompt
			return nil
		}
		return errors.New("素材理解未完成或结果待核对，视频生成未开始，不会自动重复理解")
	}

	plan, planErr := influencerObjectSwapPlanner(ctx, in)
	state := model.GenerationObjectSwapReady
	if planErr != nil || strings.TrimSpace(plan.Prompt) == "" {
		state = model.GenerationObjectSwapFailed
		if plan.Trace.Outcome == "unknown" {
			state = model.GenerationObjectSwapUnknown
		}
	}
	details, err := common.Marshal(plan)
	if err != nil {
		return errors.New("素材理解结果无法保存，视频生成未开始")
	}
	result := model.GenerationObjectSwapPreparation{State: state, Details: details}
	if state == model.GenerationObjectSwapReady {
		result.Prompt = plan.Prompt
	}
	if err := model.FinishGenerationObjectSwapPreparation(ctx, task, scanner, runnerID, result); err != nil {
		return errors.New("素材理解结果未确认保存，视频生成未开始")
	}
	if state != model.GenerationObjectSwapReady {
		// The understanding call never consumed the clip, so any plan it returns
		// describes a scene the media does not contain.
		if errors.Is(planErr, service.ErrInfluencerObjectSwapUnobserved) {
			return errors.New("素材理解未观察到参考视频，视频生成未开始")
		}
		// Provider bodies may contain signed media URLs or account details.
		// Only the credential-free trace is retained in private task data.
		if state == model.GenerationObjectSwapUnknown {
			return errors.New("素材理解结果待核对，视频生成未开始，不会自动重复理解")
		}
		var audit struct {
			Issue struct {
				Code string `json:"code"`
			} `json:"issue"`
		}
		if common.Unmarshal(plan.Audit, &audit) == nil {
			switch audit.Issue.Code {
			case "unreadable_media":
				return errors.New("参考素材无法完整读取，视频生成未开始")
			case "no_match":
				return errors.New("参考素材与要求无法形成合理的对象替换，视频生成未开始")
			case "out_of_scope":
				return errors.New("自定义要求超出对象替换范围，视频生成未开始")
			}
		}
		return errors.New("素材理解失败或未完成，视频生成未开始")
	}
	out["prompt"] = plan.Prompt
	return nil
}
