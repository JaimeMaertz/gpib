//go:build linux

package gpib

import (
	"os"
	"strings"
	"testing"
)

// No libgpib at all: an error naming the library, not a panic.
func TestLoadMissingLibrary(t *testing.T) {
	err := load([]string{"libgpib-does-not-exist.so.0"})
	if err == nil || !strings.Contains(err.Error(), "linux-gpib") {
		t.Fatalf("err = %v, want a linux-gpib load error", err)
	}
}

// A library that loads but isn't libgpib (glibc has none of the ib*
// functions): purego would panic binding a missing symbol, so the lookup
// must catch it first.
func TestLoadLibraryWithoutSymbols(t *testing.T) {
	err := load([]string{"libc.so.6"})
	if err == nil || !strings.Contains(err.Error(), "has no ibdev") {
		t.Fatalf("err = %v, want a missing-symbol error", err)
	}
}

// With libgpib installed but no GPIB board configured, Open must fail
// cleanly through ibdev's negative descriptor (the Linux counterpart of
// running against NI-488.2 with no instrument). Set GPIB_TEST_LIBDIR to a
// directory holding libgpib.so.0 to run it; it is skipped otherwise.
func TestOpenWithoutBoard(t *testing.T) {
	dir := os.Getenv("GPIB_TEST_LIBDIR")
	if dir == "" {
		t.Skip("GPIB_TEST_LIBDIR not set")
	}
	libNames = []string{dir + "/libgpib.so.0"} // before the first loadDriver
	var d Device
	err := d.Open("none", 10)
	if err == nil {
		d.Close()
		t.Fatal("Open succeeded with no GPIB board configured")
	}
	if !strings.Contains(err.Error(), "ibdev failed") {
		t.Fatalf("Open failed before reaching ibdev: %v", err)
	}
	t.Logf("Open with no board: %v", err)
}
