//go:build !windows

package main

import "os/exec"

func yyHideCmd(cmd *exec.Cmd) {}
