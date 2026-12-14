package vertex

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBuildGoogleModelURLUsesTheLocationHost(t *testing.T) {
	tests := []struct {
		name      string
		projectID string
		region    string
		want      string
	}{
		{
			name:      "global with project",
			projectID: "my-project",
			region:    "global",
			want:      "https://aiplatform.googleapis.com/v1/projects/my-project/locations/global/publishers/google/models/gemini-4-argon:generateContent",
		},
		{
			name:      "us-central1 with project",
			projectID: "my-project",
			region:    "us-central1",
			want:      "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-4-argon:generateContent",
		},
		{
			name:      "us multi-region with project",
			projectID: "my-project",
			region:    "us",
			want:      "https://aiplatform.us.rep.googleapis.com/v1/projects/my-project/locations/us/publishers/google/models/gemini-4-argon:generateContent",
		},
		{
			name:      "eu multi-region with project",
			projectID: "my-project",
			region:    "eu",
			want:      "https://aiplatform.eu.rep.googleapis.com/v1/projects/my-project/locations/eu/publishers/google/models/gemini-4-argon:generateContent",
		},
		{
			name:      "express global",
			projectID: "",
			region:    "global",
			want:      "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-4-argon:generateContent",
		},
		{
			name:      "express us multi-region",
			projectID: "",
			region:    "us",
			want:      "https://aiplatform.us.rep.googleapis.com/v1/publishers/google/models/gemini-4-argon:generateContent",
		},
		{
			name:      "express eu multi-region",
			projectID: "",
			region:    "eu",
			want:      "https://aiplatform.eu.rep.googleapis.com/v1/publishers/google/models/gemini-4-argon:generateContent",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BuildGoogleModelURL("", DefaultAPIVersion, tt.projectID, tt.region, "gemini-4-argon", "generateContent")
			assert.Equal(t, tt.want, got)
		})
	}
}
