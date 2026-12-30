//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
)

func openExplorer(dir string) error {
	return exec.Command("xdg-open", dir).Start()
}

func openExplorerFile(file string) error {
	return openExplorer(filepath.Dir(file))
}
