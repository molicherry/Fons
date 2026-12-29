package sqlite

import (
	"net/url"
	"path/filepath"
)

// FileURL represents an absolute local filesystem path as a SQLite file URI.
// Callers normalize and validate the storage path before constructing a URI.
// A Windows drive belongs in the path, never in the URI authority: C:/x needs
// file:///C:/x, whereas net/url serializes an unprefixed C:/x as file://C:/x.
// Keeping Path unescaped here lets net/url escape spaces, #, ? and % exactly
// once, independently of the caller's SQLite query options.
func FileURL(path string) url.URL {
	path = filepath.ToSlash(path)
	if len(path) >= 3 && path[1] == ':' && path[2] == '/' && ((path[0] >= 'a' && path[0] <= 'z') || (path[0] >= 'A' && path[0] <= 'Z')) {
		path = "/" + path
	}
	return url.URL{Scheme: "file", Path: path}
}
