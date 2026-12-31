package terminfo

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// The limits for writing a control character as ^X, and not as an octal
// number, as MAX_TC_FIXUPS and MIN_TC_FIXUPS in ncurses.
const (
	maxFixups = 10
	minFixups = 4
)

// ExtCap is the index for TermcapString of an extended capability.
const ExtCap = -1

// TermcapString returns the value z of the string capability i in the source
// form of termcap(5), as "infocmp -C" of ncurses writes it after the '='. For
// an extended capability, i is ExtCap.
//
// termcap has fewer codes for parameters than terminfo. TermcapString returns
// ErrNoTermcap when z has a code that termcap cannot express. As infocmp does,
// it moves the padding at the end of z to the start, and drops padding in
// another place. It does not check that z uses its parameters in the order of
// termcap, in which each code takes the next one.
func TermcapString(i int, z []byte) (string, error) {
	params := bytes.Contains(z, []byte("%p"))
	if i >= 0 && i < len(stringCapKinds) {
		params = stringCapKinds[i] == termcapParams
	}
	c := &infoConverter{s: sourceForm(z), params: params}
	if err := c.convert(); err != nil {
		return "", err
	}
	return c.result(), nil
}

// sourceForm returns z in the source form of terminfo(5), as _nc_tic_expand in
// ncurses/tinfo/comp_expand.c does.
func sourceForm(z []byte) string {
	var b fixupBuffer
	for i := 0; i < len(z); i++ {
		switch c := z[i]; {
		case c == '%' && i+1 < len(z) && isPrint(z[i+1]):
			b.writeByte('%')
			if i++; z[i] == ',' {
				b.writeByte('\\')
			}
			b.writeByte(z[i])
		case c == 0x80:
			b.write(`\0`)
		case c == 0x1b:
			b.write(`\E`)
		case c == '\\' && i > 0 && z[i-1] == '^':
			b.writeByte(c)
		case c == ' ' && (i == 0 || len(bytes.TrimLeft(z[i:], " ")) == 0):
			b.write(`\s`)
		case c == '\\', c == ',', c == '^':
			b.writeByte('\\')
			b.writeByte(c)
		case isPrint(c):
			b.writeByte(c)
		case c == '\r':
			b.write(`\r`)
		case c == '\n':
			b.write(`\n`)
		case c < ' ' && i+1 < len(z) && isDigit(z[i+1]):
			b.writeByte('^')
			b.writeByte(c + '@')
		default:
			if c < ' ' || c == 0x7f {
				b.mark(c)
			}
			b.writeOctal(c)
		}
	}
	return b.result()
}

// isPrint reports whether c is a printable character of ASCII.
func isPrint(c byte) bool {
	return c >= ' ' && c < 0x7f
}

// fixupBuffer holds a string in a source form. When the string is short and has
// little but control characters, it writes each of them as ^X.
type fixupBuffer struct {
	buf    []byte
	fixups []fixup
}

// write adds s.
func (b *fixupBuffer) write(s string) {
	b.buf = append(b.buf, s...)
}

// writeByte adds c.
func (b *fixupBuffer) writeByte(c byte) {
	b.buf = append(b.buf, c)
}

// writeOctal adds c as a backslash and three digits.
func (b *fixupBuffer) writeOctal(c byte) {
	b.buf = fmt.Appendf(b.buf, `\%03o`, c)
}

// fixup is a control character that the buffer holds as a backslash and three
// digits.
type fixup struct {
	pos int
	c   byte
}

// mark notes that the control character c comes next.
func (b *fixupBuffer) mark(c byte) {
	if len(b.fixups) < maxFixups {
		b.fixups = append(b.fixups, fixup{len(b.buf), c})
	}
}

// result returns the string.
func (b *fixupBuffer) result() string {
	if len(b.buf)-4*len(b.fixups) >= minFixups {
		return string(b.buf)
	}
	var r []byte
	var pos int
	for _, f := range b.fixups {
		// the control character 0x7f is ^?
		r = append(append(r, b.buf[pos:f.pos]...), '^', f.c^'@')
		pos = f.pos + 4
	}
	return string(append(r, b.buf[pos:]...))
}

// infoConverter converts a string from the source form of terminfo to that of
// termcap, as _nc_infotocap in ncurses/tinfo/captoinfo.c does.
type infoConverter struct {
	fixupBuffer

	// s is the rest of the string.
	s string
	// params says that '%' starts a code.
	params bool
	// first and reversed say that %p1 and %r came before, and xor60 and xor7f
	// that %n and %m did.
	first, reversed, xor60, xor7f bool
}

// colorForms holds the strings that set a color in entries such as xterm-256color, and the
// form of each with one code of termcap, which works for each color.
var colorForms = [][2]string{
	{"[%?%p1%{8}%<%t3%p1%d%e%p1%{16}%<%t9%p1%{8}%-%d%e38;5;%p1%d%;m", "[38;5;%dm"},
	{"[%?%p1%{8}%<%t3%p1%d%e%p1%{16}%<%t9%p1%{8}%-%d%e38:5:%p1%d%;m", "[38;5;%dm"},
	{"[%?%p1%{8}%<%t4%p1%d%e%p1%{16}%<%t10%p1%{8}%-%d%e48;5;%p1%d%;m", "[48;5;%dm"},
	{"[%?%p1%{8}%<%t4%p1%d%e%p1%{16}%<%t10%p1%{8}%-%d%e48:5:%p1%d%;m", "[48;5;%dm"},
}

// convert converts the string.
func (c *infoConverter) convert() error {
	// padding at the end goes to the start
	if i := strings.LastIndex(c.s, "$<"); i != -1 {
		pad, ok := strings.CutSuffix(c.s[i+2:], ">")
		pad = strings.TrimSuffix(pad, "/")
		if ok && strings.Trim(pad, "0123456789.*") == "" {
			c.write(pad)
			c.s = c.s[:i]
		}
	}
	for c.s != "" {
		if err := c.step(); err != nil {
			return err
		}
	}
	return nil
}

// skip takes prefix away from the rest of the string, and reports whether it
// was there.
func (c *infoConverter) skip(prefix string) bool {
	s, ok := strings.CutPrefix(c.s, prefix)
	c.s = s
	return ok
}

// step converts the next part of the string.
func (c *infoConverter) step() error {
	for _, form := range colorForms {
		if c.skip(form[0]) {
			c.write(form[1])
			return nil
		}
	}
	switch b := c.s[0]; {
	case b == '^' && len(c.s) > 1:
		if c.skip("^?") {
			// termcap has no ^?
			c.write(`\177`)
			return nil
		}
		c.write(c.s[:2])
		c.s = c.s[2:]
	case b == ':':
		c.write(`\072`)
		c.s = c.s[1:]
	case b == '\\' && len(c.s) > 1:
		c.escape()
	case b == '$' && c.padding():
	case c.skip("%%"):
		c.write("%%")
	case b == '%' && c.params:
		return c.code()
	default:
		c.writeByte(b)
		c.s = c.s[1:]
	}
	return nil
}

// padding takes padding, such as $<5/>, away from the rest of the string, and
// reports whether it was there.
func (c *infoConverter) padding() bool {
	pad, ok := strings.CutPrefix(c.s, "$<")
	pad, rest, found := strings.Cut(pad, ">")
	if !ok || !found || strings.Trim(pad, "0123456789.*/") != "" {
		return false
	}
	c.s = rest
	return true
}

// escape converts an escape that starts with a backslash.
func (c *infoConverter) escape() {
	switch b := c.s[1]; b {
	case '^':
		c.write(`\136`)
	case ',':
		c.writeByte(',')
	default:
		if n, err := strconv.ParseUint(c.s[1:min(4, len(c.s))], 8, 8); err == nil && len(c.s) > 3 && n < ' ' {
			c.mark(byte(n))
		}
		c.write(c.s[:2])
	}
	c.s = c.s[2:]
}

// code converts a code that starts with '%'.
func (c *infoConverter) code() error {
	if v, rest, ok := matchCode(c.s, "%?NUM%>%tNUM%+%;"); ok {
		c.write("%>")
		c.char(v[0])
		c.char(v[1])
		c.s = rest
		return nil
	}
	if v, rest, ok := matchCode(c.s, "NUM%+%c"); ok {
		c.write("%+")
		c.char(v[0])
		c.s = rest
		return nil
	}
	if v, rest, ok := matchCode(c.s, "NUM%^"); ok && (v[0] == 96 || v[0] == 127) {
		// the code of termcap is for both parameters
		switch {
		case v[0] == 96 && !c.xor60:
			c.write("%n")
			c.xor60 = true
		case v[0] == 127 && !c.xor7f:
			c.write("%m")
			c.xor7f = true
		}
		c.s = rest
		return nil
	}
	for _, p := range "123456789" {
		if c.skip(strings.ReplaceAll("%pN%{10}%/%{16}%*%pN%{10}%m%+", "N", string(p))) {
			c.write("%B")
			return nil
		}
	}
	switch {
	case c.skip("%{2}%*%-"):
		c.write("%D")
	case c.skip("%d"):
		c.write("%d")
	case c.skip("%02d"), c.skip("%2d"):
		c.write("%2")
	case c.skip("%03d"), c.skip("%3d"):
		c.write("%3")
	case c.skip("%c"):
		c.write("%.")
	case c.skip("%s"):
		// not a code of termcap, but tic reads it
		c.write("%s")
	case c.skip("%i"):
		c.write("%i")
	case c.skip("%p1"):
		c.first = true
	case c.skip("%p2"):
		if !c.first && !c.reversed {
			c.write("%r")
			c.reversed = true
		}
	default:
		return fmt.Errorf("converting %.8q: %w", c.s, ErrNoTermcap)
	}
	return nil
}

// char writes a character that a code works with.
func (c *infoConverter) char(b byte) {
	switch {
	case b == ':', b == '\\':
		c.writeByte('\\')
		c.writeByte(b)
	case isPrint(b):
		c.writeByte(b)
	case b < ' ':
		c.writeByte('^')
		c.writeByte(b + '@')
	default:
		c.writeOctal(b)
	}
}

// matchCode matches the start of s with pattern, and returns the rest of s.
// Each NUM in pattern stands for a number, such as %{65} or %'A'.
func matchCode(s, pattern string) ([]byte, string, bool) {
	var v []byte
	for {
		text, rest, more := strings.Cut(pattern, "NUM")
		var ok bool
		if s, ok = strings.CutPrefix(s, text); !ok || !more {
			return v, s, ok
		}
		pattern = rest
		switch {
		case len(s) >= 4 && strings.HasPrefix(s, "%'") && s[3] == '\'':
			v, s = append(v, s[2]), s[4:]
		case strings.HasPrefix(s, "%{"):
			num, rest, _ := strings.Cut(s[2:], "}")
			n, err := strconv.ParseUint(num, 10, 8)
			if err != nil {
				return nil, "", false
			}
			v, s = append(v, byte(n)), rest
		default:
			return nil, "", false
		}
	}
}
