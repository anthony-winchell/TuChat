package main

import (
	"fmt"
	"os"
	"testing"
)

// TestMain runs the whole package's tests in a temporary folder. The server
// writes config.json, config.json.tmp and logs/ to the current folder, so
// without this a test that saves (RegisterUser calls SaveConfig, for example)
// overwrites server/config.json. Tests that need a clean folder of their own
// can still call t.Chdir(t.TempDir()).
func TestMain(m *testing.M) {
	os.Exit(runInTempDir(m))
}

func runInTempDir(m *testing.M) int {
	dir, err := os.MkdirTemp("", "tuchat-server-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)

	if err := os.Chdir(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	return m.Run()
}
