package main

import "os"

func logicalDir(dir string) string {
	pwd := os.Getenv("PWD")
	if pwd == "" || dir == "" {
		return dir
	}
	a, err := os.Stat(pwd) //nolint:gosec // The path is the working directory that the user started in.
	if err != nil {
		return dir
	}
	if b, err := os.Stat(dir); err == nil && os.SameFile(a, b) {
		return pwd
	}
	return dir
}
