package policy

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Action is what an S3 request would do to the bucket.
type Action string

const (
	ActionUnknown           Action = "unknown"
	ActionWhoAmI            Action = "whoami"
	ActionCurrent           Action = "current"
	ActionGetReceived       Action = "get_received"
	ActionGetObject         Action = "get_object"
	ActionHeadObject        Action = "head_object"
	ActionListObjects       Action = "list_objects"
	ActionPutObject         Action = "put_object"
	ActionCreateMultipart   Action = "create_multipart"
	ActionUploadPart        Action = "upload_part"
	ActionCompleteMultipart Action = "complete_multipart"
	ActionAbortMultipart    Action = "abort_multipart"
	ActionDeleteObject      Action = "delete_object"
	ActionDeleteObjects     Action = "delete_objects"
	ActionCopyObject        Action = "copy_object"
)

const (
	whoAmIPath    = "/whoami"
	currentPath   = "/current"
	receivedPath  = "/received/"
	lineagePrefix = "akuda/v1/lineages/"
	walgFolder    = "walg"
)

var (
	// What a receiver writes: WAL segments, and the histories of timelines.
	receivedName = regexp.MustCompile(`^([0-9A-F]{24}|[0-9A-F]{8}\.history)$`)

	// Lineage IDs are "lin_" and a ULID. A fixed length means that no ID can be
	// a prefix of another one.
	lineageID = regexp.MustCompile(`^lin_[0-9A-HJKMNP-TV-Z]{26}$`)

	// Everything WAL-G names is made of these characters. The list leaves out
	// '%', so a doubly encoded path is refused, and '+', which S3 servers
	// decode in different ways.
	safeKey = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// ReservedBucket reports whether a bucket's name is a path of the gateway itself.
func ReservedBucket(name string) bool {
	return "/"+name == whoAmIPath || "/"+name == currentPath || "/"+name+"/" == receivedPath
}

// ValidLineageID reports whether id has the form of a lineage ID.
func ValidLineageID(id string) bool { return lineageID.MatchString(id) }

// Request is a classified S3 request. The gateway must build the upstream
// request from Key and Query, never from the original URL, so that the bucket
// sees exactly what the policy checked.
type Request struct {
	Action  Action
	Key     string     // object key, or the prefix for a list
	Lineage string     // lineage that Key lies in, "" if it lies in none
	Query   url.Values // decoded once
}

// Classify works out what a request does. escapedPath is the path as it was
// sent, still percent-encoded. An error means that the request must be refused.
func Classify(method, escapedPath, rawQuery string, header http.Header, bucket string) (Request, error) {
	req := Request{Action: ActionUnknown}

	path, err := cleanPath(escapedPath)
	if err != nil {
		return req, err
	}
	if req.Query, err = parseQuery(rawQuery); err != nil {
		return req, err
	}

	if path == whoAmIPath {
		if method == http.MethodGet && len(req.Query) == 0 {
			req.Action = ActionWhoAmI
		}
		return req, nil
	}

	if path == currentPath {
		if method == http.MethodGet && len(req.Query) == 0 {
			req.Action = ActionCurrent
		}
		return req, nil
	}
	if name, ok := strings.CutPrefix(path, receivedPath); ok {
		if method == http.MethodGet && len(req.Query) == 0 && receivedName.MatchString(name) {
			req.Action, req.Key = ActionGetReceived, name
		}
		return req, nil
	}

	// Path-style only: /<bucket> or /<bucket>/<key>.
	name, key, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if bucket == "" || name != bucket {
		return req, errors.New("path is not in the configured bucket")
	}

	if key == "" {
		req.Action = bucketAction(method, req.Query)
		if req.Action == ActionListObjects {
			req.Key = req.Query.Get("prefix")
			if req.Key != "" {
				if err := checkKey(req.Key); err != nil {
					return req, err
				}
			}
			req.Lineage = lineageOf(req.Key, true)
		}
		return req, nil
	}

	req.Key = key
	req.Lineage = lineageOf(key, false)
	req.Action = objectAction(method, req.Query, header)
	return req, nil
}

// cleanPath decodes a path once and refuses every form that two parsers could
// read in different ways. It refuses, and never repairs.
func cleanPath(escaped string) (string, error) {
	lower := strings.ToLower(escaped)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return "", errors.New("path has an encoded slash")
	}
	path, err := url.PathUnescape(escaped)
	if err != nil {
		return "", errors.New("path has invalid percent-encoding")
	}
	if !strings.HasPrefix(path, "/") {
		return "", errors.New("path is not absolute")
	}
	if err := checkKey(path); err != nil {
		return "", err
	}
	return path, nil
}

func checkKey(s string) error {
	if !safeKey.MatchString(s) {
		return errors.New("path has a character that is not allowed")
	}
	if strings.Contains(s, "//") {
		return errors.New("path has a double slash")
	}
	for _, segment := range strings.Split(s, "/") {
		if segment == "." || segment == ".." {
			return errors.New("path has a dot segment")
		}
	}
	return nil
}

func parseQuery(raw string) (url.Values, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return nil, errors.New("query is malformed")
	}
	for _, values := range query {
		if len(values) != 1 {
			return nil, errors.New("query has a repeated parameter")
		}
	}
	return query, nil
}

// lineageOf returns the lineage whose walg/ folder holds key. For a list the
// key is a prefix, so it must reach past the slash after walg: a shorter prefix
// would also match objects outside the folder.
func lineageOf(key string, isPrefix bool) string {
	rest, ok := strings.CutPrefix(key, lineagePrefix)
	if !ok {
		return ""
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 || !lineageID.MatchString(parts[0]) || parts[1] != walgFolder {
		return ""
	}
	if !isPrefix && (parts[2] == "" || strings.HasSuffix(parts[2], "/")) {
		return ""
	}
	return parts[0]
}

func bucketAction(method string, query url.Values) Action {
	switch {
	case method == http.MethodPost && query.Has("delete"):
		return ActionDeleteObjects
	case method == http.MethodGet && only(query, "list-type", "prefix", "delimiter",
		"continuation-token", "start-after", "marker", "max-keys", "encoding-type", "fetch-owner"):
		return ActionListObjects
	}
	return ActionUnknown
}

func objectAction(method string, query url.Values, header http.Header) Action {
	// Any copy header makes it a copy, whatever else the request says.
	for name := range header {
		if strings.HasPrefix(strings.ToLower(name), "x-amz-copy-source") {
			return ActionCopyObject
		}
	}
	switch method {
	case http.MethodGet:
		if only(query, "partNumber") {
			return ActionGetObject
		}
	case http.MethodHead:
		if only(query, "partNumber") {
			return ActionHeadObject
		}
	case http.MethodPut:
		if only(query) {
			return ActionPutObject
		}
		if query.Get("partNumber") != "" && query.Get("uploadId") != "" && only(query, "partNumber", "uploadId") {
			return ActionUploadPart
		}
	case http.MethodPost:
		if query.Has("uploads") && only(query, "uploads") {
			return ActionCreateMultipart
		}
		if query.Get("uploadId") != "" && only(query, "uploadId") {
			return ActionCompleteMultipart
		}
	case http.MethodDelete:
		if query.Get("uploadId") != "" && only(query, "uploadId") {
			return ActionAbortMultipart
		}
		return ActionDeleteObject
	}
	return ActionUnknown
}

// only reports whether query has no parameter beyond the allowed ones. AWS SDKs
// add x-id, which just names the operation. A parameter nobody listed here,
// such as ?acl or ?versions, makes the action unknown, and unknown is refused.
func only(query url.Values, allowed ...string) bool {
next:
	for name := range query {
		if name == "x-id" {
			continue
		}
		for _, a := range allowed {
			if name == a {
				continue next
			}
		}
		return false
	}
	return true
}
