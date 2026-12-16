// Package example is a fixture module for the tests of arandu-goproxy.
package example

import "github.com/hyz-is/example-proxy-fixture/internal/util"

// Greeting returns the fixture's greeting.
func Greeting() string { return util.Upper("hello") }
