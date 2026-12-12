package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestExtractHTMLMarkdown(t *testing.T) {
	body := []byte(`<html><head><title>  My   Page </title>
<script>var secret = "nope";</script></head><body>
<nav>menu links</nav>
<article><h1>Heading One</h1>
<p>Some <strong>bold</strong> text with a <a href="/other">link</a>.</p>
<ul><li>first</li><li>second</li></ul>
<pre>code line</pre>
</article><footer>footer junk</footer></body></html>`)
	base, _ := url.Parse("https://example.com/docs/page")
	title, md := extractHTMLMarkdown(body, base)
	if title != "My Page" {
		t.Fatalf("title = %q", title)
	}
	for _, want := range []string{"# Heading One", "**bold**", "[link](https://example.com/other)", "- first", "code line"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
	for _, notWant := range []string{"nope", "menu links", "footer junk"} {
		if strings.Contains(md, notWant) {
			t.Errorf("markdown should not contain %q:\n%s", notWant, md)
		}
	}
}

func TestValidateFetchURLBlocksNonPublic(t *testing.T) {
	if fetchURLAllowPrivate {
		t.Skip("private fetch allowed in this environment")
	}
	for _, raw := range []string{
		"http://127.0.0.1/admin",
		"http://10.0.0.5/internal",
		"http://169.254.169.254/latest/meta-data",
		"ftp://example.com/file",
		"http://user:pass@example.com/",
		"https://[::1]/",
	} {
		if _, err := validateFetchURL(raw); err == nil {
			t.Errorf("expected %q to be blocked", raw)
		}
	}
}

func TestExecFetchURLTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<html><head><title>Doc Page</title></head><body><h2>Install</h2><p>Run the installer.</p></body></html>`))
	}))
	defer srv.Close()

	fetchURLAllowPrivate = true
	defer func() { fetchURLAllowPrivate = false }()

	var gotTitle, gotURL string
	out, err := execFetchURLTool(context.Background(), []byte(`{"url":"`+srv.URL+`/doc"}`), func(title, rawURL string) {
		gotTitle, gotURL = title, rawURL
	})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"Doc Page", "## Install", "Run the installer."} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if gotTitle != "Doc Page" || !strings.HasSuffix(gotURL, "/doc") {
		t.Errorf("source = %q %q", gotTitle, gotURL)
	}
}

func TestExecFetchURLToolBlocksMetadataIP(t *testing.T) {
	out, err := execFetchURLTool(context.Background(), []byte(`{"url":"http://169.254.169.254/latest/meta-data"}`), nil)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(out, "blocked") {
		t.Fatalf("expected blocked message, got: %s", out)
	}
}
