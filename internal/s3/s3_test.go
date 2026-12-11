package s3

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dboss/internal/config"
)

// TestSignatureMatchesTheAWSExample is the GET Object example from the Signature Version 4 docs:
// a wrong canonical request or key derivation changes the signature.
func TestSignatureMatchesTheAWSExample(t *testing.T) {
	empty := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	headers := map[string]string{
		"host":                 "examplebucket.s3.amazonaws.com",
		"range":                "bytes=0-9",
		"x-amz-content-sha256": empty,
		"x-amz-date":           "20130524T000000Z",
	}
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	signed, got := signature("GET", "/test.txt", "", headers, empty, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1", at)
	if signed != "host;range;x-amz-content-sha256;x-amz-date" {
		t.Fatalf("signed headers = %q", signed)
	}
	if want := "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"; got != want {
		t.Fatalf("signature = %s, want %s", got, want)
	}
}

func TestPutUploadsTheFilePathStyle(t *testing.T) {
	body := []byte("PK dump")
	sum := sha256.Sum256(body)
	file := filepath.Join(t.TempDir(), "BACKUP.zip")
	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}
	var got *http.Request
	var received []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		received, _ = io.ReadAll(r.Body)
	}))
	defer server.Close()
	target := config.S3{Endpoint: server.URL, Region: "fsn1", Bucket: "backups", AccessKey: "AKID", SecretKey: "secret"}
	if err := Put(context.Background(), target, "rudex/week/box 1/shop/BACKUP.zip", file, hex.EncodeToString(sum[:]), int64(len(body))); err != nil {
		t.Fatal(err)
	}
	if got.Method != http.MethodPut || got.URL.EscapedPath() != "/backups/rudex/week/box%201/shop/BACKUP.zip" {
		t.Fatalf("request = %s %s", got.Method, got.URL.EscapedPath())
	}
	if string(received) != string(body) || got.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) {
		t.Fatalf("body %q, payload hash %q", received, got.Header.Get("X-Amz-Content-Sha256"))
	}
	authorization := got.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "AWS4-HMAC-SHA256 Credential=AKID/") || !strings.Contains(authorization, "/fsn1/s3/aws4_request") {
		t.Fatalf("authorization = %q", authorization)
	}
}

func TestPutReportsTheBucketError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "BACKUP.zip")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`)
	}))
	defer server.Close()
	err := Put(context.Background(), config.S3{Endpoint: server.URL, Bucket: "backups", AccessKey: "a", SecretKey: "b"}, "k", file, "00", 1)
	if err == nil || !strings.Contains(err.Error(), "AccessDenied: Access Denied") {
		t.Fatalf("error = %v", err)
	}
}
