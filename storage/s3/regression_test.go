package s3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/duxweb/runa/storage"
)

func TestS3CopyQuotesETagAndMoveSameNoDelete(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	var ifMatch string
	deleteCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodDelete:
			deleteCalls++
			w.WriteHeader(http.StatusNoContent)
		case http.MethodHead:
			w.Header().Set("ETag", `"abc123"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodPut:
			ifMatch = r.Header.Get("X-Amz-Copy-Source-If-Match")
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<CopyObjectResult><LastModified>2026-07-03T00:00:00.000Z</LastModified><ETag>"abc123"</ETag></CopyObjectResult>`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	drv := Driver(
		Bucket("bucket"),
		Region("us-east-1"),
		Endpoint(server.URL),
		PathStyle(true),
	).(*driver)

	if err := drv.Copy(context.Background(), "a.txt", "b.txt", storage.FileOptions{CopySourceIfMatch: "abc123"}); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if ifMatch != `"abc123"` {
		t.Fatalf("CopySourceIfMatch = %q, want %q", ifMatch, `"abc123"`)
	}
	if err := drv.Move(context.Background(), "a.txt", "a.txt", storage.FileOptions{}); err != nil {
		t.Fatalf("move same: %v", err)
	}
	if deleteCalls != 0 {
		t.Fatalf("Move(same, same) called Delete %d times", deleteCalls)
	}
	if err := drv.Copy(context.Background(), "a/..", "b.txt", storage.FileOptions{}); err == nil {
		t.Fatal("expected error for trailing /.. path")
	}
}

func TestS3BatchDeleteReportsPartialErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<DeleteResult><Error><Key>bad.txt</Key><Code>AccessDenied</Code><Message>denied</Message></Error></DeleteResult>`))
	}))
	defer server.Close()

	cfg := aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("test", "test", ""),
	}
	client := awss3.NewFromConfig(cfg, func(o *awss3.Options) {
		o.BaseEndpoint = aws.String(server.URL)
		o.UsePathStyle = true
	})
	drv := Driver(Bucket("bucket"), Client(client)).(*driver)

	err := drv.Delete(context.Background(), "ok.txt", "bad.txt")
	if err == nil || !strings.Contains(err.Error(), "bad.txt") {
		t.Fatalf("expected partial delete error mentioning bad.txt, got: %v", err)
	}
}
