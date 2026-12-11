// Package s3 uploads one file to an S3-compatible bucket with a path-style PUT signed with AWS
// Signature Version 4, which AWS, Hetzner Object Storage, MinIO and R2 all accept. It is the
// whole client dboss needs, so the binary carries no SDK.
package s3

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"dboss/internal/config"
)

const (
	defaultRegion = "us-east-1"
	algorithm     = "AWS4-HMAC-SHA256"
	amzDate       = "20060102T150405Z"
	shortDate     = "20060102"
)

// client has no timeout of its own: an upload is bounded by the caller's context, since a big
// dump takes as long as it takes.
var client = &http.Client{}

// Put uploads the file at path as key. payloadSHA256 is the file's hex SHA-256, which the
// signature covers, so a file changed after it was hashed is refused by the bucket.
func Put(ctx context.Context, target config.S3, key, path, payloadSHA256 string, size int64) error {
	endpoint, err := url.Parse(target.Endpoint)
	if err != nil {
		return fmt.Errorf("s3 endpoint: %w", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	objectPath := "/" + target.Bucket + "/" + strings.TrimPrefix(key, "/")
	location := &url.URL{Scheme: endpoint.Scheme, Host: endpoint.Host, Path: objectPath, RawPath: escapePath(objectPath)}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, location.String(), file)
	if err != nil {
		return err
	}
	request.ContentLength = size
	request.Header.Set("Content-Type", "application/zip")
	sign(request, target, payloadSHA256, time.Now())
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("s3 put %s: %w", key, err)
	}
	defer response.Body.Close()
	if response.StatusCode/100 == 2 {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil
	}
	return fmt.Errorf("s3 put %s: %s", key, failure(response))
}

// failure reads the bucket's XML error, falling back to the status line.
func failure(response *http.Response) string {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	var answer struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(body, &answer) == nil && answer.Code != "" {
		if answer.Message != "" {
			return fmt.Sprintf("%s (%s: %s)", response.Status, answer.Code, answer.Message)
		}
		return fmt.Sprintf("%s (%s)", response.Status, answer.Code)
	}
	return response.Status
}

// sign sets the x-amz headers and the Authorization header on request.
func sign(request *http.Request, target config.S3, payloadSHA256 string, at time.Time) {
	at = at.UTC()
	region := target.Region
	if region == "" {
		region = defaultRegion
	}
	request.Header.Set("X-Amz-Date", at.Format(amzDate))
	request.Header.Set("X-Amz-Content-Sha256", payloadSHA256)
	headers := map[string]string{
		"host":                 request.URL.Host,
		"x-amz-content-sha256": payloadSHA256,
		"x-amz-date":           at.Format(amzDate),
	}
	signed, signature := signature(request.Method, request.URL.EscapedPath(), request.URL.RawQuery, headers, payloadSHA256, target.SecretKey, region, at)
	scope := strings.Join([]string{at.Format(shortDate), region, "s3", "aws4_request"}, "/")
	request.Header.Set("Authorization", fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s", algorithm, target.AccessKey, scope, signed, signature))
}

// signature computes the Signature Version 4 of one request: headers are the signed headers,
// lowercase names, and the result is their list and the hex signature.
func signature(method, escapedPath, rawQuery string, headers map[string]string, payloadSHA256, secret, region string, at time.Time) (string, string) {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + strings.TrimSpace(headers[name]) + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{method, escapedPath, canonicalQuery(rawQuery), canonicalHeaders.String(), signed, payloadSHA256}, "\n")
	scope := strings.Join([]string{at.Format(shortDate), region, "s3", "aws4_request"}, "/")
	digest := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{algorithm, at.Format(amzDate), scope, hex.EncodeToString(digest[:])}, "\n")
	key := hmacSHA256([]byte("AWS4"+secret), at.Format(shortDate))
	for _, part := range []string{region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	return signed, hex.EncodeToString(hmacSHA256(key, toSign))
}

// canonicalQuery sorts the query by name and value, each URI-encoded.
func canonicalQuery(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	values, _ := url.ParseQuery(rawQuery)
	pairs := make([]string, 0, len(values))
	for name, list := range values {
		for _, value := range list {
			pairs = append(pairs, escape(name)+"="+escape(value))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

// escapePath URI-encodes every segment of an object path, keeping the slashes.
func escapePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = escape(segment)
	}
	return strings.Join(segments, "/")
}

// escape is the Signature Version 4 encoding: every byte but A-Z a-z 0-9 - . _ ~ as %XX.
func escape(value string) string {
	var out strings.Builder
	for i := range len(value) {
		c := value[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			out.WriteByte(c)
			continue
		}
		fmt.Fprintf(&out, "%%%02X", c)
	}
	return out.String()
}

func hmacSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}
