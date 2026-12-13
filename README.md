# gpib

A minimal Go wrapper around the GPIB driver library, for talking to GPIB instruments — **no cgo required**:

| Platform | Driver | Loaded through |
|---|---|---|
| Windows | National Instruments' **NI-488.2** (`ni4882.dll`) | `syscall.LazyDLL` |
| Linux | **linux-gpib**'s `libgpib` (`libgpib.so.0`) | [purego](https://github.com/ebitengine/purego) |

Both libraries offer the same NI-488.2 "traditional" API, with the same status bits and timeout codes, so the package works the same on both and picks the right one at build time. The library is loaded when the first device is opened, so building and cross-compiling work like any other pure-Go package (no C toolchain, no `CGO_ENABLED=1`), and a program that uses this package builds on any platform. On a platform with no supported driver, or with the driver not installed, `Open` returns an error.

> **Linux support needs more testing.** It has been tested against linux-gpib's library, but not yet with a GPIB board and instruments. Windows is tested on hardware. Reports from Linux users are welcome.

## Requirements

**Windows**
- [NI-488.2 driver](https://www.ni.com/en/support/downloads/drivers/download.ni-488-2.html) installed (provides `ni4882.dll`)
- A GPIB interface configured as board index 0

**Linux** (amd64 or arm64)
- The kernel's GPIB drivers (NI's USB adapters use `ni_usb`): in recent mainline kernels (moved from `drivers/staging/gpib` to `drivers/gpib` in late 2025, reportedly for 6.19), or built from [linux-gpib](https://linux-gpib.sourceforge.io/)'s kernel package on older kernels.
- linux-gpib's userspace library (`libgpib.so.0`): from your distribution where it's packaged (Debian has `linux-gpib-user` in trixie-backports), or built from linux-gpib's user package (`./configure && make && sudo make install`, then `sudo ldconfig`).
- The board configured as board 0 (`minor = 0` in `/etc/gpib.conf`) and initialised with `gpib_config`, as for any linux-gpib program. Your user needs access to `/dev/gpib0`.

32-bit ARM builds, but purego supports it only on a best-effort basis without cgo; it hasn't been tried.

## Install

```
go get github.com/JaimeMaertz/gpib
```

## Usage

```go
var dev gpib.Device

if err := dev.Open("scope", 22); err != nil {
    log.Fatal(err)
}
defer dev.Close()

if err := dev.Write("*IDN?"); err != nil {
    log.Fatal(err)
}

resp, err := dev.Read()
if err != nil {
    log.Fatal(err)
}

fmt.Println(resp)
```

See [`examples/basic`](examples/basic) for a complete program, including how to pull the raw `ibsta` status word out of a failed call.

## API

```go
type Device struct { /* ... */ }

func (d *Device) Open(name string, address uint16) error
func (d *Device) OpenWithTimeout(name string, address uint16, timeout Timeout) error
func (d *Device) Close() error
func (d *Device) Clear() error
func (d *Device) Write(command string) error
func (d *Device) Read() (string, error)
```

- **`Open`** opens the instrument at the given primary GPIB address. Board index, secondary address, EOI-on-write, and EOS are fixed (board 0, no secondary address, EOI asserted, no EOS character); the timeout is 10 s. If the driver isn't installed, `Open` returns an error.
- **`OpenWithTimeout`** is `Open` with another timeout (`gpib.T1s` … `gpib.T1000s`, or `gpib.TNone`), for instruments whose replies can take longer than 10 s.
- **`Write`** appends a trailing newline and sends the command.
- **`Read`** reads one complete reply, however long, until the instrument marks its end with EOI, and returns it with surrounding whitespace trimmed. Replies over `MaxReply` (16 MiB) return `ErrReplyTooLong`.
- **`Clear`** sends a GPIB device clear. After a timeout or `ErrReplyTooLong`, part of a reply can still be waiting in the instrument; an IEEE 488.2 instrument would hand it out as the answer to your next query. `Clear` discards it.
- **`Close`** takes the device offline. Safe to call even if `Open` never succeeded.

All methods return `nil` on success. A failed driver call returns a `*gpib.StatusError` carrying the raw `ibsta` status word and the driver's `iberr` error code. Check `ibsta` against the `Status*` constants, and `iberr` against the NI-488.2 or linux-gpib reference (the codes are the same):

```go
var statusErr *gpib.StatusError
if errors.As(err, &statusErr) {
    fmt.Printf("ibsta = 0x%04x, iberr = %d, timed out: %v\n", statusErr.Ibsta, statusErr.Iberr, statusErr.Timedout())
}
```

## Known limitations

- **Single device open per `Device`, one goroutine at a time.** `Device` is not safe for concurrent use.
- **Fixed board/EOS settings.** Board index, secondary address, EOT and EOS are constants in `gpib.go`. Fine for a single-board setup; edit the constants if you need otherwise.
- **Linux is new in v0.2.0** and hasn't met a GPIB board yet. Tested so far, with cgo off: against linux-gpib 4.3.7's `libgpib.so.0` it binds every function, and with no board configured `Open` fails cleanly through `ibdev`; a missing library or missing functions are errors, not panics; and the read-loop tests pass as on Windows.
- **Fixed in v0.1.1:**
  - `Read` used to do a single 255-byte read. A longer reply came back cut short with no error, and its unread remainder became the answer to the next query.
  - A missing NI-488.2 driver made `Open` panic instead of returning an error.
  - Errors carried no `iberr`.
  - Opening an open `Device` leaked its handle.
- **Tested on hardware (2026-12-12, Windows, NI-488.2)** with an HP 34401A, 6634A and 33120A:
  - The v0.1.1 `Read` returned every 34401A reply size from 1 to 4096 readings whole, including 4095 (65,520 bytes, which ends exactly on a read-chunk boundary).
  - After timeouts, `Clear` left the next query with its own answer.
  - Errors carried the driver's `iberr`.

  Earlier versions were used lightly with real instruments.

## Tests

`go test ./...` needs no hardware. The read loop is tested against a fake driver on every platform. On Linux, the loader's failure paths are tested too (no library; a library without the GPIB functions), and `TestOpenWithoutBoard` runs against a real `libgpib.so.0` with no board configured if `GPIB_TEST_LIBDIR` points at its directory.

## License

MIT — see [LICENSE](LICENSE).
