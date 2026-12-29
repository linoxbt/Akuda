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
	// ErrUnclear means that a write may have happened, and that nobody could look.
	ErrUnclear = errors.New("it is not known whether this was written")
	// ErrLocked means that a bucket lock keeps the object from being deleted.
	ErrLocked = errors.New("the object is locked")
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

// LockedCode is R2's error for an object that a bucket lock rule protects.
const LockedCode = "ObjectLockedByBucketPolicy"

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

const (
	writeTries  = 4
	readTries   = 3
	readTimeout = 30 * time.Second
)

// putRecord writes a record under a condition. After an answer that leaves open
// whether it was written, it reads the record before it tries again or gives up:
// no error of putRecord but ErrUnclear leaves the caller guessing.
func (b *Bucket) putRecord(ctx context.Context, key string, body []byte, condition, value string) error {
	unclear := false
	for try := 1; ; try++ {
		err := b.putSmall(ctx, key, body, condition, value)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, ErrUnavailable):
			unclear = true
		case !errors.Is(err, ErrConflict) || !unclear:
			return err
		}
		// A conflict after an unclear try can be with that try itself.
		found, etag, readErr := b.readBack(ctx, key)
		there := readErr == nil
		if readErr != nil && !errors.Is(readErr, ErrNotFound) {
			return fmt.Errorf("%w: %s: %w", ErrUnclear, key, errors.Join(err, readErr))
		}
		if there && bytes.Equal(found, body) {
			return nil
		}
		if as := condition == "If-None-Match" && !there || condition == "If-Match" && there && etag == value; !as {
			return ErrConflict // somebody else wrote it
		}
		if try == writeTries || ctx.Err() != nil {
			return fmt.Errorf("read again, and not written: %w", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(try) * 500 * time.Millisecond):
		}
	}
}

// readBack also works after ctx has ended, because an interrupted write needs it too.
func (b *Bucket) readBack(ctx context.Context, key string) (body []byte, etag string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
	defer cancel()
	for try := 1; ; try++ {
		body, etag, err = b.getSmall(ctx, key)
		if err == nil || errors.Is(err, ErrNotFound) || try == readTries {
			return body, etag, err
		}
		time.Sleep(time.Duration(try) * 500 * time.Millisecond)
	}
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

// DeleteArchived deletes a backup's or WAL's object. It returns ErrLocked if the bucket
// does not allow that yet.
func (b *Bucket) DeleteArchived(ctx context.Context, key string) error {
	if !strings.HasPrefix(key, lineagesRoot) || !strings.Contains(key, "/walg/") {
		return fmt.Errorf("%s is not in an archive", key)
	}
	return b.delete(ctx, key)
}

// LockCheck writes a small object where the archives are and tries to delete it.
func (b *Bucket) LockCheck(ctx context.Context) (locked bool, key string, err error) {
	key = lineagesRoot + "lock-check/" + time.Now().UTC().Format(drillTime)
	if err := b.putRecord(ctx, key, []byte("{}"), "If-None-Match", "*"); err != nil {
		return false, key, err
	}
	err = b.delete(ctx, key)
	if errors.Is(err, ErrLocked) {
		return true, key, nil
	}
	return false, key, err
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
	if resp.StatusCode == http.StatusConflict && ErrorCode(answer) == LockedCode {
		return fmt.Errorf("delete %s: %w", key, ErrLocked)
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
