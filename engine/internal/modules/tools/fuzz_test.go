package tools

import (
	"net/netip"
	"net/url"
	"path"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzReadPage(f *testing.F) {
	for _, seed := range []string{"<title>A</title><h1>B</h1><a href='/x'>c</a>", "<pre>a<pre>b", "<script>alert(1)</script>x", "<a href='javascript:1'>y", "</a></pre></table>", "<svg><title>"} {
		f.Add([]byte(seed))
	}
	base, err := url.Parse("https://example.com/docs/")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		for _, to := range readPage(body, base).links {
			if to.Scheme != "http" && to.Scheme != "https" || to.Host != base.Host {
				t.Fatalf("a link leaves the site: %s", to)
			}
		}
	})
}

func FuzzPublicAddress(f *testing.F) {
	for _, seed := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "fd00::1", "8.8.8.8"} {
		f.Add(netip.MustParseAddr(seed).AsSlice())
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		ip, ok := netip.AddrFromSlice(raw)
		if !ok {
			return
		}
		plain := ip.Unmap()
		private := plain.IsLoopback() || plain.IsPrivate() || plain.IsLinkLocalUnicast() || plain.IsUnspecified() || plain.IsMulticast()
		if private && publicAddress(netip.AddrPortFrom(ip, 443)) {
			t.Fatalf("%s is private but may be opened", ip)
		}
	})
}

func FuzzGlob(f *testing.F) {
	for _, seed := range [][2]string{{"**/*.go", "a/b.go"}, {"notes/ọjọ́.txt", "notes/ọjọ́.txt"}, {"*.{a", "x"}, {"a/[", "a/["}} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, pattern, name string) {
		if match, err := globMatcher(pattern); err == nil {
			match(name)
		}
		if !utf8.ValidString(name) || strings.ContainsAny(name, "*?[]\\\n") || !strings.Contains(name, "/") || strings.TrimSpace(name) != name || path.Clean(name) != name {
			return
		}
		match, err := globMatcher(name)
		if err != nil || !match(name) {
			t.Fatalf("%q does not match itself: %v", name, err)
		}
	})
}

func FuzzCommandKinds(f *testing.F) {
	for _, seed := range []string{"ls", "echo hi; rm -rf x", "pip install a && sudo ls", "'", "a | xargs rm", "$(rm x)", "&&||;"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, line string) {
		kinds(line)
		if deletes, _, admin := kinds(line + "\nrm -rf folder"); !deletes && admin == "" && !strings.ContainsAny(line, "'\"\\`#<$") {
			t.Fatalf("deleting after %q went unnoticed", line)
		}
	})
}
