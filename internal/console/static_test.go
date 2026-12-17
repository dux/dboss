package console

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"dboss/internal/config"
)

// Every nav route must resolve to a tpl-<name>.fez in db-shell.fez, or its section never renders.
// The #help tab silently lost its case once, so guard the pairing from here.
func TestEveryConsoleRouteHasTemplate(t *testing.T) {
	data, err := assets.ReadFile("static/fez/db-shell.fez")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`\{\s*name:\s*'([a-z0-9-]+)'`).FindAllStringSubmatch(string(data), -1)
	if len(routes) == 0 {
		t.Fatal("no routes found in db-shell.fez")
	}
	for _, route := range routes {
		path := "static/fez/tpl-" + route[1] + ".fez"
		if _, err := assets.ReadFile(path); err != nil {
			t.Errorf("route %q has no %s", route[1], path)
		}
	}
}

// The Sys page links to the global blocked-requests page (#/blocked), which db-shell fetches as
// tpl-blocked.fez on demand. A rename on either side would break the link silently.
func TestBlockedPageIsLinked(t *testing.T) {
	sys, err := assets.ReadFile("static/fez/tpl-sys.fez")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sys), `href="#/blocked"`) {
		t.Error("tpl-sys.fez must link to #/blocked")
	}
	if _, err := assets.ReadFile("static/fez/tpl-blocked.fez"); err != nil {
		t.Fatalf("tpl-blocked.fez is not embedded: %v", err)
	}
}

// The Exceptions tab opens a fingerprint on its own page (#/exception). db-shell fetches
// tpl-exception.fez on demand, so a rename on either side would break the link silently.
func TestExceptionPageIsLinked(t *testing.T) {
	list, err := assets.ReadFile("static/fez/db-app-exceptions.fez")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(list), "#/exception?") {
		t.Error("db-app-exceptions.fez must link to #/exception")
	}
	if _, err := assets.ReadFile("static/fez/tpl-exception.fez"); err != nil {
		t.Fatalf("tpl-exception.fez is not embedded: %v", err)
	}
}

// The Logs tab's Interactive button opens a log file in the full-page interactive viewer
// (#/logviewer), fetched on demand as tpl-logviewer.fez. A rename on either side breaks the link.
func TestLogViewerPageIsLinked(t *testing.T) {
	view, err := assets.ReadFile("static/fez/db-log-view.fez")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(view), "#/logviewer?") {
		t.Error("db-log-view.fez must link to #/logviewer")
	}
	if _, err := assets.ReadFile("static/fez/tpl-logviewer.fez"); err != nil {
		t.Fatalf("tpl-logviewer.fez is not embedded: %v", err)
	}
	shell, err := assets.ReadFile("static/fez/db-shell.fez")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shell), "logviewer: 'overview'") {
		t.Error("db-shell.fez must map logviewer to a parent nav route")
	}
}

// The app page (#/app, reached from the app cards, not the nav) renders one shared component per
// tab. They are preloaded from index.html, so a tab whose component is not loaded there renders
// as an unknown tag.
func TestAppPageTabsAreLoaded(t *testing.T) {
	page, err := assets.ReadFile("static/fez/tpl-app.fez")
	if err != nil {
		t.Fatal(err)
	}
	index, err := assets.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"db-app-card", "ui-tabs", "db-log-view", "db-app-traffic", "db-app-exceptions", "db-app-events", "db-audit-list"} {
		if !strings.Contains(string(page), "<"+name+" ") {
			t.Errorf("tpl-app.fez does not render %s", name)
		}
		if !strings.Contains(string(index), `fez="/assets/fez/`+name+`.fez"`) {
			t.Errorf("index.html does not load %s.fez", name)
		}
	}
}

// db-config-form is preloaded in index.html while tpl-config is fetched per route, so the form
// is always compiled before the page that uses it.
func TestConfigFormComponentIsLoaded(t *testing.T) {
	index, err := assets.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `fez="/assets/fez/db-config-form.fez"`) {
		t.Error("index.html must load db-config-form.fez")
	}
	if _, err := assets.ReadFile("static/fez/tpl-config.fez"); err != nil {
		t.Fatalf("tpl-config.fez is not embedded: %v", err)
	}
}

// ui-btn is a shared widget, so it loads from index.html rather than per route. Every action
// button on the Overview cards is one, and they all vanish if the tag is never registered.
func TestButtonComponentIsLoaded(t *testing.T) {
	index, err := assets.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `fez="/assets/fez/ui-btn.fez"`) {
		t.Error("index.html must load ui-btn.fez")
	}
	if _, err := assets.ReadFile("static/fez/ui-btn.fez"); err != nil {
		t.Fatalf("ui-btn.fez is not embedded: %v", err)
	}
}

func TestUpdateDialogIsLoaded(t *testing.T) {
	index, err := assets.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `fez="/assets/fez/db-update-dialog.fez"`) {
		t.Error("index.html must load the Update confirmation dialog")
	}
	if _, err := assets.ReadFile("static/fez/db-update-dialog.fez"); err != nil {
		t.Fatalf("Update dialog is not embedded: %v", err)
	}
}

// The console renders one size, count and age through the shared Human global, so a component
// that grows its own copy would drift from the CLI and the other pages. Guard the lib and the
// names it owns.
func TestFormatLibIsShared(t *testing.T) {
	index, err := assets.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `src="/assets/format.js"`) {
		t.Error("index.html must load format.js")
	}
	lib, err := assets.ReadFile("static/format.js")
	if err != nil {
		t.Fatalf("format.js is not embedded: %v", err)
	}
	for _, name := range []string{"bytes", "number", "duration", "ago", "stamp", "time", "percent", "hasTime", "country"} {
		if !strings.Contains(string(lib), name+"(") {
			t.Errorf("format.js is missing Human.%s", name)
		}
	}
	files, err := fs.Glob(assets, "static/fez/*.fez")
	if err != nil {
		t.Fatal(err)
	}
	owned := regexp.MustCompile(`(?m)^\s+(bytes|number|duration|ago|stamp|percent|hasTime|activity)\([^)]*\)\s*\{`)
	for _, path := range files {
		data, err := assets.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if match := owned.FindString(string(data)); match != "" {
			t.Errorf("%s defines %q; call Human.* instead", path, strings.TrimSpace(match))
		}
	}
}

// The vendored fez build must be 0.10.0 or newer. Older builds observe every attribute write on
// a component root and feed it back into props, which re-enters any component that writes its own
// root - ui-btn does - and they have no Fez(node).setAttribute, the channel the app cards use to
// show an action as pending. Re-vendoring an older bundle froze the cards until a page reload.
// The hash routes call Fez.url.hpath / Fez.url.hqs; builds older than the Fez.url builder lack
// them.
func TestVendoredFezIsCurrent(t *testing.T) {
	bundle, err := assets.ReadFile("static/fez.min.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bundle), "onPropsChange") {
		t.Error("fez.min.js still carries onPropsChange: vendor 0.10.0 or newer")
	}
	for _, name := range []string{"_hpath", "_hqs"} {
		if !strings.Contains(string(bundle), name) {
			t.Errorf("fez.min.js has no Fez.url %s: the console's hash routes need it", name)
		}
	}
}

// ui-tabs is a shared widget too: the PostgreSQL database page switches between Backup and SQL
// with it, and an unregistered tag would leave the page stuck on whatever tab it loaded with.
func TestTabsComponentIsLoaded(t *testing.T) {
	index, err := assets.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `fez="/assets/fez/ui-tabs.fez"`) {
		t.Error("index.html must load ui-tabs.fez")
	}
	if _, err := assets.ReadFile("static/fez/ui-tabs.fez"); err != nil {
		t.Fatalf("ui-tabs.fez is not embedded: %v", err)
	}
}

// Help feature pages list their config keys by path and render them from the registry,
// so a renamed or removed key must fail here instead of silently vanishing from the page.
func TestHelpKeyPathsExist(t *testing.T) {
	data, err := assets.ReadFile("static/fez/tpl-help.fez")
	if err != nil {
		t.Fatal(err)
	}
	lists := regexp.MustCompile(`<db-config-keys paths="([^"]+)"`).FindAllStringSubmatch(string(data), -1)
	if len(lists) == 0 {
		t.Fatal("no feature key lists found in tpl-help.fez")
	}
	known := config.KeyPaths()
	for _, list := range lists {
		for _, path := range strings.Split(list[1], ",") {
			if !slices.Contains(known, path) {
				t.Errorf("tpl-help.fez lists unknown config key %q", path)
			}
		}
	}
}

// Every Help nav topic must have a matching {#if state.topic === '<id>'} section, or selecting it
// renders nothing. The #help tab silently lost its case once, so guard the pairing from here.
func TestHelpTopicsHaveSections(t *testing.T) {
	data, err := assets.ReadFile("static/fez/tpl-help.fez")
	if err != nil {
		t.Fatal(err)
	}
	topics := regexp.MustCompile(`\{ id: '([a-z0-9_-]+)'`).FindAllStringSubmatch(string(data), -1)
	if len(topics) == 0 {
		t.Fatal("no help topics found in tpl-help.fez")
	}
	for _, topic := range topics {
		if !strings.Contains(string(data), "state.topic === '"+topic[1]+"'") {
			t.Errorf("help topic %q has no section", topic[1])
		}
	}
}
