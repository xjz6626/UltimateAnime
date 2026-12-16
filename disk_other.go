//go:build !windows

package main

func freeDiskBytes(string) int64 { return -1 }
