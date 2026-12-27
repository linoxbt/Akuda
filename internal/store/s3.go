// Package store talks to the bucket: signed S3 requests, and the JSON records
// that say who owns what.
package store

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

const unsignedPayload = "UNSIGNED-PAYLOAD"

// Bucket sends signed requests to one bucket.
type Bucket struct {
	endpoint *url.URL
	name     string
	creds    aws.Credentials // must never be logged
	signer   *v4.Signer
	client   *http.Client
}

// NewBucket returns a client for a bucket at an S3 endpoint such as
// https://<account>.r2.cloudflarestorage.com.
func NewBucket(endpoint, name, keyID, secret string) (*Bucket, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || strings.Trim(u.Path, "/") != "" {
		return nil, errors.New("endpoint must be a URL with a scheme and a host, and no path")
	}
	if name == "" || strings.Contains(name, "/") {
		return nil, errors.New("bucket name is missing or not valid")
	}
	if keyID == "" || secret == "" {
		return nil, errors.New("bucket key ID or secret is missing")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true // objects must pass through byte for byte
	transport.MaxIdleConnsPerHost = 32
	transport.ResponseHeaderTimeout = 2 * time.Minute
	return &Bucket{
		endpoint: u,
		name:     name,
		creds:    aws.Credentials{AccessKeyID: keyID, SecretAccessKey: secret},
		signer:   v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true }),
		client: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Name returns the bucket's name.
func (b *Bucket) Name() string { return b.name }

// Request is one S3 request. An empty Key means the bucket itself.
type Request struct {
	Method string
	Key    string
	Query  url.Values
	Header http.Header
	Body   io.Reader
	Length int64
	SHA256 string // hex digest of Body, "" to leave the body unsigned
}

// Do signs and sends a request. The caller closes the response body.
func (b *Bucket) Do(ctx context.Context, r Request) (*http.Response, error) {
	u := *b.endpoint
	u.Path = "/" + b.name
	if r.Key != "" {
		u.Path += "/" + r.Key
	}
	u.RawQuery = r.Query.Encode()
	body := r.Body
	if r.Length == 0 {
		body = nil
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	for name, values := range r.Header {
		req.Header[name] = values
	}
	req.ContentLength = r.Length
	hash := r.SHA256
	if hash == "" {
		hash = unsignedPayload
	}
	req.Header.Set("X-Amz-Content-Sha256", hash)
	if err := b.signer.SignHTTP(ctx, b.creds, req, hash, "s3", "auto", time.Now()); err != nil {
		return nil, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return resp, nil
}

var (
	// ErrNotFound means that the bucket answered and the object is not there.
	ErrNotFound = errors.New("object does not exist")
	// ErrConflict means that a conditional write found another state.
	ErrConflict = errors.New("object exists or has changed")
	// ErrUnavailable means that the bucket gave no answer, or one that it may
	// give differently a little later.
	ErrUnavailable = errors.New("the bucket is not available")
)

// ErrorCode reads the code of an S3 error answer, such as NoSuchKey.
func ErrorCode(body []byte) string {
	var e struct {
		XMLName xml.Name `xml:"Error"`
		Code    string
	}
	if xml.Unmarshal(body, &e) != nil {
		return ""
	}
	return e.Code
}

const maxRecord = 1 << 20

func (b *Bucket) getSmall(ctx context.Context, key string) (body []byte, etag string, err error) {
	resp, err := b.Do(ctx, Request{Method: http.MethodGet, Key: key})
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxRecord+1))
	if err != nil {
		return nil, "", err
	}
	switch {
	case resp.StatusCode == http.StatusOK && len(body) <= maxRecord:
		return body, resp.Header.Get("ETag"), nil
	case resp.StatusCode == http.StatusNotFound && ErrorCode(body) == "NoSuchKey":
		// Only this is "not there". A 404 for the bucket is a broken setup, and
		// must not read as "this machine owns nothing".
		return nil, "", ErrNotFound
	}
	return nil, "", answerError("get "+key, resp.StatusCode, body)
}

func (b *Bucket) putSmall(ctx context.Context, key string, body []byte, condition, value string) error {
	resp, err := b.Do(ctx, Request{
		Method: http.MethodPut, Key: key, Body: bytes.NewReader(body), Length: int64(len(body)),
		Header: http.Header{"Content-Type": {"application/json"}, condition: {value}},
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, maxRecord))
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusPreconditionFailed, http.StatusConflict:
		return ErrConflict
	}
	return answerError("put "+key, resp.StatusCode, answer)
}

func (b *Bucket) delete(ctx context.Context, key string) error {
	resp, err := b.Do(ctx, Request{Method: http.MethodDelete, Key: key})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, maxRecord))
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return answerError("delete "+key, resp.StatusCode, answer)
}

func answerError(what string, status int, body []byte) error {
	err := fmt.Errorf("%s: bucket answered %d %s", what, status, ErrorCode(body))
	if status >= 500 || status == http.StatusTooManyRequests {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return err
}
