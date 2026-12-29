package store

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Object is one entry of a listing.
type Object struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// List returns every object whose key begins with prefix, in order of key.
func (b *Bucket) List(ctx context.Context, prefix string) ([]Object, error) {
	objects, _, err := b.list(ctx, url.Values{"list-type": {"2"}, "prefix": {prefix}})
	return objects, err
}

// Folders returns the folders directly in a folder, each with its whole path and a
// slash at the end.
func (b *Bucket) Folders(ctx context.Context, in string) ([]string, error) {
	_, folders, err := b.list(ctx, url.Values{"list-type": {"2"}, "prefix": {in}, "delimiter": {"/"}})
	return folders, err
}

func (b *Bucket) list(ctx context.Context, query url.Values) (all []Object, folders []string, err error) {
	prefix := query.Get("prefix")
	for {
		resp, err := b.Do(ctx, Request{Method: http.MethodGet, Query: query})
		if err != nil {
			return nil, nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, nil, answerError("list "+prefix, resp.StatusCode, body)
		}
		var page struct {
			XMLName               xml.Name `xml:"ListBucketResult"`
			Contents              []Object
			CommonPrefixes        []struct{ Prefix string }
			IsTruncated           bool
			NextContinuationToken string
		}
		if err := xml.Unmarshal(body, &page); err != nil {
			return nil, nil, fmt.Errorf("list %s: %w", prefix, err)
		}
		all = append(all, page.Contents...)
		for _, p := range page.CommonPrefixes {
			folders = append(folders, p.Prefix)
		}
		if !page.IsTruncated {
			return all, folders, nil
		}
		if page.NextContinuationToken == "" || page.NextContinuationToken == query.Get("continuation-token") {
			return nil, nil, errors.New("list " + prefix + ": the bucket cut the listing off and did not say how to go on")
		}
		query.Set("continuation-token", page.NextContinuationToken)
	}
}

// GetJSON reads a small JSON object.
func (b *Bucket) GetJSON(ctx context.Context, key string, into any) error {
	return b.getJSON(ctx, key, into)
}
