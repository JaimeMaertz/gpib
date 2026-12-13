//go:build !windows && !linux

package gpib

import (
	"fmt"
	"runtime"
)

// No GPIB driver is supported on this platform. The package still builds,
// so programs that also use other instruments build everywhere; Open
// returns this error.
func loadDriver() error {
	return fmt.Errorf("gpib: no supported GPIB driver on %s (NI-488.2 on Windows, linux-gpib on Linux)", runtime.GOOS)
}

// Never called: Open fails at loadDriver first.
func ibdev(board, pad, sad, timo, eot, eos int) int { return -1 }
func ibonl(ud, v int) uint32                        { return StatusErr }
func ibclr(ud int) uint32                           { return StatusErr }
func ibwrt(ud int, b []byte) uint32                 { return StatusErr }
func ibrd(ud int, b []byte) uint32                  { return StatusErr }
func threadIbcnt() uint32                           { return 0 }
func threadIberr() uint32                           { return 0 }
