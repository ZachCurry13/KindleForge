package main

import (
	"os"
	"testing"
)

// Tests never touch the live network: without this, a test that forgets to
// set a mirror file would fetch the real gingr package list.
func TestMain(m *testing.M) {
	defaultGingrListURL = ""
	os.Exit(m.Run())
}
