package util

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileURIRoundTrip(t *testing.T) {
	for _, name := range []string{"a b", "literal%20", "hash#name", "Grüße_日本語"} {
		p := filepath.Join(t.TempDir(), name, "types.bhaus")
		uri := PathToURI(p)
		got, err := FileURIToPath(uri)
		if err != nil || got != p {
			t.Fatalf("round trip %q via %q = %q, %v", p, uri, got, err)
		}
		if CanonicalURI(uri) != uri || strings.ContainsAny(uri, " #") {
			t.Fatalf("non-canonical URI %q", uri)
		}
	}
}

func TestForeignFilePaths(t *testing.T) {
	for _, tc := range []struct{ path, uri, decoded string }{
		{`c:\Users\a b\100%#ü.bhaus`, "file:///C:/Users/a%20b/100%25%23%C3%BC.bhaus", "/C:/Users/a b/100%#ü.bhaus"},
		{`\\SERVER\share\a b.bhaus`, "file://server/share/a%20b.bhaus", "//server/share/a b.bhaus"},
		{"//server/share/a b.bhaus", "file://server/share/a%20b.bhaus", "//server/share/a b.bhaus"},
	} {
		if got := PathToURI(tc.path); got != tc.uri {
			t.Errorf("PathToURI(%q) = %q, want %q", tc.path, got, tc.uri)
		}
		want := tc.decoded
		if runtime.GOOS == "windows" && strings.HasPrefix(want, "/C:") {
			want = want[1:]
		}
		got, err := FileURIToPath(tc.uri)
		if err != nil || got != filepath.FromSlash(want) {
			t.Errorf("FileURIToPath(%q) = %q, %v; want %q", tc.uri, got, err, want)
		}
		if got := CanonicalURI(tc.uri); got != tc.uri {
			t.Errorf("canonical %q = %q", tc.uri, got)
		}
	}
}

func TestCanonicalFileURIs(t *testing.T) {
	canonical := PathToURI(filepath.Join(t.TempDir(), "a b", "root.bhaus"))
	for _, uri := range []string{
		strings.Replace(canonical, "/root.bhaus", "/./root.bhaus", 1),
		strings.Replace(strings.Replace(canonical, "file:///", "file://localhost/", 1), "%20", " ", 1),
		strings.Replace(canonical, "file:", "FILE:", 1),
	} {
		if got := CanonicalURI(uri); got != canonical {
			t.Errorf("CanonicalURI(%q) = %q", uri, got)
		}
	}
}

func TestRejectUnsupportedFileURIs(t *testing.T) {
	for _, uri := range []string{"untitled:model", "https://example.com/a.bhaus", "file:relative.bhaus", "file:///bad%xx", "file:///a?query", "file:///a#fragment", "file:///a#", "file:///a%00", "file://user@host/a", "file://host:42/a"} {
		if p, err := FileURIToPath(uri); err == nil || p != "" {
			t.Errorf("FileURIToPath(%q) = %q, %v", uri, p, err)
		}
		if got := URIToPath(uri); got != "" {
			t.Errorf("URIToPath(%q) = %q, want empty", uri, got)
		}
		if got := CanonicalURI(uri); got != uri {
			t.Errorf("unsupported identity %q changed to %q", uri, got)
		}
	}
}
