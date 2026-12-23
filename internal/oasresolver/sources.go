package oasresolver

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

// SourceResult is the outcome of loading one sourceDescription: either
// a loaded Source or the error that prevented it.
type SourceResult struct {
	Name   string
	URL    string
	Path   string // resolved local path or fetched HTTPS URL, "" when resolution failed
	Source *Source
	Err    error
}

// LoadAll resolves and loads every OpenAPI sourceDescription against
// basePath, returning one result per attempted source so callers can
// either accumulate errors or fail fast. Non-openapi source types are
// skipped. HTTPS sources are fetched only when remote.Allow is set.
func LoadAll(ctx context.Context, descs []model.SourceDescription, basePath string, remote RemoteOptions) []SourceResult {
	results := make([]SourceResult, 0, len(descs))
	fetched := map[string]SourceResult{}
	for _, src := range descs {
		if src.Type != "" && src.Type != "openapi" {
			continue
		}
		r := SourceResult{Name: src.Name, URL: src.URL}
		if u, ok := remoteURL(src.URL); ok {
			if prev, done := fetched[u.String()]; done {
				r.Path, r.Source, r.Err = prev.Path, prev.Source, prev.Err
			} else {
				r.Source, r.Err = loadRemote(ctx, u, remote)
				if r.Err == nil {
					r.Path = u.Redacted()
				}
				fetched[u.String()] = r
			}
		} else {
			r.Path, r.Err = ResolveURL(src.URL, basePath)
			if r.Err == nil {
				r.Source, r.Err = Load(r.Path)
			}
		}
		results = append(results, r)
	}
	return results
}

func loadRemote(ctx context.Context, u *url.URL, remote RemoteOptions) (*Source, error) {
	raw, err := fetch(ctx, u, remote)
	if err != nil {
		return nil, err
	}
	return parse(raw, u.Redacted(), u)
}

// ResolveURL turns a local Arazzo source url into an absolute path.
// URLs naming a host have no local path and are rejected. Errors never
// quote the url's credentials.
func ResolveURL(rawURL, basePath string) (string, error) {
	if rawURL == "" {
		return "", errors.New("missing url")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		// *url.Error quotes the whole url; its cause does not.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return "", fmt.Errorf("invalid url: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return "", fmt.Errorf("remote url has no local path: %s", u.Redacted())
	case "file", "":
		if u.User != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
			return "", fmt.Errorf("url names a host, it has no local path: %s", u.Redacted())
		}
		// Windows opens such a path as a network share, whatever the slashes.
		if p := strings.ReplaceAll(u.Path, `\`, "/"); strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/??/") {
			return "", fmt.Errorf("url is a network path, not a local one: %s", u.Redacted())
		}
		if u.Scheme != "" || filepath.IsAbs(u.Path) {
			return filepath.FromSlash(u.Path), nil
		}
		return filepath.Join(basePath, filepath.FromSlash(u.Path)), nil
	}
	return "", fmt.Errorf("unsupported url scheme %q", u.Scheme)
}
