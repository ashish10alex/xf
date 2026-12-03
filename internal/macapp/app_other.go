//go:build !darwin

package macapp

func run(Options) error { return ErrNotMac }
