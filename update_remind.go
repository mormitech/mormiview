package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v2/pkg/menu"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// The weekly reminder of Check for updates (Help → Remind me to check weekly, off at first), as in mormiCommander. It does not go
// online by itself: once a week, when a window opens, it only asks whether to check now, and only Check now runs the check. The time
// it asked is kept before the question shows, so Not now (and the other windows) wait a week too.

const remindEvery = 7 * 24 * time.Hour

type updatePrefs struct {
	Remind bool  `json:"remind"` // the reminder is on
	Asked  int64 `json:"asked"`  // when it last asked (Unix seconds)
}

func updatePrefsPath() string {
	if dir := configDir(); dir != "" {
		return filepath.Join(dir, "update.json")
	}
	return ""
}

func loadUpdatePrefs() updatePrefs {
	var p updatePrefs
	if path := updatePrefsPath(); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	return p
}

func saveUpdatePrefs(p updatePrefs) {
	path := updatePrefsPath()
	if path == "" {
		return
	}
	b, _ := json.Marshal(p)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

// remindDue says whether the reminder should ask now.
func remindDue(p updatePrefs, now time.Time) bool {
	return p.Remind && now.Sub(time.Unix(p.Asked, 0)) >= remindEvery
}

// updateItems are the two update items of the Help menu.
func updateItems(app *App, help *menu.Menu) {
	help.AddText("Check for updates", nil, func(*menu.CallbackData) { app.checkForUpdates() }) // (update.go)
	help.AddCheckbox("Remind me to check weekly", loadUpdatePrefs().Remind, nil, func(cd *menu.CallbackData) {
		p := loadUpdatePrefs()
		p.Remind = cd.MenuItem.Checked
		if p.Remind && p.Asked == 0 {
			p.Asked = time.Now().Unix() // the first question comes a week after it is turned on, not at once
		}
		saveUpdatePrefs(p)
	})
}

// remindUpdates asks, when the reminder is due. Not in the web version, a demo run or a small window of the app's own.
func (a *App) remindUpdates() {
	if runtime.GOOS == "js" || demoDir != "" || a.mode != "" {
		return
	}
	p := loadUpdatePrefs()
	if !remindDue(p, time.Now()) {
		return
	}
	p.Asked = time.Now().Unix()
	saveUpdatePrefs(p)
	time.Sleep(2 * time.Second) // after the window and its picture are up
	if a.updateAsk(wruntime.QuestionDialog, "Check for updates",
		"mormiView does not go online by itself. Ask GitHub now whether there is a newer version?", "Check now", "Not now", "") == "Check now" {
		a.checkForUpdates()
	}
}
