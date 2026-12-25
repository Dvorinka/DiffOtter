package forge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// DefaultMaxFileBytes bounds one related-context file fetch when the caller
// passes no explicit cap.
const DefaultMaxFileBytes = 64 * 1024

// MaxFilePathBytes bounds one repository-relative file path at the fetch
// boundary.
const MaxFilePathBytes = 512

// ErrFileTooLarge means a fetched file exceeds the caller's byte cap. The
// caller records the skip; the content is never truncated into context.
var ErrFileTooLarge = errors.New("file exceeds size cap")

// FileContent is one bounded file fetched read-only from a repository at its
// default branch. Content is transient review context: callers record the
// digest and byte count, never the raw source.
type FileContent struct {
	Path    string
	Content []byte
	Digest  string // "sha256:<hex>" of Content
}

// FileFetcher is the bounded read-only file fetch capability behind the
// forge boundary, used for opt-in cross-repository context. Adapters
// implement it with GET requests only; it never writes to the forge and
// never lists or indexes repository contents.
type FileFetcher interface {
	FetchFile(ctx context.Context, installationID int64, owner, repo, path string, maxBytes int64) (*FileContent, error)
}

// AsFileFetcher returns the FileFetcher capability of f, or nil when the
// adapter does not implement bounded file fetch.
func AsFileFetcher(f Forge) FileFetcher {
	if f == nil {
		return nil
	}
	ff, _ := f.(FileFetcher)
	return ff
}

// NewFileContent builds a FileContent with its SHA-256 digest.
func NewFileContent(path string, content []byte) *FileContent {
	sum := sha256.Sum256(content)
	return &FileContent{Path: path, Content: content, Digest: "sha256:" + hex.EncodeToString(sum[:])}
}

// ValidateFilePath checks a repository-relative exact file path at the fetch
// boundary, as defense in depth behind policy validation. It rejects empty
// paths, absolute paths, empty/dot/parent segments, backslashes, control
// characters, and glob metacharacters, so adapters never build a request
// path from unsafe input and never need to expand patterns.
func ValidateFilePath(p string) error {
	if p == "" {
		return errors.New("file path is required")
	}
	if len(p) > MaxFilePathBytes {
		return fmt.Errorf("file path exceeds %d bytes", MaxFilePathBytes)
	}
	if strings.HasPrefix(p, "/") {
		return errors.New("file path must be repository-relative, not absolute")
	}
	if strings.HasSuffix(p, "/") {
		return errors.New("file path must name a file, not a directory")
	}
	if strings.ContainsAny(p, "*?[") {
		return errors.New("file path must be exact, not a glob pattern")
	}
	if strings.ContainsAny(p, "\\") {
		return errors.New("file path must not contain backslashes")
	}
	for _, segment := range strings.Split(p, "/") {
		switch segment {
		case "", ".", "..":
			return errors.New("file path must not contain empty, . or .. segments")
		}
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return errors.New("file path must not contain control characters")
		}
	}
	return nil
}

// EscapePathSegments escapes each slash-separated segment of a validated
// repository-relative path for use inside a request URL path, preserving the
// segment separators.
func EscapePathSegments(p string) string {
	segments := strings.Split(p, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}
