//go:build windows && amd64 && bundled_mpv

package main

import _ "embed"

//go:embed player/runtime/mpv.exe.gz
var bundledMPV []byte
