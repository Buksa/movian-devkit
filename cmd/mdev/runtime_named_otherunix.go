//go:build unix && !linux

package main

import "context"

func runtimeOwnedHTTPPort(context.Context, int) int { return 0 }
