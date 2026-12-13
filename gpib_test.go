package gpib

import (
	"errors"
	"strings"
	"testing"
)

// fakeDevice plays an instrument's reply through ibrd the way the NI-488.2
// User Manual describes (p. 8-2: a read stops on EOI or when the count has
// been read; END is reported when EOI is asserted): each call transfers up
// to its count; the call that delivers the last byte (sent with EOI) sets
// END; a call that stops on its count before the end sets only CMPL. That
// END is also set when the count fills exactly on the EOI byte: confirmed
// on hardware on 2026-12-12, when a 34401A's READ? of 4095 readings
// (65520 bytes, exactly 16 chunks) came back whole, as did 4094 and 4096.
type fakeDevice struct {
	reply []byte
	calls int
	// timeoutAfter > 0 makes the n-th call fail with ERR|TIMO.
	timeoutAfter int
}

func (f *fakeDevice) ibrd(buf []byte) (uint32, uint32, uint32) {
	f.calls++
	if f.timeoutAfter > 0 && f.calls >= f.timeoutAfter {
		return StatusErr | StatusTimo | StatusCmpl, 0, 6 // EABO
	}
	n := copy(buf, f.reply)
	f.reply = f.reply[n:]
	sta := uint32(StatusCmpl)
	if len(f.reply) == 0 {
		sta |= StatusEnd
	}
	return sta, uint32(n), 0
}

func readings(n int) string {
	r := make([]string, n)
	for i := range r {
		r[i] = "+1.23456789E-01"
	}
	return strings.Join(r, ",") + "\n"
}

// The bug v0.1.0 had: a reply longer than one ibrd came back cut short
// with no error. Every size around the chunk boundary must come back whole.
func TestReadAllWholeReply(t *testing.T) {
	for _, n := range []int{1, 15, 16, 17, 255, 256, 257, readChunk - 1, readChunk, readChunk + 1, 50000 * 16} {
		want := strings.Repeat("x", n-1) + "\n"
		f := &fakeDevice{reply: []byte(want)}
		got, err := readAll(f.ibrd)
		if err != nil || string(got) != want {
			t.Fatalf("reply of %d bytes: got %d bytes, err %v", n, len(got), err)
		}
	}
	// 512 readings from a 34401A (8192 bytes): the case the review found.
	want := readings(512)
	got, err := readAll((&fakeDevice{reply: []byte(want)}).ibrd)
	if err != nil || string(got) != want {
		t.Fatalf("512 readings: %d bytes, err %v", len(got), err)
	}
}

// Binary data with zero bytes must survive (v0.1.0 scanned for a NUL).
func TestReadAllKeepsZeroBytes(t *testing.T) {
	want := []byte{'#', '1', '4', 0, 1, 0, 2, '\n'}
	got, err := readAll((&fakeDevice{reply: append([]byte{}, want...)}).ibrd)
	if err != nil || string(got) != string(want) {
		t.Fatalf("got %v, err %v", got, err)
	}
}

func TestReadAllTimeoutIsError(t *testing.T) {
	f := &fakeDevice{reply: []byte(strings.Repeat("y", 3*readChunk)), timeoutAfter: 2}
	_, err := readAll(f.ibrd)
	var se *StatusError
	if !errors.As(err, &se) || !se.Timedout() || se.Iberr != 6 {
		t.Fatalf("got %v, want a timeout StatusError with iberr 6", err)
	}
}

// The error names the iberr code, so 0 doesn't read as "no error".
func TestStatusErrorNamesCode(t *testing.T) {
	for _, c := range []struct {
		e    StatusError
		want string
	}{
		{StatusError{Op: "ibrd", Ibsta: StatusErr | StatusTimo | StatusCmpl, Iberr: 6}, "iberr=6 (EABO I/O aborted) (timeout)"},
		{StatusError{Op: "ibwrt", Ibsta: StatusErr, Iberr: 0}, "iberr=0 (EDVR system error)"},
		{StatusError{Op: "ibwrt", Ibsta: StatusErr, Iberr: 99}, "iberr=99"},
	} {
		if got := c.e.Error(); !strings.HasSuffix(got, c.want) {
			t.Errorf("%q, want suffix %q", got, c.want)
		}
	}
}

func TestReadAllTooLong(t *testing.T) {
	f := &fakeDevice{reply: make([]byte, MaxReply+2*readChunk)}
	for i := range f.reply {
		f.reply[i] = 'z'
	}
	if _, err := readAll(f.ibrd); !errors.Is(err, ErrReplyTooLong) {
		t.Fatalf("got %v, want ErrReplyTooLong", err)
	}
}

func TestReadAllNoProgress(t *testing.T) {
	stuck := func(buf []byte) (uint32, uint32, uint32) { return StatusCmpl, 0, 0 }
	if _, err := readAll(stuck); err == nil {
		t.Fatal("a read with no data, no END and no ERR must not loop forever")
	}
}

func TestOpenTwiceRefused(t *testing.T) {
	d := Device{open: true, name: "x"}
	if err := d.Open("y", 3); err == nil {
		t.Fatal("Open on an open Device succeeded (leaks the first handle)")
	}
}
