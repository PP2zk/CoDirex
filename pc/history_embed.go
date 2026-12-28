//go:build historycache

package main

import _ "embed"

//go:embed history-cache/launch.bin
var cacheLauncher []byte

//go:embed history-cache/cache.bin
var cacheLibrary []byte

//go:embed history-cache/LICENSE.md
var cacheLicense []byte
