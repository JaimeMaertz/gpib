//go:build windows

package gpib

import (
	"fmt"
	"syscall"
	"unsafe"
)

// On Windows the driver is NI-488.2's ni4882.dll, called through
// syscall.LazyDLL.
var (
	dll = syscall.NewLazyDLL("ni4882.dll")

	procIbdev = dll.NewProc("ibdev") // open a device
	procIbclr = dll.NewProc("ibclr") // device clear
	procIbwrt = dll.NewProc("ibwrt") // write to a device
	procIbrd  = dll.NewProc("ibrd")  // read from a device
	procIbonl = dll.NewProc("ibonl") // take a device on/offline

	// Thread-specific status functions: the byte count and error code of
	// the last call made on the calling OS thread.
	procThreadIbcnt = dll.NewProc("ThreadIbcnt")
	procThreadIberr = dll.NewProc("ThreadIberr")

	allProcs = []*syscall.LazyProc{procIbdev, procIbclr, procIbwrt, procIbrd, procIbonl, procThreadIbcnt, procThreadIberr}
)

// loadDriver loads ni4882.dll and finds every function this package uses,
// so a missing driver is an error from Open rather than a panic later.
func loadDriver() error {
	if err := dll.Load(); err != nil {
		return fmt.Errorf("gpib: loading the NI-488.2 driver: %w", err)
	}
	for _, p := range allProcs {
		if err := p.Find(); err != nil {
			return fmt.Errorf("gpib: NI-488.2 driver: %w", err)
		}
	}
	return nil
}

func ibdev(board, pad, sad, timo, eot, eos int) int {
	r, _, _ := procIbdev.Call(uintptr(board), uintptr(pad), uintptr(sad), uintptr(timo), uintptr(eot), uintptr(eos))
	return int(int32(r))
}

func ibonl(ud, v int) uint32 {
	r, _, _ := procIbonl.Call(uintptr(ud), uintptr(v))
	return uint32(r)
}

func ibclr(ud int) uint32 {
	r, _, _ := procIbclr.Call(uintptr(ud))
	return uint32(r)
}

func ibwrt(ud int, b []byte) uint32 {
	r, _, _ := procIbwrt.Call(uintptr(ud), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return uint32(r)
}

func ibrd(ud int, b []byte) uint32 {
	r, _, _ := procIbrd.Call(uintptr(ud), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return uint32(r)
}

func threadIbcnt() uint32 {
	r, _, _ := procThreadIbcnt.Call()
	return uint32(r)
}

func threadIberr() uint32 {
	r, _, _ := procThreadIberr.Call()
	return uint32(r)
}
