package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.16.1", "0.16.0", true},
		{"0.17.0", "0.16.12", true},
		{"0.16.10", "0.16.9", true},
		{"v1.0.0", "0.99.99", true},
		{"0.16.0", "0.16.0", false},
		{"0.16.0", "0.16.1", false},
		{"0.16", "0.16.0", false},
		{"0.16.0.1", "0.16.0", true},
		{"1.0.0-beta", "0.16.0", true},
		{"dev", "0.16.0", false},
		{"0.16.0", "dev", true},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestPackageName(t *testing.T) {
	for _, c := range []struct {
		goos, goarch string
		kind         Kind
		want         string
	}{
		{"darwin", "arm64", Program, "mormiview-1.2.3-macos-arm64.zip"},
		{"darwin", "amd64", Program, ""}, // (no Intel build)
		{"windows", "amd64", Program, "mormiview-1.2.3-windows-x64.zip"},
		{"windows", "amd64", Setup, "mormiview-setup-1.2.3-windows-x64.exe"},
		{"linux", "amd64", Program, "mormiview-1.2.3-linux-x64.tar.gz"},
		{"linux", "amd64", Deb, "mormiview-1.2.3-linux-amd64.deb"},
		{"linux", "amd64", RPM, "mormiview-1.2.3-linux-x86_64.rpm"},
		{"linux", "arm64", Program, ""},
		{"plan9", "amd64", Program, ""},
	} {
		if got := PackageName(c.goos, c.goarch, "1.2.3", c.kind); got != c.want {
			t.Errorf("%s/%s: %q, want %q", c.goos, c.goarch, got, c.want)
		}
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	m, err := parseSums(strings.NewReader(h + "  a.zip\n" + strings.ToUpper(h) + " *b.exe\nnonsense\nzz  c\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m["a.zip"] != h || m["b.exe"] != h || len(m) != 2 {
		t.Errorf("%v", m)
	}
	if _, err := parseSums(strings.NewReader("nothing here\n")); err == nil {
		t.Error("an empty list was accepted")
	}
}

func TestGetOnlyReleaseAddresses(t *testing.T) {
	for _, u := range []string{"https://example.com/x", "https://api.github.com/repos/other/repo/releases/latest",
		"https://github.com/other/repo/releases/download/v1/x.zip", "http://api.github.com/repos/" + Repo + "/releases/latest",
		"https://github.com/" + Repo + "/releases/latest/x", "https://mormitech.com/"} {
		if _, err := get(context.Background(), u); err == nil || !strings.Contains(err.Error(), "not a release address") {
			t.Errorf("get(%s) = %v", u, err)
		}
	}
}

// A local server stands in for GitHub: the release list, SHA256SUMS.txt and one package.
func TestLatestSumsDownload(t *testing.T) {
	pkg := []byte(strings.Repeat("package bytes ", 5000))
	sum := sha256.Sum256(pkg)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/repos/" + Repo + "/releases/latest":
			dl := srv.URL + "/dl/v9.9.9/"
			w.Write([]byte(`{"tag_name":"v9.9.9","html_url":"https://github.com/x","body":"notes","assets":[` +
				`{"name":"SHA256SUMS.txt","browser_download_url":"` + dl + `SHA256SUMS.txt","size":1},` +
				`{"name":"p.zip","browser_download_url":"` + dl + `p.zip","size":70000},` +
				`{"name":"bad.zip","browser_download_url":"` + dl + `p.zip","size":70000}]}`))
		case "/dl/v9.9.9/SHA256SUMS.txt":
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  p.zip\n" + strings.Repeat("0", 64) + "  bad.zip\n"))
		case "/dl/v9.9.9/p.zip":
			w.Write(pkg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldAPI, oldDL := apiBase, dlBase
	apiBase, dlBase = srv.URL+"/api", srv.URL+"/dl/"
	defer func() { apiBase, dlBase = oldAPI, oldDL }()

	ctx := context.Background()
	rel, err := Latest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version() != "9.9.9" || rel.Notes != "notes" {
		t.Fatalf("%+v", rel)
	}
	sums, err := Sums(ctx, rel)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a, _ := rel.Asset("p.zip")
	var last int64
	if err := Download(ctx, a, sums["p.zip"], filepath.Join(dir, "p.zip"), func(d, _ int64) { last = d }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "p.zip")); string(got) != string(pkg) || last != int64(len(pkg)) {
		t.Errorf("download: %d bytes, progress %d", len(got), last)
	}
	bad, _ := rel.Asset("bad.zip")
	if err := Download(ctx, bad, sums["bad.zip"], filepath.Join(dir, "bad.zip"), nil); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("a damaged download was accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.zip")); err == nil {
		t.Error("the damaged download was left behind")
	}
}

// GitHub's API takes few questions an hour from one address (403 then): the version comes from where "the latest release" leads.
func TestLatestWithoutTheAPI(t *testing.T) {
	to := "/releases/tag/v9.9.9"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, to, http.StatusFound)
		case "/releases/tag/v9.9.9", "/login", "/releases/tag/nightly":
		default:
			http.Error(w, "rate limit exceeded", http.StatusForbidden)
		}
	}))
	defer srv.Close()
	oldAPI, oldDL, oldWeb := apiBase, dlBase, webBase
	apiBase, dlBase, webBase = srv.URL+"/api", srv.URL+"/releases/download/", srv.URL+"/releases/"
	defer func() { apiBase, dlBase, webBase = oldAPI, oldDL, oldWeb }()

	rel, err := Latest(context.Background())
	if err != nil || rel.Version() != "9.9.9" {
		t.Fatalf("%+v %v", rel, err)
	}
	for _, name := range []string{"SHA256SUMS.txt", "mormiview-9.9.9-windows-x64.zip", "mormiview-setup-9.9.9-windows-x64.exe", "mormiview-9.9.9-macos-arm64.zip"} {
		if a, ok := rel.Asset(name); !ok || a.URL != srv.URL+"/releases/download/v9.9.9/"+name {
			t.Errorf("%s: %+v", name, a)
		}
	}
	for _, to = range []string{"/login", "/releases/tag/nightly"} {
		if rel, err := Latest(context.Background()); err == nil || !strings.Contains(err.Error(), "403") {
			t.Errorf("%s: %+v %v, want the API's own error", to, rel, err)
		}
	}
}
