//go:build !darwin

package main

import "github.com/ashish10alex/xf/internal/macapp"

// runBundle is never called off a Mac, where nothing starts xf as xf.app.
func runBundle() error { return macapp.ErrNotMac }
