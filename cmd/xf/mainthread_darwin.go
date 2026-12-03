package main

import "runtime"

// The Mac app's windows (xf app) must be driven from the process's main
// thread, which only the main goroutine starts on: keep it there.
func init() { runtime.LockOSThread() }
