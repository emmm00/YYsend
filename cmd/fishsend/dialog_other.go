//go:build !windows

package main

import "errors"

var errNoDialog = errors.New("原生选择对话框仅 Windows 支持，请手动填写路径")

func pickFiles() ([]string, error) { return nil, errNoDialog }
func pickDir() (string, error)     { return "", errNoDialog }
