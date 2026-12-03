package storage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fork: r2-file-storage-presign — ticket shape and refusal paths.

func TestPresignPut_LocalDriverRefuses(t *testing.T) {
	driver := NewLocalStorageDriver(t.TempDir())

	ticket, err := driver.PresignPut(context.Background(), "videos/a.mp4", "video/mp4", 128, time.Minute)
	assert.Nil(t, ticket)
	assert.ErrorIs(t, err, ErrPresignUnsupported)
}

func TestPresignPut_IssuesATicketWithoutAPublicOrigin(t *testing.T) {
	// Deployments without a public origin still accept direct uploads and publish
	// through the gateway download route, so the missing origin is not a refusal.
	driver, err := NewR2StorageDriver("https://account.r2.cloudflarestorage.com", "omnimux", "key", "secret", "")
	require.NoError(t, err)

	ticket, err := driver.PresignPut(context.Background(), "videos/a.mp4", "video/mp4", 4096, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, ticket)
	assert.Equal(t, "PUT", ticket.Method)
	assert.Contains(t, ticket.URL, "/omnimux/videos/a.mp4")
	assert.Empty(t, driver.GetPublicURL("videos/a.mp4"), "no origin means the gateway serves the object")
}

func TestPresignPut_IssuesAPutTicketForTheObjectKey(t *testing.T) {
	const (
		endpoint  = "https://account.r2.cloudflarestorage.com"
		bucket    = "omnimux"
		accessKey = "test-access-key"
		ttl       = 15 * time.Minute
	)
	driver, err := NewR2StorageDriver(endpoint, bucket, accessKey, "secret", "https://cdn.example")
	require.NoError(t, err)

	before := time.Now()
	ticket, err := driver.PresignPut(context.Background(), "/videos/file_abc_clip.mp4", "video/mp4", 2048, ttl)
	require.NoError(t, err)

	assert.Equal(t, "PUT", ticket.Method)
	assert.Equal(t, "video/mp4", ticket.Headers["Content-Type"])
	assert.Equal(t, "2048", ticket.Headers["Content-Length"])

	parsed, err := url.Parse(ticket.URL)
	require.NoError(t, err)
	assert.Equal(t, "account.r2.cloudflarestorage.com", parsed.Host, "the ticket must point at storage, never at the gateway")
	assert.Equal(t, "/"+bucket+"/videos/file_abc_clip.mp4", parsed.Path)

	query := parsed.Query()
	assert.Equal(t, "AWS4-HMAC-SHA256", query.Get("X-Amz-Algorithm"))
	assert.NotEmpty(t, query.Get("X-Amz-Signature"))
	assert.Contains(t, query.Get("X-Amz-Credential"), accessKey)
	seconds, err := strconv.Atoi(query.Get("X-Amz-Expires"))
	require.NoError(t, err)
	assert.Equal(t, int(ttl.Seconds()), seconds)
	assert.Contains(t, query.Get("X-Amz-SignedHeaders"), "content-type")
	assert.Contains(t, query.Get("X-Amz-SignedHeaders"), "content-length")

	// Non-inline media must sign Content-Disposition: attachment.
	pdfTicket, err := driver.PresignPut(context.Background(), "/files/doc.pdf", "application/pdf", 512, ttl)
	require.NoError(t, err)
	assert.Equal(t, "attachment", pdfTicket.Headers["Content-Disposition"])

	// The caller-visible expiry tracks the requested lifetime.
	assert.WithinDuration(t, before.Add(ttl), ticket.ExpiresAt, 5*time.Second)

	// The gateway still publishes the object at its own public origin.
	assert.Equal(t, "https://cdn.example/videos/file_abc_clip.mp4", driver.GetPublicURL("videos/file_abc_clip.mp4"))
}

func TestPresignPut_RejectsUnusableArguments(t *testing.T) {
	driver, err := NewR2StorageDriver("https://account.r2.cloudflarestorage.com", "omnimux", "key", "secret", "https://cdn.example")
	require.NoError(t, err)

	_, err = driver.PresignPut(context.Background(), "videos/a.mp4", "video/mp4", 128, 0)
	assert.Error(t, err)
	assert.False(t, errors.Is(err, ErrPresignUnsupported), "a bad lifetime is a caller error, not a capability gap")

	_, err = driver.PresignPut(context.Background(), "videos/a.mp4", "video/mp4", 0, time.Minute)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "length")

	_, err = driver.PresignPut(context.Background(), "/", "video/mp4", 128, time.Minute)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "key"))
}

func TestR2UploadAndPresignDowngradeActiveWebKeyExtensions(t *testing.T) {
	var gotContentType, gotDisposition string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		gotDisposition = r.Header.Get("Content-Disposition")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	driver, err := NewR2StorageDriver(server.URL, "files", "key", "secret", "")
	require.NoError(t, err)

	cases := []struct {
		key         string
		contentType string
	}{
		{key: "pages/index.html", contentType: ""},
		{key: "pages/index.html", contentType: "image/png"},
		{key: "assets/diagram.SVG", contentType: "image/svg+xml"},
		{key: "scripts/app.js", contentType: "text/plain"},
		{key: "feeds/rss.xml", contentType: "text/xml; charset=utf-8"},
		{key: "assets/embed.swf", contentType: ""},
	}
	for _, tc := range cases {
		t.Run(tc.key+"_"+tc.contentType, func(t *testing.T) {
			gotContentType, gotDisposition = "", ""
			_, uploadErr := driver.Upload(context.Background(), tc.key, []byte("payload"), tc.contentType)
			require.NoError(t, uploadErr)
			assert.Equal(t, "application/octet-stream", gotContentType)
			assert.Equal(t, "attachment", gotDisposition)

			ticket, presignErr := driver.PresignPut(context.Background(), tc.key, tc.contentType, 128, time.Minute)
			require.NoError(t, presignErr)
			assert.Equal(t, "attachment", ticket.Headers["Content-Disposition"])
		})
	}

	gotContentType, gotDisposition = "", ""
	_, err = driver.Upload(context.Background(), "images/photo.png", []byte("png"), "image/png")
	require.NoError(t, err)
	assert.Equal(t, "image/png", gotContentType)
	assert.Empty(t, gotDisposition)

	ticket, err := driver.PresignPut(context.Background(), "images/photo.png", "image/png", 128, time.Minute)
	require.NoError(t, err)
	assert.Empty(t, ticket.Headers["Content-Disposition"])
}
