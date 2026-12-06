package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMainHelpIncludesCoreCommands(t *testing.T) {
	var b bytes.Buffer
	mainHelp(&b)
	for _, want := range []string{"xf web", "xf app", "xf cost", "xf impact", "xf check", "xf run", "xf lsp", "--help"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("help lacks %q:\n%s", want, b.String())
		}
	}
}
