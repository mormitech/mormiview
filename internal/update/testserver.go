//go:build updatetest

package update

import "os"

// A program built with the tag updatetest (scripts/test_update.py and the CI, never a release) takes its releases from a server
// on this computer, so that a whole update can be tried before the new version is published.
func init() {
	if s := os.Getenv("MORMIVIEW_UPDATE_SERVER"); s != "" {
		apiBase, dlBase, webBase = s+"/api", s+"/releases/download/", s+"/releases/"
	}
}
