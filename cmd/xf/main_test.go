package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMainHelpFitsOneScreen(t *testing.T) {
	var b bytes.Buffer
	mainHelp(&b)
	help := b.String()
	if n := strings.Count(help, "\n"); n > 30 {
		t.Errorf("%d lines, want 30 or fewer:\n%s", n, help)
	}
	first := help[strings.Index(help, "\n  xf "):]
	if !strings.HasPrefix(first, "\n  xf web ") {
		t.Errorf("the first command isn't xf web:\n%s", help)
	}
	for _, want := range []string{"xf doctor", "xf impact", "xf cost", "xf check", "xf help ", "xf help config", "--help"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q:\n%s", want, help)
		}
	}
}

func TestHelpListsEveryCommand(t *testing.T) {
	var b bytes.Buffer
	commandsHelp(&b)
	for _, c := range commandNames {
		if !strings.Contains(b.String(), "\n  xf "+c+" ") {
			t.Errorf("xf help lacks xf %s:\n%s", c, b.String())
		}
	}
}

func TestPrintHelp(t *testing.T) {
	for _, c := range []struct{ args, has, command, fails string }{
		{args: "", has: "start here:"},
		{args: "--help", has: "start here:"},
		{args: "-h", has: "start here:"},
		{args: "help", has: "xf skills [install]"},
		{args: "help --help", has: "xf skills [install]"},
		{args: "help config", has: "prodCompilerOptions"},
		{args: "help impact", has: "Dataplex"},
		{args: "help doctor", command: "doctor"},
		{args: "help nope", fails: "nope"},
	} {
		var b bytes.Buffer
		command, err := printHelp(&b, strings.Fields(c.args))
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("%q: %v", c.args, err)
			}
			continue
		}
		if err != nil || command != c.command || !strings.Contains(b.String(), c.has) {
			t.Errorf("%q: command %q, %v, want %q in:\n%s", c.args, command, err, c.has, b.String())
		}
	}
}
