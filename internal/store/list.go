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
	var all []Object
	query := url.Values{"list-type": {"2"}, "prefix": {prefix}}
	for {
		resp, err := b.Do(ctx, Request{Method: http.MethodGet, Query: query})
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, answerError("list "+prefix, resp.StatusCode, body)
		}
		var page struct {
			XMLName               xml.Name `xml:"ListBucketResult"`
			Contents              []Object
			IsTruncated           bool
			NextContinuationToken string
		}
		if err := xml.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("list %s: %w", prefix, err)
		}
		all = append(all, page.Contents...)
		if !page.IsTruncated {
			return all, nil
		}
		if page.NextContinuationToken == "" || page.NextContinuationToken == query.Get("continuation-token") {
			return nil, errors.New("list " + prefix + ": the bucket cut the listing off and did not say how to go on")
		}
		query.Set("continuation-token", page.NextContinuationToken)
	}
}

// GetJSON reads a small JSON object.
func (b *Bucket) GetJSON(ctx context.Context, key string, into any) error {
	return b.getJSON(ctx, key, into)
}
