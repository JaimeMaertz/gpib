//go:build linux

package gpib

import (
	"fmt"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

// On Linux the driver is linux-gpib's userspace library, libgpib, on top of
// the kernel's GPIB drivers (in the mainline kernel under drivers/gpib, or
// built from linux-gpib's own kernel package). The board must be configured
// first (gpib.conf, then gpib_config), as for any linux-gpib program.
//
// The library is loaded with purego, without cgo. Its C signatures, from
// linux-gpib's gpib/ib.h:
//
//	int ibdev(int board_index, int pad, int sad, int timo, int send_eoi, int eosmode);
//	int ibonl(int ud, int onl);
//	int ibclr(int ud);
//	int ibwrt(int ud, const void *buf, long count);
//	int ibrd(int ud, void *buf, long count);
//	int ThreadIbcnt(void);
//	int ThreadIberr(void);
//
// C int is int32; C long is Go int (both are the platform's word size on
// Linux), which is how purego maps them.

// libNames are tried in order: the runtime library a distribution package
// or "make install" provides, then the development symlink.
var libNames = []string{"libgpib.so.0", "libgpib.so"}

var (
	cIbdev       func(board, pad, sad, timo, eot, eos int32) int32
	cIbonl       func(ud, onl int32) int32
	cIbclr       func(ud int32) int32
	cIbwrt       func(ud int32, buf []byte, count int) int32
	cIbrd        func(ud int32, buf []byte, count int) int32
	cThreadIbcnt func() int32
	cThreadIberr func() int32

	loadOnce sync.Once
	loadErr  error
)

// loadDriver loads libgpib once and finds every function this package
// uses. Each symbol is looked up before it is bound, because purego panics
// on a missing one; a missing library or symbol is an error from Open.
func loadDriver() error {
	loadOnce.Do(func() { loadErr = load(libNames) })
	return loadErr
}

func load(names []string) error {
	var h uintptr
	var errs []string
	for _, n := range names {
		var err error
		if h, err = purego.Dlopen(n, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			break
		}
		errs = append(errs, err.Error())
	}
	if h == 0 {
		return fmt.Errorf("gpib: loading linux-gpib (is libgpib installed?): %s", strings.Join(errs, "; "))
	}
	for _, s := range []struct {
		name string
		fn   any
	}{
		{"ibdev", &cIbdev},
		{"ibonl", &cIbonl},
		{"ibclr", &cIbclr},
		{"ibwrt", &cIbwrt},
		{"ibrd", &cIbrd},
		{"ThreadIbcnt", &cThreadIbcnt},
		{"ThreadIberr", &cThreadIberr},
	} {
		sym, err := purego.Dlsym(h, s.name)
		if err != nil {
			return fmt.Errorf("gpib: linux-gpib has no %s: %w", s.name, err)
		}
		purego.RegisterFunc(s.fn, sym)
	}
	return nil
}

func ibdev(board, pad, sad, timo, eot, eos int) int {
	return int(cIbdev(int32(board), int32(pad), int32(sad), int32(timo), int32(eot), int32(eos)))
}

func ibonl(ud, v int) uint32 { return uint32(cIbonl(int32(ud), int32(v))) }

func ibclr(ud int) uint32 { return uint32(cIbclr(int32(ud))) }

func ibwrt(ud int, b []byte) uint32 { return uint32(cIbwrt(int32(ud), b, len(b))) }

func ibrd(ud int, b []byte) uint32 { return uint32(cIbrd(int32(ud), b, len(b))) }

func threadIbcnt() uint32 { return uint32(cThreadIbcnt()) }

func threadIberr() uint32 { return uint32(cThreadIberr()) }
