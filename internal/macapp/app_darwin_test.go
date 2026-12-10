//go:build darwin

package macapp

import (
	"fmt"
	"os"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

func TestDisableTextSubstitutions(t *testing.T) {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		t.Fatalf("load Foundation: %v", err)
	}
	pool := send(send(class("NSAutoreleasePool"), "alloc"), "init")
	defer send(pool, "drain")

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
	pool := send(send(class("NSAutoreleasePool"), "alloc"), "init")
	defer send(pool, "drain")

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
