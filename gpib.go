//go:build windows

// Package gpib is a minimal wrapper around National Instruments' NI-488.2
// driver (ni4882.dll) for talking to GPIB instruments.
//
// It calls into the DLL directly via syscall.LazyDLL, so it does not
// require cgo or a C toolchain — building and cross-compiling work like
// any other pure-Go package. It only builds on Windows, since ni4882.dll
// and the NI-488.2 driver are Windows-only.
//
// Call signatures, the T10s timeout value and the thread-specific status
// functions follow the NI-488.2 User Manual (370428N).
//
// A Device is not safe for concurrent use. Serialize calls to a given
// Device, or add your own locking around it.
package gpib

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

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
// those of ni4882.h (TNONE = 0 ... T1000s = 17); the NI-488.2 User Manual
// states only T10s = 13.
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
// GPIB interface card (0 is the first/only board on most setups); sad, eot,
// and eos are the secondary address, EOI-on-write, and end-of-string
// settings (no EOS character, so reads end on EOI).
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

// Device represents one instrument opened over GPIB via the NI-488.2
// driver. The zero value is not usable; call Open to obtain a ready Device.
type Device struct {
	address uint16
	name    string
	handle  uintptr
	open    bool
}

// StatusError reports a failed NI-488.2 call. Ibsta is the raw status word
// the driver returned; compare it against the Status* constants. Iberr is
// the driver's error code for the call (meaningful only because ERR is set);
// see the NI-488.2 reference for its values.
type StatusError struct {
	Op    string
	Ibsta uint32
	Iberr uint32
}

func (e *StatusError) Error() string {
	s := fmt.Sprintf("gpib: %s failed: ibsta=0x%04x iberr=%d", e.Op, e.Ibsta, e.Iberr)
	if e.Ibsta&StatusTimo != 0 {
		s += " (timeout)"
	}
	return s
}

// Timedout reports whether the failed call timed out.
func (e *StatusError) Timedout() bool { return e.Ibsta&StatusTimo != 0 }

// call runs one NI-488.2 function and reads ThreadIbcnt and ThreadIberr on
// the same OS thread. The status functions are per thread, and a goroutine
// can move between threads, so the three calls are pinned together.
func call(p *syscall.LazyProc, args ...uintptr) (ibsta, ibcnt, iberr uint32) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	r, _, _ := p.Call(args...)
	c, _, _ := procThreadIbcnt.Call()
	e, _, _ := procThreadIberr.Call()
	return uint32(r), uint32(c), uint32(e)
}

func statusError(op string, ibsta, iberr uint32) error {
	if ibsta&StatusErr != 0 {
		return &StatusError{Op: op, Ibsta: ibsta, Iberr: iberr}
	}
	return nil
}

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
	handle, _, _ := procIbdev.Call(
		uintptr(defaultBoard),
		uintptr(address),
		uintptr(defaultSad),
		uintptr(timeout),
		uintptr(defaultEOT),
		uintptr(defaultEOS),
	)

	if int32(handle) < 0 {
		return fmt.Errorf("gpib: ibdev failed to open device %q at address %d", name, address)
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
	ibsta, _, iberr := call(procIbonl, d.handle, 0)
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
	ibsta, _, iberr := call(procIbclr, d.handle)
	return statusError("ibclr", ibsta, iberr)
}

// Write sends command to the device, appending the trailing newline the
// instrument expects.
func (d *Device) Write(command string) error {
	if !d.open {
		return fmt.Errorf("gpib: device not open")
	}
	cmd := []byte(command + "\n")

	ibsta, _, iberr := call(procIbwrt,
		d.handle,
		uintptr(unsafe.Pointer(&cmd[0])),
		uintptr(len(cmd)),
	)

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
		return call(procIbrd, d.handle, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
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
