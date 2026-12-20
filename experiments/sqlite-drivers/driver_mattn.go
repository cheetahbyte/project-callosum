//go:build mattn && sqlite_fts5 && cgo

package main

import _ "github.com/mattn/go-sqlite3"

const driver = "sqlite3"
