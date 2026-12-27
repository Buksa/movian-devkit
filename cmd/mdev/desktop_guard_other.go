//go:build !linux

package main

func servedByXvfb(string) bool { return false }
