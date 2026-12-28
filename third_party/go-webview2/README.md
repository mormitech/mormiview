# go-webview2, with one change

A copy of github.com/wailsapp/go-webview2 v1.0.22 (MIT, see LICENSE): the packages that Wails uses on Windows, without the tests and
without the loader DLLs (only the build tag `native_webview2loader` needs those). `go.mod` of mormiView points to it with `replace`.

The change: `Chromium.Focus` in `pkg/edge/chromium.go` does not end the program when the web view cannot take the focus at that moment.
The original does (v1.0.23 too), which closed about one mormiView window in three when many were opened quickly.
`scripts/test_windows_start.ps1` tests it.

When Wails moves to another version of go-webview2: copy that version here again and make the same change if it still needs it, or remove
this folder and the `replace`.
