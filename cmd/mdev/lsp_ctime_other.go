//go:build !unix

package main

import (
	"os"
	"time"
)

func lspCTime(os.FileInfo) time.Time { return time.Time{} }

func lspFileID(os.FileInfo) (dev, ino uint64) { return 0, 0 }
