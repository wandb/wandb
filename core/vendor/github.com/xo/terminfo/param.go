package terminfo

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// parametizer holds the scan state for a parameterized string.
type parametizer struct {
	// z is the string to parameterize
	z []byte
	// pos is the current position in s.
	pos int
	// nest is the current nest level.
	nest int
	// s is the variable stack.
	s stack
	// skipElse keeps the state of skipping else.
	skipElse bool
	// incremented is set after the first %i.
	incremented bool
	// termcap is the count of the parameters that were on the stack from the
	// start, for a string in the form of termcap.
	termcap int
	// buf is the result buffer.
	buf *bytes.Buffer
	// params are the parameters to interpolate.
	params [9]any
	// vars are dynamic variables.
	vars [26]any
}

// staticVars are the static, global variables.
var staticVars = struct {
	sync.Mutex

	vars [26]any
}{}

var parametizerPool = sync.Pool{
	New: func() any {
		p := new(parametizer)
		p.buf = bytes.NewBuffer(make([]byte, 0, 45))
		return p
	},
}

// newParametizer returns a new initialized parametizer from the pool.
func newParametizer(z []byte) *parametizer {
	p, _ := parametizerPool.Get().(*parametizer)
	p.z = z
	return p
}

// reset resets the parametizer.
func (p *parametizer) reset() {
	p.pos, p.nest, p.skipElse, p.incremented, p.termcap = 0, 0, false, false, 0
	p.s.reset()
	p.buf.Reset()
	p.params, p.vars = [9]any{}, [26]any{}
	parametizerPool.Put(p)
}

// stateFn represents the state of the scanner as a function that returns the
// next state.
type stateFn func() stateFn

// exec executes the parameterizer, interpolating the supplied parameters.
func (p *parametizer) exec() string {
	for state := p.scanTextFn; state != nil; {
		state = state()
	}
	return p.buf.String()
}

// peek returns the next byte.
func (p *parametizer) peek() (byte, error) {
	if p.pos >= len(p.z) {
		return 0, io.EOF
	}
	return p.z[p.pos], nil
}

// writeFrom writes the characters from ppos to pos to the buffer.
func (p *parametizer) writeFrom(ppos int) {
	if p.pos > ppos {
		// append remaining characters.
		p.buf.Write(p.z[ppos:p.pos])
	}
}

func (p *parametizer) scanTextFn() stateFn {
	ppos := p.pos
	for {
		ch, err := p.peek()
		if err != nil {
			p.writeFrom(ppos)
			return nil
		}
		if ch == '%' {
			p.writeFrom(ppos)
			p.pos++
			return p.scanCodeFn
		}
		p.pos++
	}
}

func (p *parametizer) scanCodeFn() stateFn { //nolint:gocyclo // one case for each % code
	ch, err := p.peek()
	if err != nil {
		return nil
	}
	switch ch {
	case '%':
		p.buf.WriteByte('%')
	case ':', '#', ' ', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', '.':
		return p.scanFormatFn
	case 'o':
		p.buf.WriteString(strconv.FormatUint(uint64(p.s.popUint()), 8))
	case 'd':
		p.buf.WriteString(strconv.Itoa(p.s.popInt()))
	case 'x':
		p.buf.WriteString(strconv.FormatUint(uint64(p.s.popUint()), 16))
	case 'X':
		p.buf.WriteString(strings.ToUpper(strconv.FormatUint(uint64(p.s.popUint()), 16)))
	case 's':
		p.buf.WriteString(p.s.popString())
	case 'c':
		p.buf.WriteByte(p.s.popByte())
	case 'p':
		p.pos++
		return p.pushParamFn
	case 'P':
		p.pos++
		return p.setDsVarFn
	case 'g':
		p.pos++
		return p.getDsVarFn
	case '\'':
		p.pos++
		ch, err = p.peek()
		if err != nil {
			return nil
		}
		p.s.push(int(ch))
		// skip the '\''
		p.pos++
	case '{':
		p.pos++
		return p.pushIntfn
	case 'l':
		p.s.push(len(p.s.popString()))
	case '+':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai + bi)
	case '-':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai - bi)
	case '*':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai * bi)
	case '/':
		bi, ai := p.s.popInt(), p.s.popInt()
		if bi != 0 {
			p.s.push(ai / bi)
		} else {
			p.s.push(0)
		}
	case 'm':
		bi, ai := p.s.popInt(), p.s.popInt()
		if bi != 0 {
			p.s.push(ai % bi)
		} else {
			p.s.push(0)
		}
	case '&':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai & bi)
	case '|':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai | bi)
	case '^':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai ^ bi)
	case '=':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai == bi)
	case '>':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai > bi)
	case '<':
		bi, ai := p.s.popInt(), p.s.popInt()
		p.s.push(ai < bi)
	case 'A':
		bi, ai := p.s.popBool(), p.s.popBool()
		p.s.push(ai && bi)
	case 'O':
		bi, ai := p.s.popBool(), p.s.popBool()
		p.s.push(ai || bi)
	case '!':
		p.s.push(!p.s.popBool())
	case '~':
		p.s.push(^p.s.popInt())
	case 'i':
		// as in ncurses, only the first %i counts
		if !p.incremented {
			p.increment()
		}
	case '?', ';':
	case 't':
		return p.scanThenFn
	case 'e':
		p.skipElse = true
		return p.skipTextFn
	}
	p.pos++
	return p.scanTextFn
}

// increment adds 1 to the first two parameters, when they are numbers.
func (p *parametizer) increment() {
	p.incremented = true
	for i := range p.params[:2] {
		n, ok := p.params[i].(int)
		if !ok {
			continue
		}
		p.params[i] = n + 1
		// parameter 1 is at the top of the stack in the form of termcap,
		// unless a code took it. ncurses swaps the two here
		if j := p.termcap - 1 - i; j >= 0 && j < len(p.s) {
			p.s[j] = n + 1
		}
	}
}

// maxFormatWidth is the largest width or precision that a format can ask
// for. parse_format in ncurses drops the flags of a format over it.
const maxFormatWidth = 10000

// scanFormatFn reads a format, such as "%:-5d", as parse_format in ncurses
// does. Before the verb, it accepts only the flags '#', ' ' and, after a ':',
// '-', a width and a precision. Any other byte ends the format, and is read as
// a code. A width or precision over maxFormatWidth, or a second '.', drops
// every flag, so that a short string cannot ask for a long output.
func (p *parametizer) scanFormatFn() stateFn {
	f := []byte{'%'}
	var minus, dot, drop bool
	var n int
	for {
		ch, err := p.peek()
		if err != nil {
			return nil
		}
		switch {
		case ch == 'o' || ch == 'd' || ch == 'x' || ch == 'X' || ch == 's' || ch == 'c':
			if drop {
				f = f[:1]
			}
			p.writeFormat(append(f, ch))
			p.pos++
			return p.scanTextFn
		case ch == ':':
			minus = true
		case ch == '#', ch == ' ', ch == '-' && minus:
			f = append(f, ch)
		case ch == '.':
			drop, dot, n = drop || dot, true, 0
			f = append(f, ch)
		case isDigit(ch):
			if n = n*10 + int(ch-'0'); n > maxFormatWidth {
				drop, n = true, maxFormatWidth
			}
			f = append(f, ch)
		default:
			return p.scanCodeFn
		}
		p.pos++
	}
}

// writeFormat pops a value and writes it with the format f, which ends with
// its verb. As ncurses does, %c writes the byte and ignores the format.
func (p *parametizer) writeFormat(f []byte) {
	switch f[len(f)-1] {
	case 'c':
		p.buf.WriteByte(p.s.popByte())
	case 's':
		fmt.Fprintf(p.buf, string(f), p.s.popString())
	case 'd':
		fmt.Fprintf(p.buf, string(f), p.s.popInt())
	default:
		n := p.s.popUint()
		// in C, ' ' does nothing here, and '#' does nothing for 0
		f = bytes.ReplaceAll(f, []byte{' '}, nil)
		if n == 0 {
			f = bytes.ReplaceAll(f, []byte{'#'}, nil)
		}
		fmt.Fprintf(p.buf, string(f), n)
	}
}

func (p *parametizer) pushParamFn() stateFn {
	ch, err := p.peek()
	if err != nil {
		return nil
	}
	if ai := int(ch - '1'); ai >= 0 && ai < len(p.params) {
		p.s.push(p.params[ai])
	}
	// skip the parameter digit
	p.pos++
	return p.scanTextFn
}

func (p *parametizer) setDsVarFn() stateFn {
	ch, err := p.peek()
	if err != nil {
		return nil
	}
	if ch >= 'A' && ch <= 'Z' {
		staticVars.Lock()
		staticVars.vars[int(ch-'A')] = p.s.pop()
		staticVars.Unlock()
	} else if ch >= 'a' && ch <= 'z' {
		p.vars[int(ch-'a')] = p.s.pop()
	}
	p.pos++
	return p.scanTextFn
}

func (p *parametizer) getDsVarFn() stateFn {
	ch, err := p.peek()
	if err != nil {
		return nil
	}
	if ch >= 'A' && ch <= 'Z' {
		staticVars.Lock()
		p.s.push(staticVars.vars[int(ch-'A')])
		staticVars.Unlock()
	} else if ch >= 'a' && ch <= 'z' {
		p.s.push(p.vars[int(ch-'a')])
	}
	p.pos++
	return p.scanTextFn
}

func (p *parametizer) pushIntfn() stateFn {
	var ai int
	for {
		ch, err := p.peek()
		if err != nil {
			return nil
		}
		p.pos++
		if ch < '0' || ch > '9' {
			p.s.push(ai)
			return p.scanTextFn
		}
		ai = (ai * 10) + int(ch-'0')
	}
}

func (p *parametizer) scanThenFn() stateFn {
	p.pos++
	if p.s.popBool() {
		return p.scanTextFn
	}
	p.skipElse = false
	return p.skipTextFn
}

func (p *parametizer) skipTextFn() stateFn {
	for {
		ch, err := p.peek()
		if err != nil {
			return nil
		}
		p.pos++
		if ch == '%' {
			break
		}
	}
	if p.skipElse {
		return p.skipElseFn
	}
	return p.skipThenFn
}

func (p *parametizer) skipThenFn() stateFn {
	ch, err := p.peek()
	if err != nil {
		return nil
	}
	p.pos++
	switch ch {
	case ';':
		if p.nest == 0 {
			return p.scanTextFn
		}
		p.nest--
	case '?':
		p.nest++
	case 'e':
		if p.nest == 0 {
			return p.scanTextFn
		}
	}
	return p.skipTextFn
}

func (p *parametizer) skipElseFn() stateFn {
	ch, err := p.peek()
	if err != nil {
		return nil
	}
	p.pos++
	switch ch {
	case ';':
		if p.nest == 0 {
			return p.scanTextFn
		}
		p.nest--
	case '?':
		p.nest++
	}
	return p.skipTextFn
}

// termcapParamCount returns the count of the parameters that z takes in the
// form of termcap, as _nc_tparm_analyze in ncurses/tinfo/lib_tparm.c does. In
// that form a code such as %d takes the next parameter, and there is no %p. The
// count is 0 for a string with %p, and at most 2.
func termcapParamCount(z []byte) int {
	// level is the count of the values on the stack, less 1
	level, count := -1, 0
	bump := func() {
		if level < 0 && count < 2 {
			count++
		}
	}
	for i := 0; i < len(z); i++ {
		if z[i] != '%' {
			continue
		}
		i = skipFormat(z, i+1)
		if i >= len(z) {
			break
		}
		switch z[i] {
		case 'p':
			if i++; i < len(z) && z[i] >= '1' && z[i] <= '9' {
				return 0
			}
			level++
		case 'd', 'o', 'x', 'X', 'c':
			bump()
			level--
		case 'l', 's', '!', '~':
			bump()
		case '+', '-', '*', '/', 'm', 'A', 'O', '&', '|', '^', '=', '<', '>':
			bump()
			level--
		case 'P':
			i++
		case 'g':
			level++
			i++
		case '\'':
			level++
			i += 2
		case '{':
			level++
		}
	}
	return count
}

// skipFormat returns the place of the first byte from i on that is not part of
// a format such as %:-5d.
func skipFormat(z []byte, i int) int {
	var minus bool
	for ; i < len(z); i++ {
		switch c := z[i]; {
		case c == ':':
			minus = true
		case c == '#', c == ' ', c == '.', isDigit(c), c == '-' && minus:
		default:
			return i
		}
	}
	return i
}

// ResetStaticVars sets the static variables A to Z of Printf to 0. A string
// sets one with %PA and reads it with %gA, and it keeps its value until another
// string sets it. A program such as tic resets them before it checks an entry.
func ResetStaticVars() {
	staticVars.Lock()
	defer staticVars.Unlock()
	staticVars.vars = [26]any{}
}

// Printf evaluates a parameterized terminfo value z, interpolating params, as
// tparm in ncurses does. A parameter is a string, or a number of the type int,
// int32 or byte. A bool counts as 1 or 0, and any other type as 0.
//
// A string with no %p can have the form of termcap, such as "\x1b[%i%d;%dH".
// There, each code takes the next of the first two parameters.
func Printf(z []byte, params ...any) string {
	p := newParametizer(z)
	defer p.reset()
	// make sure we always have 9 parameters -- makes it easier
	// later to skip checks and its faster
	for i := 0; i < len(p.params) && i < len(params); i++ {
		p.params[i] = params[i]
	}
	if len(params) != 0 {
		p.termcap = termcapParamCount(z)
		for i := p.termcap - 1; i >= 0; i-- {
			p.s.push(p.params[i])
		}
	}
	return p.exec()
}

// Fprintf evaluates a parameterized terminfo value z, interpolating params and
// writing to w.
func Fprintf(w io.Writer, z []byte, params ...any) {
	_, _ = io.WriteString(w, Printf(z, params...))
}
