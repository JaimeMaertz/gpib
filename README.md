# gpib

A minimal Go wrapper around National Instruments' **NI-488.2 driver** (`ni4882.dll`) for talking to GPIB instruments — **no cgo required**. It calls into the DLL directly via `syscall.LazyDLL`, so building and cross-compiling work exactly like any other pure-Go package (no C toolchain, no `CGO_ENABLED=1`).

Windows only, since `ni4882.dll` and the NI-488.2 driver themselves are Windows-only. The package won't build on other platforms (it's gated behind a `//go:build windows` tag).

## Requirements

- Windows
- [NI-488.2 driver](https://www.ni.com/en/support/downloads/drivers/download.ni-488-2.html) installed (provides `ni4882.dll`)
- A GPIB interface board configured as board index 0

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

- **`Open`** opens the instrument at the given primary GPIB address. Board index, secondary address, EOI-on-write, and EOS are fixed (board 0, no secondary address, EOI asserted, no EOS character); the timeout is 10 s. If NI-488.2 isn't installed, `Open` returns an error.
- **`OpenWithTimeout`** is `Open` with another timeout (`gpib.T1s` … `gpib.T1000s`, or `gpib.TNone`), for instruments whose replies can take longer than 10 s.
- **`Write`** appends a trailing newline and sends the command.
- **`Read`** reads one complete reply, however long, until the instrument marks its end with EOI, and returns it with surrounding whitespace trimmed. Replies over `MaxReply` (16 MiB) return `ErrReplyTooLong`.
- **`Clear`** sends a GPIB device clear. After a timeout or `ErrReplyTooLong`, part of a reply can still be waiting in the instrument; an IEEE 488.2 instrument would hand it out as the answer to your next query. `Clear` discards it.
- **`Close`** takes the device offline. Safe to call even if `Open` never succeeded.

All methods return `nil` on success. A failed driver call returns a `*gpib.StatusError` carrying the raw `ibsta` status word and the driver's `iberr` error code. Check `ibsta` against the `Status*` constants, and `iberr` against the NI-488.2 reference:

```go
var statusErr *gpib.StatusError
if errors.As(err, &statusErr) {
    fmt.Printf("ibsta = 0x%04x, iberr = %d, timed out: %v\n", statusErr.Ibsta, statusErr.Iberr, statusErr.Timedout())
}
```

## Known limitations

- **Single device open per `Device`, one goroutine at a time.** `Device` is not safe for concurrent use.
- **Fixed board/EOS settings.** Board index, secondary address, EOT and EOS are constants in `gpib.go`. Fine for a single-board setup; edit the constants if you need otherwise.
- **Fixed in v0.1.1:**
  - `Read` used to do a single 255-byte read. A longer reply came back cut short with no error, and its unread remainder became the answer to the next query.
  - A missing NI-488.2 driver made `Open` panic instead of returning an error.
  - Errors carried no `iberr`.
  - Opening an open `Device` leaked its handle.
- **Tested on hardware (2026-12-12)** with an HP 34401A, 6634A and 33120A:
  - The v0.1.1 `Read` returned every 34401A reply size from 1 to 4096 readings whole, including 4095 (65,520 bytes, which ends exactly on a read-chunk boundary).
  - After timeouts, `Clear` left the next query with its own answer.
  - Errors carried the driver's `iberr`.
  
  Earlier versions were used lightly with real instruments.

## License

MIT — see [LICENSE](LICENSE).
