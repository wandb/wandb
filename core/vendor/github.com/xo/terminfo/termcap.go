package terminfo

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
)

// termcapKind says how to convert the string of a termcap capability.
type termcapKind int

const (
	// termcapPadding is a string that can start with padding.
	termcapPadding termcapKind = iota
	// termcapParams is a string with parameters that can start with padding.
	termcapParams
	// termcapPlain is a string that stays as it is.
	termcapPlain
)

// vtAcs is the acs_chars of a terminal with the line drawing characters of the
// VT100, as VT_ACSC in ncurses.
const vtAcs = "``aaffggiijjkkllmmnnooppqqrrssttuuvvwwxxyyzz{{||}}~~"

// convertTermcap converts a termcap string to the form of terminfo, as
// _nc_captoinfo in ncurses/tinfo/captoinfo.c does. It moves the padding from
// the start to the end, and converts each parameter code.
func convertTermcap(s []byte, kind termcapKind) []byte {
	var pad []byte
	if kind != termcapPlain && len(s) != 0 && isDigit(s[0]) {
		n := 0
		for n < len(s) && isPadding(s[n]) {
			n++
		}
		pad, s = s[:n], s[n:]
	}
	r := []byte{}
	if kind == termcapParams {
		c := &termcapConverter{s: s, param: 1}
		c.convert()
		r = append(r, c.out...)
	} else {
		r = append(r, s...)
	}
	if pad != nil {
		r = append(append(append(r, "$<"...), pad...), "/>"...)
	}
	return r
}

// isPadding reports whether c can be in the padding of a termcap string.
func isPadding(c byte) bool {
	return isDigit(c) || c == '*' || c == '.'
}

// termcapConverter converts the parameter codes of a termcap string. A code of
// termcap takes the next parameter, and one of terminfo works on a stack, so
// the converter keeps what the stack holds.
type termcapConverter struct {
	s   []byte
	out []byte
	// stack holds the parameters on the stack below top, which is 0 when the
	// stack is empty.
	stack []int
	top   int
	// param is the next parameter.
	param int
	// reversed is set by %r, xor60 by %n and xor7f by %m.
	reversed, xor60, xor7f bool
}

// peek returns the character i of the rest of the string, or 0.
func (c *termcapConverter) peek(i int) byte {
	if i < len(c.s) {
		return c.s[i]
	}
	return 0
}

// write adds s to the converted string.
func (c *termcapConverter) write(s string) {
	c.out = append(c.out, s...)
}

// push writes n copies of the parameter to the stack.
func (c *termcapConverter) push(param, n int) {
	if c.reversed {
		switch param {
		case 1:
			param = 2
		case 2:
			param = 1
		}
	}
	for range n {
		c.out = append(c.out, '%', 'p', byte('0'+param))
	}
	if c.top == param {
		if n > 1 {
			c.write("%Pa" + strings.Repeat("%ga", n))
		}
		return
	}
	if c.top != 0 {
		c.stack = append(c.stack, c.top)
	}
	c.top = param
	if c.xor60 && param < 3 {
		c.write("%{96}%^")
	}
	if c.xor7f && param < 3 {
		c.write("%{127}%^")
	}
}

// pop takes the top of the stack away, and goes to the next parameter.
func (c *termcapConverter) pop() {
	c.top = 0
	if n := len(c.stack); n != 0 {
		c.top, c.stack = c.stack[n-1], c.stack[:n-1]
	}
	c.param++
}

// print writes the next parameter with the terminfo code.
func (c *termcapConverter) print(code string) {
	c.push(c.param, 1)
	c.write(code)
	c.pop()
}

// char reads a character that a code works with, and writes the terminfo code
// that puts it on the stack.
func (c *termcapConverter) char() {
	b, n := c.readChar()
	c.s = c.s[min(n, len(c.s)):]
	switch {
	case b == 0:
	case b > ' ' && b < 0x7f && strings.IndexByte(`,'\:`, b) == -1:
		c.out = append(c.out, '%', '\'', b, '\'')
	default:
		c.write("%{" + strconv.Itoa(int(b)) + "}")
	}
}

// readChar returns the character that a code works with, and its length in the
// string.
func (c *termcapConverter) readChar() (byte, int) {
	b := c.peek(0)
	switch b {
	case 0:
		return 0, 0
	case '^':
		switch b = c.peek(1); b {
		case 0:
			return 0, 1
		case '?':
			return 0x7f, 2
		}
		return b & 0x1f, 2
	case '\\':
		b = c.peek(1)
		switch {
		case b == 0:
			return '\\', 1
		case '0' <= b && b <= '3':
			n, i := 0, 1
			for ; isDigit(c.peek(i)); i++ {
				n = (8*n + int(c.peek(i)-'0')) & 0xff
			}
			return byte(n), i
		}
		return b, 2
	}
	return b, 1
}

// convert converts the string.
func (c *termcapConverter) convert() {
	for len(c.s) != 0 {
		b := c.s[0]
		c.s = c.s[1:]
		if b != '%' {
			c.out = append(c.out, b)
			continue
		}
		code := c.peek(0)
		if code != 0 {
			c.s = c.s[1:]
		}
		c.code(code)
	}
}

// code converts one parameter code.
func (c *termcapConverter) code(code byte) {
	switch code {
	case '%':
		c.write("%%")
	case 'r':
		c.reversed = true
	case 'm':
		c.xor7f = true
	case 'n':
		c.xor60 = true
	case 'i':
		c.write("%i")
	case '6', 'B':
		// binary coded decimal
		c.push(c.param, 1)
		c.write("%{10}%/%{16}%*")
		c.push(c.param, 1)
		c.write("%{10}%m%+")
	case '8', 'D':
		// the reverse coding of Delta Data
		c.push(c.param, 2)
		c.write("%{2}%*%-")
	case '>':
		if len(c.s) < 2 {
			c.write("%>")
			return
		}
		c.push(c.param, 2)
		c.write("%?")
		c.char()
		c.write("%>%t")
		c.char()
		c.write("%+%;")
	case 'a':
		c.arithmetic()
	case '+':
		c.push(c.param, 1)
		c.char()
		c.write("%+%c")
		c.pop()
	case '-':
		c.char()
		c.push(c.param, 1)
		c.write("%-%c")
		c.pop()
	case 's':
		c.print("%s")
	case '.':
		c.print("%c")
	case 'd':
		c.print("%d")
	case '2':
		c.print("%2d")
	case '3':
		c.print("%3d")
	case 'f':
		c.param++
	case 'b':
		c.param--
	case '\\':
		c.write(`%\`)
	default:
		if n := c.peek(0); code == '0' && (n == '2' || n == '3') {
			c.s = c.s[1:]
			c.print("%" + string(n) + "d")
			return
		}
		// not a code, so the '%' and the character stay
		c.out = append(c.out, '%')
		if code != 0 {
			c.out = append(c.out, code)
		}
	}
}

// arithmetic converts the code %a, which does arithmetic on a parameter.
func (c *termcapConverter) arithmetic() {
	op, typ, arg := c.peek(0), c.peek(1), c.peek(2)
	if op == 0 || strings.IndexByte("=+-*/", op) == -1 || typ != 'p' && typ != 'c' || arg == 0 {
		c.push(c.param, 1)
		c.char()
		c.write("%+")
		return
	}
	if op != '=' {
		c.push(c.param, 1)
	}
	c.s = c.s[2:]
	if typ == 'p' {
		c.push(c.param+int(arg)-'@', 1)
		if c.param != c.top {
			c.pop()
			c.param--
		}
		c.s = c.s[1:]
	} else {
		c.char()
	}
	if op != '=' {
		c.out = append(c.out, '%', op)
		return
	}
	c.top = c.param
	if c.reversed {
		switch c.param {
		case 1:
			c.top = 2
		case 2:
			c.top = 1
		}
	}
}

// has reports whether e has the string i.
func (e *sourceEntry) has(i int) bool {
	return e.strs[i] != nil
}

// setDefault sets the string i to s, when e neither has the string nor cancels
// it.
func (e *sourceEntry) setDefault(i int, s []byte) {
	if _, ok := e.strs[i]; !ok && s != nil {
		e.strs[i] = s
	}
}

// delayed returns s with the padding that the num capability i holds.
func (e *sourceEntry) delayed(s string, i int) []byte {
	if n := e.nums[i]; n > 0 {
		s += "$<" + strconv.Itoa(n) + ">"
	}
	return []byte(s)
}

// finishTermcap adds what an entry in the form of termcap leaves out, as
// postprocess_termcap in ncurses/tinfo/parse_entry.c does. A program that uses
// termcap takes a value such as "\r" for granted when the entry does not name
// it, and one that uses terminfo does not.
func (e *sourceEntry) finishTermcap() {
	// an entry that includes another one gets the defaults from it, and one
	// with a '+' in its name is only for others to include
	base := strings.Contains(e.names, "+") || slices.ContainsFunc(e.uses, func(use SourceUse) bool {
		return !strings.Contains(use.Name, "+")
	})
	if !base {
		e.addTermcapDefaults()
	}
	// "pt" says that the terminal has a tab stop at every 8 columns
	if width, ok := e.nums[InitTabs]; e.bools[HasHardwareTabs] && (!ok || width == 8) {
		if tab := e.strs[Tab]; tab == nil || string(trimPadding(tab)) == "\t" {
			e.setDefault(Tab, []byte("\t"))
			e.nums[InitTabs] = 8
		}
	}
	e.addOtherKeys()
	if !base && !e.bools[HardCopy] {
		e.setDefault(KeyBackspace, []byte("\b"))
		e.setDefault(KeyLeft, []byte("\b"))
		e.setDefault(KeyDown, []byte("\n"))
	}
	e.addAcs()
}

// addTermcapDefaults adds the default values of termcap to e.
func (e *sourceEntry) addTermcapDefaults() {
	e.setDefault(Init3string, e.strs[TermcapInit2])
	e.setDefault(Reset2string, e.strs[TermcapReset])
	e.setDefault(CarriageReturn, e.delayed("\r", CarriageReturnDelay))
	switch {
	case e.nums[BackspaceDelay] > 0, e.bools[BackspacesWithBs]:
		e.setDefault(CursorLeft, e.delayed("\b", BackspaceDelay))
	default:
		e.setDefault(CursorLeft, e.strs[BackspaceIfNotBs])
	}
	feed := e.strs[LinefeedIfNotLf]
	if feed != nil {
		e.setDefault(CursorDown, feed)
	} else if !e.bools[LinefeedIsNewline] {
		e.setDefault(CursorDown, e.delayed("\n", NewLineDelay))
	}
	if _, ok := e.strs[ScrollForward]; !ok && !e.bools[CrtNoScrolling] {
		if feed != nil {
			e.strs[CursorDown] = feed
		} else if !e.bools[LinefeedIsNewline] {
			e.strs[ScrollForward] = e.delayed("\n", NewLineDelay)
		}
	}
	switch {
	case e.bools[LinefeedIsNewline]:
		e.setDefault(Newline, e.delayed("\n", NewLineDelay))
	case e.has(CarriageReturn) && e.has(ScrollForward):
		e.setDefault(Newline, slices.Concat(e.strs[CarriageReturn], e.strs[ScrollForward]))
	case e.has(CarriageReturn) && e.has(CursorDown):
		e.setDefault(Newline, slices.Concat(e.strs[CarriageReturn], e.strs[CursorDown]))
	}
	// the newline can use a "\r" that does not work on its own
	if e.bools[ReturnDoesClrEol] || e.bools[NoCorrectlyWorkingCr] {
		delete(e.strs, CarriageReturn)
	}
	e.setDefault(Tab, e.delayed("\t", HorizontalTabDelay))
	if _, ok := e.nums[InitTabs]; !ok && e.bools[HasHardwareTabs] {
		e.nums[InitTabs] = 8
	}
	e.setDefault(Bell, []byte("\a"))
}

// otherKeys holds the key for each capability that "ko" can list.
var otherKeys = map[string]int{
	"al": KeyIl,
	"bt": KeyBtab,
	"cd": KeyEos,
	"ce": KeyEol,
	"cl": KeyClear,
	"ct": ClearAllTabs,
	"dc": KeyDc,
	"dl": KeyDl,
	"do": KeyDown,
	"ei": KeyEic,
	"ho": KeyHome,
	"ic": KeyIc,
	"im": KeySic,
	"le": KeyLeft,
	"nd": KeyRight,
	"nl": KeyEnter,
	"st": KeyStab,
	"up": KeyUp,
}

// addOtherKeys adds the keys that "ko" lists. Each name in the list is that of
// a capability, and a key of the terminal sends the value of it.
func (e *sourceEntry) addOtherKeys() {
	list := string(e.strs[OtherNonFunctionKeys])
	names := strings.Split(list, ",")
	// ncurses reads a name only when a ',' follows it
	for _, name := range names[:len(names)-1] {
		key, ok := otherKeys[name]
		if !ok {
			continue
		}
		s, ok := e.strs[termcapIndex()[name].i]
		if !ok {
			continue
		}
		if s != nil {
			s = trimPadding(s)
		}
		if _, ok := e.strs[key]; !ok {
			e.strs[key] = s
		}
	}
	// both "im" and "ic" stand for the insert key, so "im" alone is that key
	i := strings.IndexByte(list, 'i')
	if _, ok := e.strs[KeyIc]; i != -1 && strings.HasPrefix(list[i:], "im") && !ok && e.has(KeySic) {
		e.strs[KeyIc] = e.strs[KeySic]
		delete(e.strs, KeySic)
	}
}

// addAcs adds the line drawing characters. An entry can hold them in the
// capabilities of XENIX, one for each character.
func (e *sourceEntry) addAcs() {
	var found bool
	acs := slices.Clone(e.strs[AcsChars])
	for _, v := range []struct {
		code byte
		i    int
	}{
		{'j', AcsLrcorner},
		{'k', AcsUrcorner},
		{'l', AcsUlcorner},
		{'m', AcsLlcorner},
		{'n', AcsPlus},
		{'q', AcsHline},
		{'t', AcsLtee},
		{'u', AcsRtee},
		{'v', AcsBtee},
		{'w', AcsTtee},
		{'x', AcsVline},
	} {
		found = found || e.has(v.i)
		if s := e.strs[v.i]; len(s) == 1 {
			acs = append(acs, v.code, s[0])
		}
	}
	switch {
	case found && len(acs) != 0:
		e.strs[AcsChars] = acs
	case !found && e.has(EnterAltCharsetMode) && e.has(ExitAltCharsetMode):
		e.setDefault(AcsChars, []byte(vtAcs))
	}
}

// trimPadding returns s with no padding markers.
func trimPadding(s []byte) []byte {
	r := []byte{}
	for {
		text, rest, ok := bytes.Cut(s, []byte("$<"))
		r = append(r, text...)
		if !ok {
			return r
		}
		if _, s, ok = bytes.Cut(rest, []byte{'>'}); !ok {
			return r
		}
	}
}
