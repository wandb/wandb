package uv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/cancelreader"
	"github.com/rivo/uniseg"
)

// ErrReaderNotStarted is returned when the reader has not been started yet.
var ErrReaderNotStarted = fmt.Errorf("reader not started")

// DefaultEscTimeout is the default timeout at which the [TerminalReader] will
// process ESC sequences. It is set to 50 milliseconds.
const DefaultEscTimeout = 50 * time.Millisecond

// TerminalReader represents an input event loop that reads input events from
// a reader and parses them into human-readable events. It supports
// reading escape sequences, mouse events, and bracketed paste mode.
type TerminalReader struct {
	EventDecoder

	// MouseMode determines whether mouse events are enabled or not. This is a
	// platform-specific feature and is only available on Windows. When this is
	// true, the reader will be initialized to read mouse events using the
	// Windows Console API.
	MouseMode *MouseMode

	// EscTimeout is the escape character timeout duration. Most escape
	// sequences start with an escape character [ansi.ESC] and are followed by
	// one or more characters. If the next character is not received within
	// this timeout, the reader will assume that the escape sequence is
	// complete and will process the received characters as a complete escape
	// sequence. A sequence that can no longer be a key press, such as a
	// partial terminal reply, is given up to a second more.
	//
	// By default, this is set to [DefaultEscTimeout] (50 milliseconds).
	EscTimeout time.Duration

	r     io.Reader
	table map[string]Key // table is a lookup table for key sequences.

	term string // term is the terminal name $TERM.

	// paste is the bracketed paste mode buffer.
	// When nil, bracketed paste mode is disabled.
	paste []byte

	lookup bool // lookup indicates whether to use the lookup table for key sequences.

	// vtInput indicates whether we're using Windows Console API VT input mode.
	//nolint:unused,nolintlint
	vtInput bool

	eventScanner *eventScanner

	// We use these buffers to decode UTF-16 sequences and graphemes from the
	// Windows Console API and Win32-Input-Mode events.
	utf16Half   [2]bool    // 0 key up, 1 key down
	utf16Buf    [2][2]rune // 0 key up, 1 key down
	graphemeBuf [2][]rune  // 0 key up, 1 key down
	//nolint:unused,nolintlint
	lastMouseBtns uint32 // the last mouse button state for the previous event
	//nolint:unused,nolintlint
	lastWinsizeX, lastWinsizeY int16 // the last window size for the previous event to prevent multiple size events from firing

	logger Logger // The logger to use for debugging.
}

// NewTerminalReader returns a new input event reader. The reader streams input
// events from the terminal and parses escape sequences into human-readable
// events. It supports reading Terminfo databases.
//
// Use [TerminalReader.UseTerminfo] to use Terminfo defined key sequences.
// Use [TerminalReader.Legacy] to control legacy key encoding behavior.
//
// Example:
//
//	```go
//	var cr cancelreader.CancelReader
//	var evc chan Event
//	sc := NewTerminalReader(cr, os.Getenv("TERM"))
//	go sc.StreamEvents(ctx, evc)
//	```
func NewTerminalReader(r io.Reader, termType string) *TerminalReader {
	d := &TerminalReader{
		EscTimeout: DefaultEscTimeout,
		r:          r,
		term:       termType,
		lookup:     true, // Use lookup table by default.
	}
	d.r = r
	if d.table == nil {
		d.table = buildKeysTable(d.Legacy, d.term, d.UseTerminfo)
	}
	evs := newEventScanner()
	evs.EventDecoder = d.EventDecoder
	evs.table = d.table
	evs.lookup = d.lookup
	evs.setLogger(d.logger)
	d.eventScanner = evs
	return d
}

// readBufSize is the size of the read buffer used to read input events at a time.
const readBufSize = 4096

func sendInputBatch(ctx context.Context, readc chan<- []byte, data []byte) bool {
	select {
	case <-ctx.Done():
		return false
	case readc <- bytes.Clone(data):
		return true
	}
}

// sendBytes reads data from the reader and sends it to the provided channel.
// It stops when an error occurs or when the context is closed.
func (d *TerminalReader) sendBytes(ctx context.Context, readc chan []byte) error {
	for {
		var readBuf [readBufSize]byte
		n, err := d.r.Read(readBuf[:])
		if err != nil {
			return err //nolint:wrapcheck
		}

		select {
		case <-ctx.Done():
			return nil
		case readc <- readBuf[:n]:
		}
	}
}

// StreamEvents sends events to the provided channel. It stops when the context
// is closed or when an error occurs.
func (d *TerminalReader) StreamEvents(ctx context.Context, eventc chan<- Event) error {
	var buf bytes.Buffer
	errc := make(chan error, 1)
	readc := make(chan []byte)
	timeout := time.NewTimer(d.EscTimeout)
	defer timeout.Stop()
	ttimeout := time.Now().Add(d.EscTimeout)

	var wg sync.WaitGroup
	wg.Add(1)

	go func() {
		defer wg.Done()
		if err := d.streamData(ctx, readc); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, cancelreader.ErrCanceled) {
				errc <- nil
				return
			}
			errc <- err
			return
		}
	}()

	// flush sends all that is left. It takes more than one scan when the scan
	// stops at a partial reply.
	flush := func() {
		for buf.Len() > 0 {
			n := d.sendEvents(ctx, eventc, buf.Bytes(), true)
			if n <= 0 {
				return
			}
			buf.Next(n)
		}
	}

	handleInput := func(read []byte) {
		d.logf("input: %q", read)
		if d.eventScanner.interruptsReply(buf.Bytes(), read) {
			flush()
			buf.Reset()
		}
		buf.Write(read)
		ttimeout = time.Now().Add(d.EscTimeout)
		n := d.sendEvents(ctx, eventc, buf.Bytes(), false)
		if !timeout.Stop() {
			// drain the channel if it was already running
			select {
			case <-timeout.C:
			default:
			}
		}

		if n > 0 {
			d.logf("processed %d bytes from buffer", n)
			buf.Next(n)
		}

		if buf.Len() > 0 {
			d.logf("resetting timeout for remaining buffer after parse")
			timeout.Reset(d.EscTimeout)
		}
	}

	for {
		select {
		case <-ctx.Done():
			flush()
			wg.Wait()
			return nil
		case err := <-errc:
			flush()
			wg.Wait()
			return err // return the first error encountered
		case <-timeout.C:
			d.logf("timeout reached")

			// The rest of the sequence can be waiting already when the loop
			// is late to see the timeout.
			select {
			case read := <-readc:
				handleInput(read)
				continue
			default:
			}

			// Timeout reached process the buffer including any incomplete sequences.
			var n int // n is the number of bytes processed
			timedout := time.Now().After(ttimeout)
			if buf.Len() > 0 && timedout && !d.eventScanner.waitsForReply(buf.Bytes()) {
				d.logf("timeout expired, processing buffer")
				n = d.sendEvents(ctx, eventc, buf.Bytes(), true)
				if n == 0 {
					// Wait for more input before retrying an incomplete UTF-8 rune.
					continue
				}
			}

			if n > 0 {
				buf.Next(n)
			}

			// Nothing times out in an open paste, it needs more input.
			if buf.Len() > 0 && d.eventScanner.paste == nil {
				if !timeout.Stop() {
					// drain the channel if it was already running
					select {
					case <-timeout.C:
					default:
					}
				}

				d.logf("resetting timeout for remaining buffer")
				timeout.Reset(d.EscTimeout)
			}

		case read := <-readc:
			handleInput(read)
		}
	}
}

// waitsForReply reports whether buf is a partial reply whose rest can still
// come, so the escape timeout should not flush it. New input does not extend
// the wait.
func (d *eventScanner) waitsForReply(buf []byte) bool {
	if !isPartialReply(buf) {
		return false
	}
	if d.partialSince.IsZero() {
		d.partialSince = time.Now()
	}
	return time.Since(d.partialSince) < partialReplyTimeout
}

// interruptsReply reports whether read is a key press that ends the wait for
// the rest of the partial reply in buf. Replies have no control characters
// other than those that end or cancel them.
func (d *eventScanner) interruptsReply(buf, read []byte) bool {
	if len(read) == 0 || d.paste != nil || d.partialSince.IsZero() ||
		!isPartialReply(buf) || buf[len(buf)-1] == ansi.ESC {
		return false
	}
	switch c := read[0]; c {
	case ansi.BEL, ansi.CAN, ansi.SUB:
		return false
	case ansi.ESC:
		// This can also be the first half of an ST.
		return len(read) > 1 && read[1] != '\\'
	default:
		return c < ansi.SP || c == ansi.DEL
	}
}

// isPartialReply reports whether b is a sequence that is missing its end and
// is already too long to be a key press, such as a terminal reply or a mouse
// event. There is no ambiguity for the escape timeout to resolve, and
// flushing it would turn the rest into typed keys. The shorter ESC [, ESC ],
// ESC P and ESC _ are keys with alt held.
func isPartialReply(b []byte) bool {
	if len(b) < 3 || b[0] != ansi.ESC {
		return false
	}

	// These have to match what ends each sequence in [EventDecoder].
	ends := []byte{ansi.ESC, ansi.ST, ansi.CAN, ansi.SUB}
	c, data := b[2], b[3:]
	switch b[1] {
	case '[':
		return c >= '0' && c <= '?' && c != ':' && c != ';' &&
			len(trimCSIParams(data)) == 0
	case ']':
		if c < '0' || c > '9' {
			return false
		}
		ends = append(ends, ansi.BEL)
	case 'P':
		// ESC P and a space are more likely an alt+P key and a typed space.
		if c <= ' ' || c > '?' {
			return false
		}
		data = trimCSIParams(data)
		if len(data) > 0 && (data[0] < '@' || data[0] > '~') {
			return false
		}
		ends = ends[:2]
	case '_':
		if c != 'G' {
			return false
		}
	default:
		return false
	}

	// An ESC at the very end can be the first half of an ST.
	i := slices.IndexFunc(data, func(c byte) bool { return slices.Contains(ends, c) })
	return i < 0 || i == len(data)-1 && data[i] == ansi.ESC
}

// trimCSIParams returns b without its leading parameter and intermediate
// bytes.
func trimCSIParams(b []byte) []byte {
	for len(b) > 0 && b[0] >= 0x20 && b[0] <= 0x3F {
		b = b[1:]
	}
	return b
}

// SetLogger sets the logger to use for debugging. If nil, no logging will be
// performed.
func (d *TerminalReader) SetLogger(logger Logger) {
	d.logger = logger
}

func (d *TerminalReader) sendEvents(ctx context.Context, eventc chan<- Event, buf []byte, expired bool) int {
	n, events := d.eventScanner.scanEvents(buf, expired)
	for _, event := range events {
		select {
		case eventc <- event:
		case <-ctx.Done():
			return n
		}
	}
	return n
}

// eventScanner scans the buffer for events and sends them to the event channel.
type eventScanner struct {
	EventDecoder

	utf16Half   [2]bool    // 0 key up, 1 key down
	utf16Buf    [2][2]rune // 0 key up, 1 key down
	graphemeBuf [2][]rune  // 0 key up, 1 key down
	paste       []byte     // the raw text of the open paste, or nil
	paste8bit   bool       // the open paste started with an 8-bit marker
	table       map[string]Key
	lookup      bool
	logger      Logger

	// partialSince is when the scanner started to wait for the rest of a
	// partial reply, see [isPartialReply].
	partialSince time.Time
}

// partialReplyTimeout is how long the scanner waits for the rest of a reply. A
// reply that never completes would take in what is typed after it.
const partialReplyTimeout = time.Second

// newEventScanner creates a new event scanner.
func newEventScanner() *eventScanner {
	return &eventScanner{}
}

// setLogger sets the logger to use for debugging. If nil, no logging will be
// performed.
func (d *eventScanner) setLogger(logger Logger) {
	d.logger = logger
}

func (d *eventScanner) logf(format string, v ...interface{}) {
	logf(d.logger, format, v...)
}

func (d *eventScanner) scanEvents(buf []byte, expired bool) (total int, events []Event) {
	if len(buf) == 0 {
		return 0, nil
	}

	partial := isPartialReply(buf)
	if partial && !d.partialSince.IsZero() && time.Since(d.partialSince) >= partialReplyTimeout {
		// Every read restarts the escape timer, so steady typing would keep
		// the timer from ending the wait.
		expired = true
	}
	if expired || !partial {
		d.partialSince = time.Time{}
	}

	tail := partialRecordLen(buf)

	var dn int
	d.logf("processing buf %d %q", len(buf), buf)
	dn, buf = d.deserializeWin32Input(buf)
	total += dn

	// Lookup table first
	if d.paste == nil && d.lookup && len(buf) > 2 && buf[0] == ansi.ESC {
		if k, ok := d.table[string(buf)]; ok {
			return len(buf), []Event{KeyPressEvent(k)}
		}
	}

	// total is the total number of bytes processed
	for len(buf) > 0 {
		if d.paste != nil {
			n, ended := d.scanPaste(buf[:len(buf)-tail])
			buf = buf[n:]
			total += n
			if !ended {
				return total, events
			}
			events = append(events, PasteEvent{d.decodePaste()}, PasteEndEvent{})
			d.paste = nil // reset the paste buffer
			continue
		}

		if expired && total > 0 && isPartialReply(buf) {
			// What came before it has timed out, but this can still be
			// completed.
			return total, events
		}

		esc := buf[0] == ansi.ESC
		n, event := d.Decode(buf)

		if !expired && n == len(buf) && n > 2 && buf[n-1] == ansi.ESC {
			if _, ok := event.(KeyPressEvent); !ok {
				// The input ends between the ESC and the backslash of an ST.
				return total, events
			}
		}

		var isUnknown bool
		switch event.(type) {
		case ignoredEvent:
			// ignore this event
			event = nil
		case incompleteEvent:
			// Wait for the rest of the sequence, unless the escape timeout
			// has passed without it, when it counts as cancelled.
			if !expired {
				return total, events
			}
			event = nil
		case UnknownEvent:
			isUnknown = true
			// Try to look up the event in the table.
			if !expired {
				return total, events
			}

			if k, ok := d.table[string(buf[:n])]; ok {
				events = append(events, KeyPressEvent(k))
				return total + n, events
			}

			events = append(events, event)
		case PasteStartEvent:
			d.paste = []byte{} // reset the paste buffer
			d.paste8bit = buf[0] == ansi.CSI
		case PasteEndEvent:
			// There is no paste to end.
			events = append(events, PasteEvent{})
		}

		if !isUnknown && event != nil {
			if esc && n <= 2 && !expired {
				// Wait for more input
				return total, events
			}

			if m, ok := event.(MultiEvent); ok {
				// If the event is a MultiEvent, append all events to the queue.
				events = append(events, m...)
			} else {
				// Otherwise, just append the event to the queue.
				events = append(events, event)
			}
		}

		buf = buf[n:]
		total += n
	}

	return total, events
}

// scanPaste adds buf to the open paste, up to the end marker. It returns the
// number of bytes it used and whether the paste has ended. The text is not
// decoded yet, as a sequence that it leaves open would take in the marker.
func (d *eventScanner) scanPaste(buf []byte) (int, bool) {
	old := len(d.paste)
	d.paste = append(d.paste, buf...)

	// The marker can have started in an earlier read.
	from := max(0, old-len(ansi.BracketedPasteEnd)+1)
	end, size := bytes.Index(d.paste[from:], []byte(ansi.BracketedPasteEnd)), len(ansi.BracketedPasteEnd)
	if end >= 0 {
		end += from
	}
	if d.paste8bit {
		if i := index8BitPasteEnd(d.paste, from); i >= 0 && (end < 0 || i < end) {
			end, size = i, len(pasteEnd8Bit)
		}
	}
	if end < 0 {
		return len(buf), false
	}
	d.paste = d.paste[:end]
	return end + size - old, true
}

const pasteEnd8Bit = "\x9b201~"

// index8BitPasteEnd returns the index of the first 8-bit end marker in b at or
// after from, or -1. The first byte of the marker can also end a character.
func index8BitPasteEnd(b []byte, from int) int {
	for {
		i := bytes.Index(b[from:], []byte(pasteEnd8Bit))
		if i < 0 {
			return -1
		}
		i += from
		if r, _ := utf8.DecodeLastRune(b[:i+1]); r == utf8.RuneError {
			return i
		}
		from = i + 1
	}
}

// decodePaste returns the text of the paste. It decodes keys that
// win32-input-mode encodes and leaves out other complete sequences.
func (d *eventScanner) decodePaste() string {
	var text []byte
	for buf := d.paste; len(buf) > 0; {
		if len(buf) > 1 && buf[0] == ansi.ESC && buf[1] == ansi.ESC {
			// Decode calls itself for each ESC in a row, which a large paste
			// can have too many of.
			text = append(text, ansi.ESC)
			buf = buf[1:]
			continue
		}

		n, event := d.Decode(buf)
		seq := buf[:n]
		buf = buf[n:]

		switch event := event.(type) {
		case KeyPressEvent:
			isWin32 := bytes.HasPrefix(seq, []byte("\x1b[")) && bytes.HasSuffix(seq, []byte("_"))
			switch {
			case len(event.Text) > 0:
				text = append(text, event.Text...)
			case !isWin32:
				text = append(text, seq...)
			case event.Code != event.BaseCode:
				// We ignore all other non-text win32-input-mode events.
			case event.Code == KeyEnter:
				// This handles special cases where win32-input-mode encodes
				// newlines and other keys as keypress events. We need to
				// encode them as their respective values.
				text = append(text, '\n')
			case unicode.IsControl(event.Code):
				// This handles other cases such as tabs, escapes, etc.
				text = append(text, string(event.Code)...)
			}
		case UnknownEvent, incompleteEvent, ignoredEvent:
			// This only looks like the start of a sequence.
			text = append(text, seq...)
		default:
			// A DCS that is cut off is not reported as such.
			if ansi.HasDcsPrefix(seq) && !bytes.HasSuffix(seq, []byte("\x1b\\")) && seq[n-1] != ansi.ST {
				text = append(text, seq...)
			}
		}
	}

	var paste []rune
	for len(text) > 0 {
		r, w := utf8.DecodeRune(text)
		if r != utf8.RuneError {
			paste = append(paste, r)
		}
		text = text[w:]
	}
	return string(paste)
}

// partialRecordLen returns the length of the CSI sequence that b ends in the
// middle of, or 0. In a paste it can be a win32-input-mode key record, which
// has to be whole to be decoded. No record is longer than the limit.
func partialRecordLen(b []byte) int {
	const limit = 64
	i := bytes.LastIndexByte(b[max(0, len(b)-limit):], ansi.ESC)
	if i < 0 {
		return 0
	}
	b = b[max(0, len(b)-limit)+i:]
	if len(b) > 1 && (b[1] != '[' || len(trimCSIParams(b[2:])) > 0) {
		return 0
	}
	return len(b)
}

func (d *eventScanner) encodeGraphemeBufs() []byte {
	var b []byte
	for kd := range d.graphemeBuf {
		if len(d.graphemeBuf[kd]) > 0 {
			switch kd {
			case 1:
				b = append(b, string(d.graphemeBuf[kd])...)
			case 0:
				// Encode the release grapheme as Kitty Keyboard to get the release event.
				grs := uniseg.NewGraphemes(string(d.graphemeBuf[kd]))
				for grs.Next() {
					var codepoints string
					gr := grs.Str()
					for i, r := range gr {
						if r == 0 {
							continue
						}
						if i > 0 {
							codepoints += ":"
						}
						codepoints += strconv.FormatInt(int64(r), 10)
					}
					// This is dark :)
					// During serializing/deserializing of win32 input events, the
					// API will split a grapheme into runes and send them as a
					// keydown/keyup sequences. We collect the runes, decoded them
					// from UTF-16 just fine. However, [EventDecoder.Decode] will
					// always decode graphemes as [KeyPressEvent]s. Thus, to
					// workaround that and the existing API, while we are
					// intercepting win32 input events, we encode the grapheme
					// release events as Kitty Keyboard sequences so that
					// [EventDecoder.Decode] can properly decode them as
					// [KeyReleaseEvent]s.
					seq := fmt.Sprintf("\x1b[%d;1:3;%su", d.graphemeBuf[kd][0], codepoints)
					b = append(b, seq...)
				}
			}
			d.graphemeBuf[kd] = d.graphemeBuf[kd][:0] // reset the buffer
		}
	}
	return b
}

func (d *eventScanner) storeGraphemeRune(kd int, r rune) {
	if d.utf16Half[kd] {
		// We have a half pair that needs to be decoded.
		d.utf16Half[kd] = false
		d.utf16Buf[kd][1] = r
		r := utf16.DecodeRune(d.utf16Buf[kd][0], d.utf16Buf[kd][1])
		d.graphemeBuf[kd] = append(d.graphemeBuf[kd], r)
	} else if utf16.IsSurrogate(r) {
		// This is the first half of a UTF-16 surrogate pair.
		d.utf16Half[kd] = true
		d.utf16Buf[kd][0] = r
	} else {
		// This should be a single UTF-16 that can be converted
		// to UTF-8.
		d.graphemeBuf[kd] = append(d.graphemeBuf[kd], r)
	}
}

// deserializeWin32Input deserializes the Win32 input events converting
// KeyEventRecrods to bytes. Before returning the bytes, it will also try to
// decode any UTF-16 pairs that might be present in the input buffer.
func (d *eventScanner) deserializeWin32Input(buf []byte) (int, []byte) {
	p := ansi.GetParser()
	defer ansi.PutParser(p)

	var processed int
	var state byte
	des := make([]byte, 0, len(buf))

	for len(buf) > 0 {
		seq, width, n, newState := ansi.DecodeSequence(buf, state, p)
		switch width {
		case 0:
			// The command of a string sequence can have the same value.
			if p.Command() == '_' && bytes.HasPrefix(seq, []byte("\x1b[")) { // Win32 Input Mode
				vk, _ := p.Param(0, 0)
				if vk == 0 {
					// This is either a serialized KeyEventRecord or a UTF-16
					// pair.
					uc, _ := p.Param(2, 0)
					kd, _ := p.Param(3, 0)
					kd = clamp(kd, 0, 1) // kd is the key down state (0 or 1)
					d.storeGraphemeRune(kd, rune(uc))
					processed += n
					break
				}
			}
			fallthrough
		default:
			// These bytes are not in the input, so they must not count, or
			// the caller would drop the start of a partial sequence.
			graphemes := d.encodeGraphemeBufs()
			processed -= len(graphemes)
			des = append(des, graphemes...)
			des = append(des, seq...)
		}

		state = newState
		buf = buf[n:]
	}

	des = append(des, d.encodeGraphemeBufs()...)

	return processed, des
}

func (d *TerminalReader) logf(format string, v ...interface{}) {
	logf(d.logger, format, v...)
}

func logf(logger Logger, format string, v ...interface{}) {
	if logger == nil {
		return
	}
	logger.Printf(format, v...)
}
