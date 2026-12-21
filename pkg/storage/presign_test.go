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

func TestS3StorageOptionsRegionAndAddressingStyle(t *testing.T) {
	pathStyleTrue := true
	pathStyleFalse := false

	cases := []struct {
		name           string
		opts           S3StorageOptions
		expectedRegion string
		expectedHost   string
		expectedPath   string
	}{
		{
			name: "default preserves auto region and path-style",
			opts: S3StorageOptions{
				Endpoint:  "https://account.r2.cloudflarestorage.com",
				Bucket:    "omnimux",
				AccessKey: "ak",
				SecretKey: "sk",
			},
			expectedRegion: "auto",
			expectedHost:   "account.r2.cloudflarestorage.com",
			expectedPath:   "/omnimux/videos/a.mp4",
		},
		{
			name: "custom region with path-style enabled",
			opts: S3StorageOptions{
				Endpoint:     "https://tos-s3-cn-beijing.volces.com",
				Bucket:       "media-cn",
				AccessKey:    "ak-cn",
				SecretKey:    "sk-cn",
				Region:       "cn-beijing",
				UsePathStyle: &pathStyleTrue,
			},
			expectedRegion: "cn-beijing",
			expectedHost:   "tos-s3-cn-beijing.volces.com",
			expectedPath:   "/media-cn/videos/a.mp4",
		},
		{
			name: "custom region with virtual-hosted style",
			opts: S3StorageOptions{
				Endpoint:     "https://tos-s3-cn-beijing.volces.com",
				Bucket:       "media-cn",
				AccessKey:    "ak-cn",
				SecretKey:    "sk-cn",
				Region:       "cn-beijing",
				UsePathStyle: &pathStyleFalse,
			},
			expectedRegion: "cn-beijing",
			expectedHost:   "media-cn.tos-s3-cn-beijing.volces.com",
			expectedPath:   "/videos/a.mp4",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			driver, err := NewS3StorageDriverWithOptions(tc.opts)
			require.NoError(t, err)

			putTicket, err := driver.PresignPut(context.Background(), "videos/a.mp4", "video/mp4", 1024, time.Minute)
			require.NoError(t, err)
			assert.Equal(t, "*", putTicket.Headers["If-None-Match"])

			parsedPut, err := url.Parse(putTicket.URL)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedHost, parsedPut.Host)
			assert.Equal(t, tc.expectedPath, parsedPut.Path)
			assert.Contains(t, parsedPut.Query().Get("X-Amz-Credential"), "/"+tc.expectedRegion+"/s3/aws4_request")

			getTicket, err := driver.PresignGet(context.Background(), "videos/a.mp4", "video/mp4", `attachment; filename="a.mp4"`, time.Minute)
			require.NoError(t, err)
			parsedGet, err := url.Parse(getTicket.URL)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedHost, parsedGet.Host)
			assert.Equal(t, tc.expectedPath, parsedGet.Path)
			assert.Contains(t, parsedGet.Query().Get("X-Amz-Credential"), "/"+tc.expectedRegion+"/s3/aws4_request")
		})
	}
}

func TestNewR2StorageDriverFromEnvS3Compatibility(t *testing.T) {
	clearEnv := func(t *testing.T) {
		t.Helper()
		for _, k := range []string{
			"R2_BUCKET_NAME", "R2_BUCKET", "S3_BUCKET_NAME",
			"R2_ACCESS_KEY_ID", "S3_ACCESS_KEY_ID",
			"R2_SECRET_ACCESS_KEY", "S3_SECRET_ACCESS_KEY",
			"R2_ENDPOINT", "S3_ENDPOINT", "R2_ACCOUNT_ID",
			"R2_PUBLIC_BASE_URL", "R2_PUBLIC_DOMAIN", "S3_PUBLIC_BASE_URL",
			"R2_REGION", "S3_REGION",
			"R2_USE_PATH_STYLE", "S3_USE_PATH_STYLE",
		} {
			t.Setenv(k, "")
		}
	}

	t.Run("reads S3 fallback env vars and virtual-hosted flag", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("S3_BUCKET_NAME", "cn-bucket")
		t.Setenv("S3_ACCESS_KEY_ID", "ak")
		t.Setenv("S3_SECRET_ACCESS_KEY", "sk")
		t.Setenv("S3_ENDPOINT", "https://tos-s3-cn-shanghai.volces.com")
		t.Setenv("S3_PUBLIC_BASE_URL", "https://media.example")
		t.Setenv("S3_REGION", "cn-shanghai")
		t.Setenv("S3_USE_PATH_STYLE", "false")

		driver, err := NewR2StorageDriverFromEnv()
		require.NoError(t, err)
		ticket, err := driver.PresignPut(context.Background(), "img/a.png", "image/png", 512, time.Minute)
		require.NoError(t, err)
		parsed, err := url.Parse(ticket.URL)
		require.NoError(t, err)
		assert.Equal(t, "cn-bucket.tos-s3-cn-shanghai.volces.com", parsed.Host)
		assert.Equal(t, "/img/a.png", parsed.Path)
		assert.Contains(t, parsed.Query().Get("X-Amz-Credential"), "/cn-shanghai/s3/aws4_request")
		assert.Equal(t, "https://media.example/img/a.png", driver.GetPublicURL("img/a.png"))
	})

	t.Run("R2 region overrides S3 region", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("R2_BUCKET_NAME", "r2-bucket")
		t.Setenv("R2_ACCESS_KEY_ID", "ak")
		t.Setenv("R2_SECRET_ACCESS_KEY", "sk")
		t.Setenv("R2_ENDPOINT", "https://tos-s3-cn-beijing.volces.com")
		t.Setenv("R2_REGION", "cn-beijing")
		t.Setenv("S3_REGION", "cn-shanghai")
		t.Setenv("R2_USE_PATH_STYLE", "true")
		t.Setenv("S3_USE_PATH_STYLE", "false")

		driver, err := NewR2StorageDriverFromEnv()
		require.NoError(t, err)
		ticket, err := driver.PresignPut(context.Background(), "img/b.png", "image/png", 512, time.Minute)
		require.NoError(t, err)
		parsed, err := url.Parse(ticket.URL)
		require.NoError(t, err)
		assert.Equal(t, "tos-s3-cn-beijing.volces.com", parsed.Host)
		assert.Equal(t, "/r2-bucket/img/b.png", parsed.Path)
		assert.Contains(t, parsed.Query().Get("X-Amz-Credential"), "/cn-beijing/s3/aws4_request")
	})

	t.Run("rejects invalid path-style bool", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("S3_BUCKET_NAME", "cn-bucket")
		t.Setenv("S3_ACCESS_KEY_ID", "ak")
		t.Setenv("S3_SECRET_ACCESS_KEY", "sk")
		t.Setenv("S3_ENDPOINT", "https://tos-s3-cn-beijing.volces.com")
		t.Setenv("S3_USE_PATH_STYLE", "not-a-bool")

		driver, err := NewR2StorageDriverFromEnv()
		assert.Nil(t, driver)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "S3_USE_PATH_STYLE")
	})
}
