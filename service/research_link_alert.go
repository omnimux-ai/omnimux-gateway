package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

const researchLinkAlertCheckInterval = 10 * time.Minute

var researchLinkAlertCooldown = struct {
	mu       sync.Mutex
	lastSent map[string]time.Time
}{
	lastSent: make(map[string]time.Time),
}

// StartResearchLinkAlertMonitor evaluates parser success rates periodically on the
// master node until ctx is cancelled.
func StartResearchLinkAlertMonitor(ctx context.Context) {
	if !common.IsMasterNode {
		return
	}
	ticker := time.NewTicker(researchLinkAlertCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			EvaluateResearchLinkAlerts(ctx, now, func(subject, content string) {
				NotifyRootUser(dto.NotifyTypeChannelUpdate, subject, content)
			})
		}
	}
}

// EvaluateResearchLinkAlerts checks sliding-window platform extraction success rates
// against the configured threshold and enforces per-platform cooldowns.
func EvaluateResearchLinkAlerts(ctx context.Context, now time.Time, notify func(subject, content string)) int {
	if notify == nil || model.DB == nil {
		return 0
	}
	cfg, err := model.GetResearchLinkAlertConfig()
	if err != nil {
		common.SysLog(common.LogText("load research link alert config failed: %s", err.Error()))
		return 0
	}
	if !cfg.Enabled {
		return 0
	}
	alerts, err := model.EvaluateActiveResearchAlerts(ctx, cfg, now)
	if err != nil {
		common.SysLog(common.LogText("evaluate research link alerts failed: %s", err.Error()))
		return 0
	}
	if len(alerts) == 0 {
		return 0
	}

	cooldown := time.Duration(cfg.CooldownMin) * time.Minute
	triggered := make([]model.ResearchLinkActiveAlert, 0, len(alerts))

	researchLinkAlertCooldown.mu.Lock()
	for _, item := range alerts {
		last, ok := researchLinkAlertCooldown.lastSent[item.Platform]
		if ok && now.Sub(last) < cooldown {
			continue
		}
		researchLinkAlertCooldown.lastSent[item.Platform] = now
		triggered = append(triggered, item)
	}
	researchLinkAlertCooldown.mu.Unlock()

	if len(triggered) == 0 {
		return 0
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Research video extraction anomaly detected (window=%dm, threshold=%d%%):\n", cfg.WindowMin, cfg.ThresholdPct))
	for _, item := range triggered {
		b.WriteString(fmt.Sprintf("- %s: %.1f%% success (%d samples)\n", item.Platform, item.SuccessRate, item.TotalSamples))
	}
	notify("Research Video Extraction Alert", b.String())
	return len(triggered)
}

// ResetResearchLinkAlertCooldownForTest clears in-memory alert cooldown timestamps during tests.
func ResetResearchLinkAlertCooldownForTest() {
	researchLinkAlertCooldown.mu.Lock()
	researchLinkAlertCooldown.lastSent = make(map[string]time.Time)
	researchLinkAlertCooldown.mu.Unlock()
}
