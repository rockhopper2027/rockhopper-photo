//go:build e2e

package main

// Keep the automation socket out of regular builds, including release packages.
import _ "github.com/egoist/mygo/plugins/automation"
