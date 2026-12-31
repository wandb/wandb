package terminfo

import (
	"bytes"
	"math"
	"strings"
	"sync"
)

// eof marks the end of the text of a scanner.
const eof = -1

// token is one capability in the text of an entry.
type token struct {
	typ  capType
	name string
	num  int
	str  []byte
}

// scanner splits the text of one entry into tokens, as
// ncurses/tinfo/comp_scan.c does.
type scanner struct {
	buf []byte
	pos int
	// first says that the last character was in the first column.
	first bool
	sep   byte
	// line is the number of the first line of the entry.
	line   int
	faults []SourceError
}

// newScanner returns a scanner of the entry in text.
func newScanner(text []byte) *scanner {
	return &scanner{buf: text}
}

// fault adds a fault at the last character.
func (sc *scanner) fault(name string, err error) {
	sc.faults = append(sc.faults, SourceError{sc.lineNumber(), name, err})
}

// lineNumber returns the number of the line of the last character.
func (sc *scanner) lineNumber() int {
	return sc.line + bytes.Count(sc.buf[:max(sc.pos-1, 0)], []byte{'\n'})
}

// next returns the next character, or eof. It skips each comment line, and
// the white space at the start of a line.
func (sc *scanner) next() int {
	sc.first = false
	if sc.pos < len(sc.buf) && (sc.pos == 0 || sc.buf[sc.pos-1] == '\n') {
		for sc.pos < len(sc.buf) && sc.buf[sc.pos] == '#' {
			i := bytes.IndexByte(sc.buf[sc.pos:], '\n')
			if i == -1 {
				i = len(sc.buf) - sc.pos - 1
			}
			sc.pos += i + 1
		}
		start := sc.pos
		for sc.pos < len(sc.buf) && isBlank(int(sc.buf[sc.pos])) {
			sc.pos++
		}
		sc.first = sc.pos == start
	}
	if sc.pos >= len(sc.buf) {
		return eof
	}
	if sc.buf[sc.pos] == '\r' && sc.pos+1 < len(sc.buf) && sc.buf[sc.pos+1] == '\n' {
		sc.pos++
	}
	sc.pos++
	return int(sc.buf[sc.pos-1])
}

// back puts the last character back.
func (sc *scanner) back() {
	sc.pos--
}

// skipBreak returns c. When c is a backslash, it returns the first character
// after the white space that follows.
func (sc *scanner) skipBreak(c int) int {
	if c != '\\' {
		return c
	}
	c = sc.next()
	for c == '\n' || isBlank(c) {
		c = sc.next()
	}
	return c
}

// skipTo skips the text up to the separator.
func (sc *scanner) skipTo(sep byte) {
	for c := sc.next(); c != int(sep) && c != eof; {
		c = sc.next()
	}
}

// names reads the names at the start of the entry, and returns them with the
// separator of the entry. A comma or a colon after the names tells whether
// the entry has the form of terminfo or that of termcap.
func (sc *scanner) names() (string, byte) {
	var names []byte
	var alias, comma bool
loop:
	for c := sc.next(); c != '\n' && c != eof; c = sc.next() {
		switch {
		case c == '|':
			alias = true
		case c == ':' && sc.lastChar(0) != ',':
			sc.sep = termcapSep
			return string(names), sc.sep
		case c == ',':
			comma = true
			if !alias || sc.startsCaps() {
				break loop
			}
		default:
			if c = sc.skipBreak(c); c == eof {
				break loop
			}
		}
		names = append(names, byte(c)) //nolint:gosec // c is not eof, so it is a byte
	}
	if !comma {
		// some files end the names with "|\"
		sc.sep = termcapSep
		return string(names), sc.sep
	}
	sc.sep = terminfoSep
	return strings.TrimRight(string(names), " \t,"), sc.sep
}

// checkNames adds a fault for names that are not valid, as _nc_get_token in
// ncurses does. A program cannot use a name with white space, a '/' or a
// character that a shell expands. The last name is a description, and can hold
// each character, but not be empty.
func (sc *scanner) checkNames(names string) {
	list := strings.Split(names, "|")
	last := len(list) - 1
	if last > 0 && list[last] == "" {
		sc.fault("", ErrInvalidNames)
	}
	for _, name := range list[:max(last, 1)] {
		if strings.ContainsAny(name, " \t\r\v\f/$[]!*?") {
			sc.fault(name, ErrInvalidNames)
		}
	}
}

// lastChar returns the character that is n characters before the last one of
// the line that is not white space, or 0.
func (sc *scanner) lastChar(n int) byte {
	line := bytes.TrimRight(sc.rest(), " \t\r\n\v\f")
	if len(line) <= n {
		return 0
	}
	return line[len(line)-1-n]
}

// rest returns the rest of the line.
func (sc *scanner) rest() []byte {
	line, _, _ := bytes.Cut(sc.buf[sc.pos:], []byte{'\n'})
	return line
}

// startsCaps reports whether a comma in the description of the terminal is the
// end of it. The description can hold a comma, so what follows must look like
// a capability.
func (sc *scanner) startsCaps() bool {
	if last := sc.lastChar(0); last == '\\' || last == ':' || sc.lastChar(1) == ':' {
		return false
	}
	line := bytes.TrimLeft(sc.rest(), " \t\r\v\f")
	if len(line) == 0 || line[0] < 'a' || line[0] > 'z' {
		return false
	}
	i := 0
	for i < len(line) && isAlnum(int(line[i])) {
		i++
	}
	if i == len(line) {
		return false
	}
	switch line[i] {
	case '#', '=', '@':
		return true
	case ',':
		_, ok := terminfoIndex()[string(line[:i])]
		return ok
	}
	return false
}

// token returns the next capability. It reports false at the end of the
// entry.
func (sc *scanner) token() (token, bool) {
	var newline bool
	for {
		c := sc.next()
		for c == '\n' || isBlank(c) {
			newline = newline || c == '\n'
			c = sc.next()
		}
		c = sc.skipBreak(c)
		if sc.sep == termcapSep && c == termcapSep {
			c = sc.next()
		}
		// a '.' marks a capability that is not in use
		var skip bool
		if c == '.' {
			skip = true
			for c == '.' || isBlank(c) {
				c = sc.next()
			}
		}
		if c == eof {
			return token{}, false
		}
		if !isNameStart(byte(c)) { //nolint:gosec // as above
			sc.fault("", ErrInvalidCharacter)
			sc.skipTo(sc.sep)
			continue
		}
		if newline && sc.sep == termcapSep {
			sc.fault("", ErrMissingBackslash)
			newline = false
		}
		if tok := sc.capability(c); !skip {
			return tok, true
		}
	}
}

// capability reads the capability that starts with the character c.
func (sc *scanner) capability(c int) token {
	name := []byte{byte(c)} //nolint:gosec // as above
	for {
		c = sc.next()
		if !isAlnum(c) && (sc.sep != terminfoSep || c != '_') && (sc.sep != termcapSep || c != ';') {
			break
		}
		name = append(name, byte(c)) //nolint:gosec // as above
	}
	tok := token{name: string(name)}
	switch c {
	case int(sc.sep):
		tok.typ = capBool
	case '@':
		tok.typ, tok.num = capCancel, cancelledCap
		if sc.next() != int(sc.sep) {
			sc.fault(tok.name, ErrMissingSeparator)
		}
	case '#':
		tok.typ, tok.num = capNum, sc.num(tok.name)
	case '=':
		tok.typ, tok.str = capString, sc.str(tok.name)
	default:
		sc.fault(tok.name, ErrInvalidCharacter)
	}
	return tok
}

// num reads the number of the capability name, as strtol does with a base of 0.
// A number that starts with 0x is hexadecimal, and one that starts with 0 is
// octal.
func (sc *scanner) num(name string) int {
	var s []byte
	c := sc.next()
	for ; isAlnum(c); c = sc.next() {
		s = append(s, byte(c)) //nolint:gosec // as above
	}
	base := 10
	switch {
	case len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') && digitOf(s[2]) < 16:
		base, s = 16, s[2:]
	case len(s) > 0 && s[0] == '0':
		base = 8
	}
	var n, digits int
	for _, c := range s {
		d := digitOf(c)
		if d >= base {
			break
		}
		digits++
		if n = n*base + d; n > math.MaxInt32 {
			// tic also limits the number
			sc.fault(name, ErrInvalidNumber)
			return math.MaxInt32
		}
	}
	if digits == 0 {
		sc.fault(name, ErrInvalidNumber)
	}
	if digits < len(s) || c != int(sc.sep) {
		sc.fault(name, ErrMissingSeparator)
	}
	return n
}

// str reads the string of the capability name up to the separator, as _nc_trans_string
// does. It does not return nil.
func (sc *scanner) str(name string) []byte {
	s := []byte{}
	var last int
	c := sc.next()
loop:
	for ; c != int(sc.sep) && c != eof; c = sc.next() {
		switch {
		case c == '\n' && sc.sep == termcapSep:
			break loop
		case c == '\n':
			// a string of terminfo can go on in the next line
			continue
		case c == '^' && last != '%':
			if c = sc.next(); c < ' ' || c > '~' {
				sc.fault(name, ErrInvalidEscape)
			}
			if c == eof {
				break loop
			}
			s = append(s, control(byte(c), sc.sep)) //nolint:gosec // as above
		case c == '\\':
			var ok bool
			if s, c, ok = sc.escape(name, s); !ok {
				continue
			}
		case sc.first:
			// the next entry, or text that no capability holds
			sc.back()
			break loop
		default:
			s = append(s, byte(c)) //nolint:gosec // as above
		}
		last = c
	}
	if c != int(sc.sep) {
		sc.fault(name, ErrMissingSeparator)
	}
	return cString(s)
}

// control returns the control character that ^c stands for.
func control(c, sep byte) byte {
	if c == '?' && sep != termcapSep {
		return 0x7f
	}
	if c &= 0x1f; c == 0 {
		return 0x80
	}
	return c
}

// escape reads the rest of an escape that starts with a backslash in the string
// of the capability name, and adds its value to s. It returns the last character that it read. It reports false
// when the escape has no value, as at the end of a line.
func (sc *scanner) escape(name string, s []byte) ([]byte, int, bool) {
	c := sc.next()
	switch {
	case c == eof:
		sc.fault(name, ErrInvalidEscape)
		return s, c, false
	case c == '\n':
		return s, c, false
	case isOctal(c):
		n := c - '0'
		for range 2 {
			if c = sc.next(); c == eof {
				break
			}
			if !isDigit(byte(c)) { //nolint:gosec // as above
				sc.back()
				break
			}
			if !isOctal(c) {
				sc.fault(name, ErrInvalidEscape)
			}
			n = n*8 + c - '0'
		}
		b := byte(n & 0xff)
		if b == 0 {
			b = 0x80
		}
		return append(s, b), c, true
	}
	b := byte(c) //nolint:gosec // as above
	switch b {
	case 'E':
		b = 0x1b
	case 'n':
		b = '\n'
	case 'r':
		b = '\r'
	case 'b':
		b = '\b'
	case 'f':
		b = '\f'
	case 't':
		b = '\t'
	case 'a':
		b = '\a'
	case 'e':
		b = 0x1b
	case 'l':
		b = '\n'
	case 's':
		b = ' '
	case '\\', '^', ',', ':', '|':
	default:
		sc.fault(name, ErrInvalidEscape)
	}
	return append(s, b), c, true
}

// cString returns s up to the first zero byte, because a compiled entry ends
// each string with one.
func cString(s []byte) []byte {
	s, _, _ = bytes.Cut(s, []byte{0})
	return s
}

// terminfoIndex returns the capabilities by their short and long terminfo
// names.
var terminfoIndex = sync.OnceValue(func() map[string]capRef {
	m := make(map[string]capRef)
	// a short name wins over a long one
	for j := range 2 {
		for typ, names := range map[capType][]string{
			capBool:   boolCapNames[:],
			capNum:    numCapNames[:],
			capString: stringCapNames[:],
		} {
			for i := j; i < len(names); i += 2 {
				m[names[i]] = capRef{typ, i / 2}
			}
		}
	}
	return m
})

// termcapIndex returns the capabilities by their termcap names. When two
// capabilities have the same name, the last one wins, as in ncurses.
var termcapIndex = sync.OnceValue(func() map[string]capRef {
	m := make(map[string]capRef)
	add := func(typ capType, codes []string) {
		for i, code := range codes {
			if code != "" {
				m[code] = capRef{typ, i}
			}
		}
	}
	add(capNum, numCapCodes[:])
	add(capString, stringCapCodes[:])
	add(capBool, boolCapCodes[:])
	return m
})

// isNameStart reports whether c can start the name of a terminal or of a
// capability.
func isNameStart(c byte) bool {
	return isAlnum(int(c)) || strings.IndexByte("@%&*!#", c) != -1
}

// isBlank reports whether c is a space or a tab.
func isBlank(c int) bool {
	return c == ' ' || c == '\t'
}

// isAlnum reports whether c is a letter or a digit of ASCII.
func isAlnum(c int) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// isOctal reports whether c is an octal digit.
func isOctal(c int) bool {
	return '0' <= c && c <= '7'
}

// digitOf returns the value of the digit or the letter c in a number.
func digitOf(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case 'a' <= c && c <= 'z':
		return int(c-'a') + 10
	}
	return int(c-'A') + 10
}
