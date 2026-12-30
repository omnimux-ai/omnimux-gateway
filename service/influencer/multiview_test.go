package influencer

import (
	"strings"
	"testing"
)

// The turnaround layout is fixed: every panel the prompt promises must appear,
// and the reference-matching instruction must survive prompt assembly.
func TestBuildMultiViewPromptKeepsEveryPanel(t *testing.T) {
	prompt := BuildMultiViewPrompt(Selection{"gender": {"female"}, "hair": {"hair_bob"}}, "")

	for _, want := range []string{
		"Front view (HEADLESS)",
		"Three-quarter front view (45 degrees left, HEADLESS)",
		"Side profile view (strict left-facing 90-degree silhouette, HEADLESS)",
		"Three-quarter back view (135 degrees, distinct from panel 3 and never repeating the same side profile, HEADLESS)",
		"Back view (facing directly away, HEADLESS)",
		"FULL-BODY RULE: " + headlessFullBodyRule,
		"generous empty backdrop headroom",
		"never vertically stretch",
		"Front headshot, eyes gently closed",
		"Three-quarter headshot, thoughtful gaze",
		"Front headshot, calm direct gaze",
		"16:9",
		"must match reference image exactly in every panel",
		"no text, panel labels, or logos",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	for _, unwanted := range []string{"Ultra-photorealistic", "85mm lens", "pores", "do not turn head toward camera"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("prompt must not contain %q:\n%s", unwanted, prompt)
		}
	}
}

func TestBuildMultiViewPromptCarriesCharacterAndBrief(t *testing.T) {
	prompt := BuildMultiViewPrompt(Selection{"gender": {"female"}}, "matching the client brief")

	for _, want := range []string{
		Fragment("gender", "female"),
		"matching the client brief",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

// A brief-only parent has no picks, and an empty parent has neither. Both must
// still produce a usable prompt rather than an empty character clause.
func TestBuildMultiViewPromptFallsBackWithoutCharacterDetail(t *testing.T) {
	if got := BuildMultiViewPrompt(Selection{}, "  brief only  "); !strings.Contains(got, "brief only") {
		t.Fatalf("brief dropped:\n%s", got)
	}
	if got := BuildMultiViewPrompt(Selection{}, "   "); !strings.Contains(got, "the exact character") {
		t.Fatalf("missing fallback character clause:\n%s", got)
	}
}

// The tier lead from BuildPrompt would re-exaggerate an already-rendered
// character, so the turnaround prompt must not carry it.
func TestBuildMultiViewPromptOmitsTierLead(t *testing.T) {
	prompt := BuildMultiViewPrompt(Selection{"gender": {"female"}}, "")
	if strings.Contains(prompt, tierLead("total")) {
		t.Fatalf("turnaround prompt carried the tier lead:\n%s", prompt)
	}
}
