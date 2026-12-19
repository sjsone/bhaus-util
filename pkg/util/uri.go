package util

import (
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// FileURIToPath decodes an absolute file URI. Unsupported schemes, malformed escapes, relative file URIs, queries and fragments are errors. Remote hosts denote UNC paths (//host/share on Unix, \\host\share on Windows).
func FileURIToPath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(u.Scheme, "file") || u.Opaque != "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(uri, "#") ||
		!strings.HasPrefix(u.Path, "/") || strings.ContainsAny(u.Path, "\x00\\") || strings.ContainsAny(u.Host, ":\\") {
		return "", fmt.Errorf("unsupported file URI %q", uri)
	}
	p := path.Clean(u.Path)
	if len(p) > 3 && p[0] == '/' && isDrivePath(p[1:]) {
		p = "/" + strings.ToUpper(p[1:2]) + p[2:]
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		p = "//" + strings.ToLower(u.Host) + "/" + strings.TrimPrefix(p, "/")
	} else if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && isDrivePath(p[1:]) {
		p = p[1:]
	}
	return filepath.FromSlash(p), nil
}

// URIToPath accepts a file URI or a plain filesystem path. Invalid and unsupported URIs return an empty string; they must never be read from disk.
func URIToPath(uri string) string {
	if filepath.IsAbs(uri) || isDrivePath(uri) || strings.HasPrefix(uri, `\\`) {
		return uri
	}
	u, err := url.Parse(uri)
	if err == nil && u.Scheme == "" || err != nil && !strings.Contains(uri, ":") {
		return uri
	}
	p, _ := FileURIToPath(uri)
	return p
}

// PathToURI returns a canonical, escaped absolute file URI. Windows drive and UNC paths are recognized on every platform so foreign paths remain portable.
func PathToURI(p string) string {
	if isDrivePath(p) || strings.HasPrefix(p, `\\`) {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	if strings.HasPrefix(p, "//") {
		host, rest, _ := strings.Cut(strings.TrimPrefix(p, "//"), "/")
		return (&url.URL{Scheme: "file", Host: strings.ToLower(host), Path: path.Clean("/" + rest)}).String()
	}
	if isDrivePath(p) {
		p = "/" + strings.ToUpper(p[:1]) + p[1:]
	} else {
		absolute, err := filepath.Abs(p)
		if err != nil {
			return ""
		}
		p = filepath.ToSlash(absolute)
	}
	return (&url.URL{Scheme: "file", Path: path.Clean(p)}).String()
}

// CanonicalURI normalizes file URI spelling for cache keys. Other schemes and invalid file URIs retain their identity and cannot acquire disk dependencies.
func CanonicalURI(uri string) string {
	if p, err := FileURIToPath(uri); err == nil {
		return PathToURI(p)
	}
	return uri
}

func isDrivePath(p string) bool {
	return len(p) >= 3 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) &&
		p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}
