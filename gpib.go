// Package gpib is a minimal wrapper around the GPIB driver library for
// talking to GPIB instruments: National Instruments' NI-488.2 driver
// (ni4882.dll) on Windows, and linux-gpib's libgpib (libgpib.so.0) on Linux.
//
// Both libraries offer the same "traditional" NI-488.2 API (ibdev, ibwrt,
// ibrd, ibclr, ibonl, ThreadIbcnt, ThreadIberr) with the same status bits
// and timeout codes, so this package behaves the same on both. The library
// is loaded when the first Device is opened, without cgo: syscall.LazyDLL
// on Windows, github.com/ebitengine/purego on Linux. Building and
// cross-compiling need no C toolchain, and a program builds on any
// platform; on one without a supported driver, Open returns an error.
//
// Call signatures, the T10s timeout value and the thread-specific status
// functions follow the NI-488.2 User Manual (370428N); linux-gpib's
// gpib/ib.h and gpib/gpib.h declare the same functions and values.
//
// A Device is not safe for concurrent use. Serialize calls to a given
// Device, or add your own locking around it.
package gpib

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
)

// Status bits from the ibsta word the driver returns from ibwrt, ibrd,
// ibclr and ibonl. See the NI-488.2 reference for the full bit layout;
// these are the ones this package acts on.
const (
	StatusErr  = 0x8000 // ERR: the call failed; Iberr says why
	StatusTimo = 0x4000 // TIMO: the call timed out
	StatusEnd  = 0x2000 // END: EOI or the configured EOS character was detected
	StatusCmpl = 0x0100 // CMPL: I/O completed
)

// Timeout is an NI-488.2 timeout code, as passed to ibdev. The values are
// those of ni4882.h and of linux-gpib's gpib_user.h (TNONE = 0 ... T1000s =
// 17); the NI-488.2 User Manual states only T10s = 13.
type Timeout int

const (
	TNone  Timeout = 0 // no timeout: wait forever
	T10us  Timeout = 1
	T30us  Timeout = 2
	T100us Timeout = 3
	T300us Timeout = 4
	T1ms   Timeout = 5
	T3ms   Timeout = 6
	T10ms  Timeout = 7
	T30ms  Timeout = 8
	T100ms Timeout = 9
	T300ms Timeout = 10
	T1s    Timeout = 11
	T3s    Timeout = 12
	T10s   Timeout = 13
	T30s   Timeout = 14
	T100s  Timeout = 15
	T300s  Timeout = 16
	T1000s Timeout = 17
)

// Fixed ibdev parameters used by Open for every device. board selects the
// GPIB interface (0 is the first/only board on most setups: on Linux,
// /dev/gpib0 as set up by gpib_config); sad, eot, and eos are the secondary
// address, EOI-on-write, and end-of-string settings (no EOS character, so
// reads end on EOI).
const (
	defaultBoard   = 0
	defaultSad     = 0
	defaultTimeout = T10s
	defaultEOT     = 1
	defaultEOS     = 0
)

// readChunk is how much one ibrd asks for; Read loops until the device
// signals the end of its reply. It is odd on purpose: replies made of
// fixed-width records (an HP 34401A reading is 16 bytes with its comma)
// then rarely end exactly on a chunk boundary, the one case where the read
// loop depends on the driver reporting END with a count that just filled.
const readChunk = 4095

// MaxReply is the longest reply Read accepts. An HP 34401A sending its
// maximum 50,000 readings needs 800 kB.
const MaxReply = 16 << 20

// ErrReplyTooLong is returned when a reply exceeds MaxReply. The rest of
// the reply is still in the device; call Clear before the next query.
var ErrReplyTooLong = errors.New("gpib: reply longer than MaxReply")

// Device represents one instrument opened through the GPIB driver. The
// zero value is not usable; call Open to obtain a ready Device.
type Device struct {
	address uint16
	name    string
	handle  int // the ibdev unit descriptor
	open    bool
}

// StatusError reports a failed driver call. Ibsta is the raw status word
// the driver returned; compare it against the Status* constants. Iberr is
// the driver's error code for the call (meaningful only because ERR is set);
// see the NI-488.2 or linux-gpib reference for its values.
type StatusError struct {
	Op    string
	Ibsta uint32
	Iberr uint32
}

func (e *StatusError) Error() string {
	s := fmt.Sprintf("gpib: %s failed: ibsta=0x%04x iberr=%s", e.Op, e.Ibsta, iberrString(e.Iberr))
	if e.Ibsta&StatusTimo != 0 {
		s += " (timeout)"
	}
	return s
}

// iberrNames are the driver error codes, from ni4882.h and linux-gpib's
// gpib_user.h: 0–16 and 20 are the same in both, 17 is linux-gpib's own,
// 21–28 NI's own.
var iberrNames = map[uint32]string{
	0: "EDVR system error", 1: "ECIC not controller-in-charge", 2: "ENOL no listeners",
	3: "EADR not addressed", 4: "EARG invalid argument", 5: "ESAC not system controller",
	6: "EABO I/O aborted", 7: "ENEB no such board", 8: "EDMA DMA error",
	10: "EOIP I/O in progress", 11: "ECAP not capable", 12: "EFSO file system error",
	14: "EBUS bus error", 15: "ESTB serial poll byte lost", 16: "ESRQ SRQ stuck",
	17: "ECNF configuration file error", 20: "ETAB table overflow",
	21: "ELCK locked", 22: "EARM notify rearm failed", 23: "EHDL invalid handle",
	26: "EWIP wait in progress", 27: "ERST reset", 28: "EPWR power lost",
}

// iberrString renders an iberr code with its name: "0 (EDVR system error)".
func iberrString(code uint32) string {
	if n, ok := iberrNames[code]; ok {
		return fmt.Sprintf("%d (%s)", code, n)
	}
	return fmt.Sprint(code)
}

// Timedout reports whether the failed call timed out.
func (e *StatusError) Timedout() bool { return e.Ibsta&StatusTimo != 0 }

// call runs one driver function (it returns ibsta) and reads ThreadIbcnt
// and ThreadIberr on the same OS thread. The status functions are per
// thread in both NI-488.2 and linux-gpib, and a goroutine can move between
// threads, so the three calls are pinned together.
func call(f func() uint32) (ibsta, ibcnt, iberr uint32) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ibsta = f()
	return ibsta, threadIbcnt(), threadIberr()
}

func statusError(op string, ibsta, iberr uint32) error {
	if ibsta&StatusErr != 0 {
		return &StatusError{Op: op, Ibsta: ibsta, Iberr: iberr}
	}
	return nil
}

// Open opens the instrument at the given GPIB primary address with a
// 10 s timeout. Board, secondary address, EOT and EOS are fixed at this
// package's defaults (see the default* constants).
func (d *Device) Open(name string, address uint16) error {
	return d.OpenWithTimeout(name, address, defaultTimeout)
}

// OpenWithTimeout is Open with a chosen I/O timeout, for instruments whose
// replies can take longer than 10 s (long multi-reading measurements).
//
// Unlike the I/O calls, ibdev does not return ibsta; the driver signals
// failure by returning a negative unit descriptor. ibdev does no bus
// traffic, so a wrong address shows up on the first Write or Read.
func (d *Device) OpenWithTimeout(name string, address uint16, timeout Timeout) error {
	if d.open {
		return fmt.Errorf("gpib: device %q is already open", d.name)
	}
	if timeout < TNone || timeout > T1000s {
		return fmt.Errorf("gpib: timeout code %d out of range", timeout)
	}
	if err := loadDriver(); err != nil {
		return err
	}
	var handle int
	var iberr uint32
	func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		handle = ibdev(defaultBoard, int(address), defaultSad, int(timeout), defaultEOT, defaultEOS)
		iberr = threadIberr()
	}()
	if handle < 0 {
		return fmt.Errorf("gpib: ibdev failed to open device %q at address %d (iberr=%s; is board %d configured?)", name, address, iberrString(iberr), defaultBoard)
	}

	d.name = name
	d.handle = handle
	d.address = address
	d.open = true
	return nil
}

// Close takes the device offline. Calling Close on a Device that was never
// successfully opened is a no-op.
func (d *Device) Close() error {
	if !d.open {
		return nil
	}
	ibsta, _, iberr := call(func() uint32 { return ibonl(d.handle, 0) })
	d.open = false
	return statusError("ibonl", ibsta, iberr)
}

// Clear sends the device a GPIB device clear (ibclr). An IEEE 488.2
// instrument abandons any reply it hasn't sent yet, so use Clear after a
// timeout or an ErrReplyTooLong before the next query; otherwise the old
// reply is read as the answer to the new one.
func (d *Device) Clear() error {
	if !d.open {
		return fmt.Errorf("gpib: device not open")
	}
	ibsta, _, iberr := call(func() uint32 { return ibclr(d.handle) })
	return statusError("ibclr", ibsta, iberr)
}

// Write sends command to the device, appending the trailing newline the
// instrument expects.
func (d *Device) Write(command string) error {
	if !d.open {
		return fmt.Errorf("gpib: device not open")
	}
	cmd := []byte(command + "\n")
	ibsta, _, iberr := call(func() uint32 { return ibwrt(d.handle, cmd) })
	return statusError("ibwrt", ibsta, iberr)
}

// Read reads one complete reply from the device and returns it with
// surrounding whitespace trimmed. It keeps reading until the device marks
// the end of the reply (END: EOI), however long the reply is, up to
// MaxReply. On a timeout or an over-long reply, part of the reply may
// still be in the device: call Clear before the next query.
func (d *Device) Read() (string, error) {
	if !d.open {
		return "", fmt.Errorf("gpib: device not open")
	}
	b, err := readAll(func(buf []byte) (uint32, uint32, uint32) {
		return call(func() uint32 { return ibrd(d.handle, buf) })
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// readAll calls ibrd until a chunk ends with END, appending what each call
// transferred (its count, not a scan for a NUL, so binary data survives).
// Per the NI-488.2 User Manual (p. 8-2), a read stops "when the GPIB EOI
// line is asserted or the specified count has been read", and END is
// reported when "the EOI line is asserted during a read". So an ibrd that
// stops on its count without END means "more to come". An instrument that
// never asserts EOI would make the next ibrd time out; with EOS off, so
// would v0.1.0's single read.
func readAll(ibrd func(buf []byte) (ibsta, ibcnt, iberr uint32)) ([]byte, error) {
	buf := make([]byte, readChunk)
	var out []byte
	for {
		ibsta, ibcnt, iberr := ibrd(buf)
		n := int(ibcnt)
		if n > len(buf) {
			n = len(buf)
		}
		out = append(out, buf[:n]...)
		if err := statusError("ibrd", ibsta, iberr); err != nil {
			return nil, err
		}
		if ibsta&StatusEnd != 0 {
			return out, nil
		}
		if n == 0 {
			// Neither END, ERR nor data: never seen from the driver, but
			// looping on it would spin forever.
			return nil, &StatusError{Op: "ibrd (no data, no END)", Ibsta: ibsta, Iberr: iberr}
		}
		if len(out) > MaxReply {
			return nil, ErrReplyTooLong
		}
	}
}
