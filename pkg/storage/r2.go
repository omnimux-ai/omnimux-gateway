package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// R2StorageDriver implements StorageDriver using Cloudflare R2 via AWS S3 SDK.
type R2StorageDriver struct {
	client        *s3.Client
	presign       *s3.PresignClient
	bucket        string
	publicBaseURL string
}

// S3StorageOptions configures an S3-compatible object storage driver.
type S3StorageOptions struct {
	Endpoint      string
	Bucket        string
	AccessKey     string
	SecretKey     string
	PublicBaseURL string
	Region        string
	UsePathStyle  *bool
}

// NewS3StorageDriverWithOptions creates an S3-compatible storage driver with explicit options.
// Empty Region defaults to "auto" and nil UsePathStyle defaults to true to preserve R2 behavior.
func NewS3StorageDriverWithOptions(opts S3StorageOptions) (*R2StorageDriver, error) {
	if opts.Bucket == "" {
		return nil, fmt.Errorf("R2 bucket cannot be empty")
	}
	if opts.AccessKey == "" || opts.SecretKey == "" {
		return nil, fmt.Errorf("R2 access key and secret key cannot be empty")
	}
	parsedEndpoint, endpointErr := url.Parse(opts.Endpoint)
	if endpointErr != nil || parsedEndpoint.Hostname() == "" || parsedEndpoint.User != nil || (parsedEndpoint.Scheme != "https" && parsedEndpoint.Scheme != "http") || parsedEndpoint.RawQuery != "" || parsedEndpoint.Fragment != "" {
		return nil, fmt.Errorf("R2 endpoint must be an HTTP(S) origin without credentials")
	}

	region := strings.TrimSpace(opts.Region)
	if region == "" {
		region = "auto"
	}
	usePathStyle := true
	if opts.UsePathStyle != nil {
		usePathStyle = *opts.UsePathStyle
	}

	cfg := aws.Config{
		Region:       region,
		Credentials:  credentials.NewStaticCredentialsProvider(opts.AccessKey, opts.SecretKey, ""),
		BaseEndpoint: aws.String(opts.Endpoint),
	}

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = usePathStyle
	})

	// fork: r2-file-storage-presign — a presigned PUT is only reproducible when
	// nothing extra is added to the signature, so the ticket client never
	// attaches the default trailing checksum the upload client still sends.
	ticketClient := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = usePathStyle
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	})

	return &R2StorageDriver{
		client:        client,
		presign:       s3.NewPresignClient(ticketClient),
		bucket:        opts.Bucket,
		publicBaseURL: strings.TrimRight(opts.PublicBaseURL, "/"),
	}, nil
}

// NewR2StorageDriver creates an R2 storage driver with explicit credentials.
func NewR2StorageDriver(endpoint, bucket, accessKey, secretKey, publicBaseURL string) (*R2StorageDriver, error) {
	return NewS3StorageDriverWithOptions(S3StorageOptions{
		Endpoint:      endpoint,
		Bucket:        bucket,
		AccessKey:     accessKey,
		SecretKey:     secretKey,
		PublicBaseURL: publicBaseURL,
	})
}

func firstNonEmptyEnv(keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return ""
}

// NewR2StorageDriverFromEnv attempts to initialize R2 or S3-compatible storage from environment variables.
func NewR2StorageDriverFromEnv() (*R2StorageDriver, error) {
	bucket := firstNonEmptyEnv("R2_BUCKET_NAME", "R2_BUCKET", "S3_BUCKET_NAME")
	if bucket == "" {
		return nil, fmt.Errorf("R2_BUCKET_NAME not set")
	}

	accessKey := firstNonEmptyEnv("R2_ACCESS_KEY_ID", "S3_ACCESS_KEY_ID")
	secretKey := firstNonEmptyEnv("R2_SECRET_ACCESS_KEY", "S3_SECRET_ACCESS_KEY")
	if accessKey == "" || secretKey == "" {
		return nil, fmt.Errorf("R2_ACCESS_KEY_ID or R2_SECRET_ACCESS_KEY not set")
	}

	endpoint := firstNonEmptyEnv("R2_ENDPOINT", "S3_ENDPOINT")
	if endpoint == "" {
		accountID := firstNonEmptyEnv("R2_ACCOUNT_ID")
		if accountID != "" {
			endpoint = fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountID)
		}
	}
	if endpoint == "" {
		return nil, fmt.Errorf("R2_ENDPOINT or R2_ACCOUNT_ID not set")
	}

	publicBaseURL := firstNonEmptyEnv("R2_PUBLIC_BASE_URL", "R2_PUBLIC_DOMAIN", "S3_PUBLIC_BASE_URL")
	region := firstNonEmptyEnv("R2_REGION", "S3_REGION")

	var usePathStyle *bool
	if rawPathStyle := firstNonEmptyEnv("R2_USE_PATH_STYLE", "S3_USE_PATH_STYLE"); rawPathStyle != "" {
		parsed, err := strconv.ParseBool(rawPathStyle)
		if err != nil {
			return nil, fmt.Errorf("invalid R2_USE_PATH_STYLE/S3_USE_PATH_STYLE value %q: %w", rawPathStyle, err)
		}
		usePathStyle = &parsed
	}

	return NewS3StorageDriverWithOptions(S3StorageOptions{
		Endpoint:      endpoint,
		Bucket:        bucket,
		AccessKey:     accessKey,
		SecretKey:     secretKey,
		PublicBaseURL: publicBaseURL,
		Region:        region,
		UsePathStyle:  usePathStyle,
	})
}

func isSafeInlineMediaContentType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if idx := strings.Index(ct, ";"); idx != -1 {
		ct = strings.TrimSpace(ct[:idx])
	}
	switch {
	case ct == "image/svg+xml":
		return false
	case strings.HasPrefix(ct, "image/"), strings.HasPrefix(ct, "video/"), strings.HasPrefix(ct, "audio/"):
		return true
	default:
		return false
	}
}

func isActiveWebContentType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch ct {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"text/javascript", "application/javascript", "application/x-javascript",
		"text/ecmascript", "application/ecmascript",
		"text/xml", "application/xml", "application/x-shockwave-flash":
		return true
	default:
		return false
	}
}

func isActiveWebKeyExtension(key string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(key)))
	switch ext {
	case ".html", ".htm", ".xhtml", ".svg", ".svgz", ".js", ".mjs", ".cjs", ".xml", ".swf":
		return true
	default:
		return false
	}
}

func (r *R2StorageDriver) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	cleanKey := strings.TrimPrefix(key, "/")
	input := &s3.PutObjectInput{
		Bucket: aws.String(r.bucket),
		Key:    aws.String(cleanKey),
		Body:   bytes.NewReader(data),
	}
	if isActiveWebContentType(contentType) || isActiveWebKeyExtension(cleanKey) {
		input.ContentType = aws.String("application/octet-stream")
		input.ContentDisposition = aws.String("attachment")
	} else if contentType != "" {
		input.ContentType = aws.String(contentType)
		if !isSafeInlineMediaContentType(contentType) {
			input.ContentDisposition = aws.String("attachment")
		}
	}

	_, err := r.client.PutObject(ctx, input)
	if err != nil {
		return "", fmt.Errorf("failed to upload object to R2: %w", err)
	}

	return r.GetPublicURL(cleanKey), nil
}

// PresignPut hands out a short-lived PUT ticket for one object key. A configured
// public origin is not a precondition: deployments that serve objects through
// the gateway download route still accept the bytes this way, so the ticket is
// refused only when the backend cannot presign at all.
func (r *R2StorageDriver) PresignPut(ctx context.Context, key string, contentType string, contentLength int64, ttl time.Duration) (*PresignResult, error) {
	if r.presign == nil {
		return nil, ErrPresignUnsupported
	}
	if contentLength <= 0 {
		return nil, fmt.Errorf("presign content length must be positive")
	}
	if ttl < time.Second || ttl > 7*24*time.Hour {
		return nil, fmt.Errorf("presign ttl must be between one second and seven days")
	}
	cleanKey := strings.TrimPrefix(key, "/")
	if cleanKey == "" {
		return nil, fmt.Errorf("storage key cannot be empty")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	putInput := &s3.PutObjectInput{
		Bucket:        aws.String(r.bucket),
		Key:           aws.String(cleanKey),
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(contentLength),
		IfNoneMatch:   aws.String("*"),
	}
	if !isSafeInlineMediaContentType(contentType) || isActiveWebKeyExtension(cleanKey) {
		putInput.ContentDisposition = aws.String("attachment")
	}
	req, err := r.presign.PresignPutObject(ctx, putInput, func(o *s3.PresignOptions) {
		o.Expires = ttl
	})
	if err != nil {
		return nil, fmt.Errorf("failed to presign object upload: %w", err)
	}

	headers := make(map[string]string, len(req.SignedHeader))
	for name, values := range req.SignedHeader {
		if len(values) == 0 {
			continue
		}
		headers[name] = strings.Join(values, ",")
	}

	return &PresignResult{
		URL:       req.URL,
		Method:    strings.ToUpper(req.Method),
		Headers:   headers,
		ExpiresAt: time.Now().Add(ttl),
	}, nil
}

// Head avoids receiving object data during upload confirmation and artifact resolution.
func (r *R2StorageDriver) Head(ctx context.Context, key string) (*ObjectMetadata, error) {
	output, err := r.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(strings.TrimPrefix(key, "/"))})
	if err != nil {
		var apiError smithy.APIError
		if errors.As(err, &apiError) && (apiError.ErrorCode() == "NotFound" || apiError.ErrorCode() == "NoSuchKey") {
			return nil, ErrObjectNotFound
		}
		return nil, fmt.Errorf("failed to inspect object in R2: %w", err)
	}
	return &ObjectMetadata{ContentType: aws.ToString(output.ContentType), Size: aws.ToInt64(output.ContentLength)}, nil
}

// PresignGet preserves browser Range requests while binding the final response policy.
func (r *R2StorageDriver) PresignGet(ctx context.Context, key, contentType, disposition string, ttl time.Duration) (*PresignResult, error) {
	if r.presign == nil {
		return nil, ErrPresignUnsupported
	}
	if ttl < time.Second || ttl > 7*24*time.Hour || strings.Trim(key, "/") == "" || strings.ContainsAny(contentType+disposition, "\r\n") {
		return nil, fmt.Errorf("invalid download ticket arguments")
	}
	request, err := r.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(r.bucket), Key: aws.String(strings.TrimPrefix(key, "/")),
		ResponseContentType: aws.String(contentType), ResponseContentDisposition: aws.String(disposition),
		ResponseCacheControl: aws.String("private, no-store"),
	}, func(options *s3.PresignOptions) { options.Expires = ttl })
	if err != nil {
		return nil, fmt.Errorf("failed to sign object download: %w", err)
	}
	return &PresignResult{URL: request.URL, Method: request.Method, ExpiresAt: time.Now().Add(ttl)}, nil
}

func (r *R2StorageDriver) Get(ctx context.Context, key string) (io.ReadCloser, string, int64, error) {
	cleanKey := strings.TrimPrefix(key, "/")
	output, err := r.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(r.bucket),
		Key:    aws.String(cleanKey),
	})
	if err != nil {
		return nil, "", 0, fmt.Errorf("failed to get object from R2: %w", err)
	}

	contentType := "application/octet-stream"
	if output.ContentType != nil && *output.ContentType != "" {
		contentType = *output.ContentType
	}
	var size int64
	if output.ContentLength != nil {
		size = *output.ContentLength
	}

	return output.Body, contentType, size, nil
}

func (r *R2StorageDriver) Delete(ctx context.Context, key string) error {
	cleanKey := strings.TrimPrefix(key, "/")
	_, err := r.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(r.bucket),
		Key:    aws.String(cleanKey),
	})
	if err != nil {
		return fmt.Errorf("failed to delete object from R2: %w", err)
	}
	return nil
}

func (r *R2StorageDriver) GetPublicURL(key string) string {
	return publicObjectURL(r.publicBaseURL, key)
}

func (r *R2StorageDriver) IsR2() bool {
	return true
}
