package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// apiBase and dlBase are where releases are read and downloaded (variables so tests can point them at a local server).
var (
	apiBase = "https://api.github.com"
	dlBase  = "https://github.com/" + Repo + "/releases/download/"
	webBase = "https://github.com/" + Repo + "/releases/"
)

// allowedURL: the only addresses get asks for, the release list of the repository and its release files.
func allowedURL(u string) bool {
	return strings.HasPrefix(u, apiBase+"/repos/"+Repo+"/releases/") || strings.HasPrefix(u, dlBase) || u == webBase+"latest"
}

// redirectHosts are where GitHub sends a download on to (its file storage).
func redirectAllowed(u *url.URL) bool {
	if dl, err := url.Parse(dlBase); err == nil && dl.Scheme == "http" && u.Host == dl.Host {
		return true // (a test server)
	}
	if u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com")
}

// get is a GET of an allowed address, answering the body of a 200 response.
func get(ctx context.Context, u string) (io.ReadCloser, error) {
	resp, err := request(ctx, u)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// request is the package's one network function.
func request(ctx context.Context, u string) (*http.Response, error) {
	if !allowedURL(u) {
		return nil, fmt.Errorf("not a release address: %s", u)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mormiview-update")
	if strings.HasPrefix(u, apiBase) {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	c := &http.Client{
		Timeout: 15 * time.Minute,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 5 || !redirectAllowed(r.URL) {
				return errors.New("unexpected redirect to " + r.URL.Host)
			}
			return nil
		},
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach GitHub: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, errors.New("no release found on GitHub")
		}
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	return resp, nil
}

// latestTag asks GitHub's website for the newest release: its address for "the latest" leads to the one of that release
// (…/releases/tag/v1.2.3). Only the address is read, not the page.
func latestTag(ctx context.Context) (string, error) {
	resp, err := request(ctx, webBase+"latest")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	tag, ok := strings.CutPrefix(resp.Request.URL.String(), webBase+"tag/")
	if _, isVersion := parts(tag); !ok || !isVersion || strings.ContainsAny(tag, "/?#%") {
		return "", errors.New("no release found on GitHub")
	}
	return tag, nil
}
