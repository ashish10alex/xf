//go:build darwin

package macapp

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// autoreleasePool makes a pool for the objects a test makes and returns what
// drains it. A pool belongs to the thread that made it, and draining it on
// another crashes, so the test stays on this one until then.
func autoreleasePool() func() {
	runtime.LockOSThread()
	pool := send(send(class("NSAutoreleasePool"), "alloc"), "init")
	return func() {
		send(pool, "drain")
		runtime.UnlockOSThread()
	}
}

func TestDisableTextSubstitutions(t *testing.T) {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		t.Fatalf("load Foundation: %v", err)
	}
	defer autoreleasePool()()

	suite := fmt.Sprintf("dev.xf.macapp.test.%d", os.Getpid())
	suiteNS := nsString(suite)
	defaults := send(send(class("NSUserDefaults"), "alloc"), "initWithSuiteName:", suiteNS)
	if defaults == 0 {
		t.Fatal("initWithSuiteName returned nil")
	}
	defer func() {
		send(defaults, "removePersistentDomainForName:", suiteNS)
		send(defaults, "release")
	}()

	// Pre-seed true so the test confirms every key is explicitly set to false.
	for _, k := range textSubstitutionDefaults {
		send(defaults, "setBool:forKey:", true, nsString(k))
	}

	disableTextSubstitutionsOn(defaults)

	for _, k := range textSubstitutionDefaults {
		if got := objc.Send[bool](defaults, sel("boolForKey:"), nsString(k)); got {
			t.Errorf("%s = true, want false", k)
		}
	}
}

func TestDisableKeyBindingPrefixes(t *testing.T) {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		t.Fatalf("load Foundation: %v", err)
	}
	defer autoreleasePool()()

	suite := fmt.Sprintf("dev.xf.macapp.test.keys.%d", os.Getpid())
	suiteNS := nsString(suite)
	defaults := send(send(class("NSUserDefaults"), "alloc"), "initWithSuiteName:", suiteNS)
	if defaults == 0 {
		t.Fatal("initWithSuiteName returned nil")
	}
	defer func() {
		send(defaults, "removePersistentDomainForName:", suiteNS)
		send(defaults, "release")
	}()

	// Pre-seed non-empty values so the test confirms every key is explicitly set to "".
	for _, k := range keyBindingPrefixDefaults {
		send(defaults, "setObject:forKey:", nsString("^q"), nsString(k))
	}

	disableKeyBindingPrefixesOn(defaults)

	for _, k := range keyBindingPrefixDefaults {
		keyNS := nsString(k)
		if obj := send(defaults, "objectForKey:", keyNS); obj == 0 {
			t.Errorf("%s was not set, want explicit empty string", k)
			continue
		}
		if got := goString(send(defaults, "stringForKey:", keyNS)); got != "" {
			t.Errorf("%s = %q, want empty string", k, got)
		}
	}
}

func TestMenuHasFindSubmenu(t *testing.T) {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		t.Fatalf("load AppKit: %v", err)
	}
	defer autoreleasePool()()

	delegate := send(send(class("NSObject"), "alloc"), "init")
	defer send(delegate, "release")

	bar, _ := makeMenuBar(delegate)
	editItem := send(bar, "itemWithTitle:", nsString("Edit"))
	if editItem == 0 {
		t.Fatal("Edit menu missing")
	}
	editMenu := send(editItem, "submenu")
	findItem := send(editMenu, "itemWithTitle:", nsString("Find"))
	if findItem == 0 {
		t.Fatal("Edit → Find submenu missing")
	}
	findMenu := send(findItem, "submenu")
	want := []struct {
		title  string
		action string
		key    string
		mods   uint64
	}{
		{"Find…", "xfFind:", "f", keyCommand},
		{"Find Next", "xfFindNext:", "g", keyCommand},
		{"Find Previous", "xfFindPrev:", "g", keyCommand | keyShift},
		{"Use Selection for Find", "xfFindSelection:", "e", keyCommand},
	}
	for _, w := range want {
		mi := send(findMenu, "itemWithTitle:", nsString(w.title))
		if mi == 0 {
			t.Fatalf("Find menu item %q missing", w.title)
		}
		if got := objc.Send[objc.SEL](mi, sel("action")); got != sel(w.action) {
			t.Errorf("%q action = %v, want %s", w.title, got, w.action)
		}
		if got := send(mi, "target"); got != delegate {
			t.Errorf("%q target = %v, want delegate %v", w.title, got, delegate)
		}
		if got := goString(send(mi, "keyEquivalent")); got != w.key {
			t.Errorf("%q keyEquivalent = %q, want %q", w.title, got, w.key)
		}
		if got := objc.Send[uint64](mi, sel("keyEquivalentModifierMask")); got != w.mods {
			t.Errorf("%q modifiers = %#x, want %#x", w.title, got, w.mods)
		}
	}
}

func TestMatchFrame(t *testing.T) {
	vis := nsRect{Origin: nsPoint{X: 0, Y: 80}, Size: nsSize{W: 1600, H: 900}}
	for _, c := range []struct {
		name         string
		opener, want nsRect
	}{
		{"fills the screen", vis, vis},
		{
			"has room",
			nsRect{Origin: nsPoint{X: 100, Y: 200}, Size: nsSize{W: 800, H: 600}},
			nsRect{Origin: nsPoint{X: 122, Y: 178}, Size: nsSize{W: 800, H: 600}},
		},
		{
			"near the corner",
			nsRect{Origin: nsPoint{X: 795, Y: 90}, Size: nsSize{W: 800, H: 600}},
			nsRect{Origin: nsPoint{X: 800, Y: 80}, Size: nsSize{W: 800, H: 600}},
		},
		{
			"past the corner",
			nsRect{Origin: nsPoint{X: 1000, Y: 0}, Size: nsSize{W: 800, H: 600}},
			nsRect{Origin: nsPoint{X: 1000, Y: 0}, Size: nsSize{W: 800, H: 600}},
		},
	} {
		if got := matchFrame(c.opener, vis); got != c.want {
			t.Errorf("%s: matchFrame = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestFileMenuOpens(t *testing.T) {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		t.Fatalf("load AppKit: %v", err)
	}
	defer autoreleasePool()()
	delegate := send(send(class("NSObject"), "alloc"), "init")
	defer send(delegate, "release")

	bar, _ := makeMenuBar(delegate)
	file := send(send(bar, "itemWithTitle:", nsString("File")), "submenu")
	titles := func(menu objc.ID) (out []string) {
		for i := range objc.Send[int64](menu, sel("numberOfItems")) {
			out = append(out, goString(send(send(menu, "itemAtIndex:", i), "title")))
		}
		return out
	}
	if got, want := titles(file), []string{"New Window", "Open…", "Open Recent", "", "Close Window"}; !slices.Equal(got, want) {
		t.Fatalf("File menu = %q, want %q", got, want)
	}
	open := send(file, "itemAtIndex:", int64(1))
	if objc.Send[objc.SEL](open, sel("action")) != sel("xfOpen:") || goString(send(open, "keyEquivalent")) != "o" {
		t.Error("Open… is not ⌘O on xfOpen:")
	}

	recent := send(send(file, "itemAtIndex:", int64(2)), "submenu")
	if send(recent, "delegate") != delegate {
		t.Error("nothing fills Open Recent")
	}
	// Filled again, it lists only what is recent now.
	fillRecent(recent, nil, delegate)
	if got := titles(recent); !slices.Equal(got, []string{"No Recent Projects"}) {
		t.Errorf("empty Open Recent = %q", got)
	}
	fillRecent(recent, []Recent{{Title: "~/shop"}, {Title: "~/notes"}}, delegate)
	if got := titles(recent); !slices.Equal(got, []string{"~/shop", "~/notes"}) {
		t.Errorf("Open Recent = %q", got)
	}
	last := send(recent, "itemAtIndex:", int64(1))
	if objc.Send[int64](last, sel("tag")) != 1 || objc.Send[objc.SEL](last, sel("action")) != sel("xfOpenRecent:") || send(last, "target") != delegate {
		t.Error("a recent project's item doesn't open it")
	}
}
