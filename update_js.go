//go:build js

package main

import "errors"

// The web version has nothing to install: the page is always the latest one the site serves.
func installStaged(installTarget, string, string) error {
	return errors.New("the web version cannot install updates")
}
