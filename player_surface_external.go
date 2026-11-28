//go:build !windows

package main

const supportsEmbeddedPlayer = false

func createPlayerSurface() (playerSurface, error) { return nil, nil }
