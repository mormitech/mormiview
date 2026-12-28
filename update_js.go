//go:build js

package main

import "errors"

// The web version has nothing to install: the page is always the latest one the site serves.
func planFor(string) installTarget { return installTarget{} }

func installPackage(installTarget, string, string) error {
	return errors.New("the web version cannot install updates")
}

func startUpdated(string) error { return errors.New("not in the web version") }

func removeOldCopies() {}
