package terminfo

import (
	"bytes"
	"encoding/binary"
	"iter"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// maxNameLength is the limit of the length of the names of an entry, as
// MAX_NAME_SIZE in ncurses.
const maxNameLength = 512

// The values that mark a capability with no value in a compiled entry.
const (
	absentCap    = -1
	cancelledCap = -2
	// cancelledBool is cancelledCap in the byte of a bool.
	cancelledBool = 0xfe
)

// Encode returns the compiled form of ti, which Decode reads. For an entry of
// DecodeSource, it is the file that "tic -x" of ncurses writes.
//
// A number takes 16 bits, or 32 bits when one of the numbers needs that. As tic
// does, Encode writes a cancelled bool capability as an absent one, but keeps
// the mark of a cancelled extended one. It writes no extended capability when
// all of them are absent or cancelled bools. In a string, it writes the number
// of a printable character, such as %{65}, as that character, %'A'.
//
// The maps of names, such as ExtNumNames, say which extended capabilities there
// are, and Encode writes them in the order of their index. It returns
// ErrInvalidNames when a name is empty, too long or missing,
// ErrInvalidStringTable when a string holds a zero byte, ErrInvalidNumber when
// a number does not fit in 32 bits, and ErrInvalidFileSize when the result is
// too large for Decode.
func (ti *Terminfo) Encode() ([]byte, error) {
	names := strings.Join(ti.Names, "|")
	if names == "" || len(names) > maxNameLength || strings.IndexByte(names, 0) != -1 {
		return nil, ErrInvalidNames
	}
	caps, err := ti.capData()
	if err != nil {
		return nil, err
	}
	ext, err := ti.extData()
	if err != nil {
		return nil, err
	}
	width, err := numWidth(caps.nums, ext.nums)
	if err != nil {
		return nil, err
	}
	head := magic
	if width == 32 {
		head = magicExtended
	}
	buf := appendInts(nil, 16, head, len(names)+1, len(caps.bools), len(caps.nums), len(caps.offsets), len(caps.table))
	buf = append(append(buf, names...), 0)
	buf = caps.append(buf, width)
	if ext.values {
		buf = appendInts(align(buf), 16,
			len(ext.bools), len(ext.nums), len(ti.ExtStringNames), ext.used, len(ext.table))
		buf = ext.append(buf, width)
	}
	if len(buf) >= maxFileLength {
		return nil, ErrInvalidFileSize
	}
	return buf, nil
}

// capData is the values of an entry in the form of a compiled one.
type capData struct {
	bools []byte
	nums  []int
	// offsets holds the place of each string in table, or a mark.
	offsets []int
	table   []byte
	// used is the count of the offsets that are no mark.
	used int
	// values says that a capability has a value, or is a cancelled num or
	// string.
	values bool
}

// capData returns the capabilities of ti that are not extended ones, up to the
// last one of each type that has a value.
func (ti *Terminfo) capData() (*capData, error) {
	d := new(capData)
	for i := range CapCountBool {
		if ti.Bools[i] {
			d.bools = append(d.bools, make([]byte, i+1-len(d.bools))...)
			d.bools[i] = 1
		}
	}
	for i := range CapCountNum {
		d.nums = append(d.nums, markedNum(ti.Num(i), ti.NumsM[i]))
	}
	d.nums = trimAbsent(d.nums)
	for i := range CapCountString {
		s := ti.Strings[i]
		if i == AcsChars {
			s = ti.acsChars()
		}
		if err := d.addString(shortenNumbers(s), ti.StringsM[i]); err != nil {
			return nil, err
		}
	}
	d.offsets = trimAbsent(d.offsets)
	return d, nil
}

// extData returns the extended capabilities of ti. The offsets and the table
// hold the strings, and then the names of the bools, the nums and the strings.
func (ti *Terminfo) extData() (*capData, error) {
	boolKeys, err := extKeys(ti.ExtBoolNames, maps.Keys(ti.ExtBools), maps.Keys(ti.ExtBoolsM))
	if err != nil {
		return nil, err
	}
	numKeys, err := extKeys(ti.ExtNumNames, maps.Keys(ti.ExtNums))
	if err != nil {
		return nil, err
	}
	strKeys, err := extKeys(ti.ExtStringNames, maps.Keys(ti.ExtStrings), maps.Keys(ti.ExtStringsM))
	if err != nil {
		return nil, err
	}
	d, names := new(capData), new(capData)
	for _, i := range boolKeys {
		var b byte
		switch {
		case ti.ExtBoolsM[i]:
			b = cancelledBool
		case ti.ExtBools[i]:
			b, d.values = 1, true
		}
		d.bools = append(d.bools, b)
		if err := names.addString(ti.ExtBoolNames[i], false); err != nil {
			return nil, err
		}
	}
	for _, i := range numKeys {
		n := absentCap
		if v, ok := ti.ExtNums[i]; ok {
			n = markedNum(v, false)
		}
		d.nums = append(d.nums, n)
		d.values = d.values || n != absentCap
		if err := names.addString(ti.ExtNumNames[i], false); err != nil {
			return nil, err
		}
	}
	for _, i := range strKeys {
		if err := d.addString(ti.ExtStrings[i], ti.ExtStringsM[i]); err != nil {
			return nil, err
		}
		d.values = d.values || d.offsets[len(d.offsets)-1] != absentCap
		if err := names.addString(ti.ExtStringNames[i], false); err != nil {
			return nil, err
		}
	}
	// the offset of a name counts from the first name
	d.offsets = append(d.offsets, names.offsets...)
	d.table = append(d.table, names.table...)
	d.used += names.used
	return d, nil
}

// addString adds the string s, which is absent when it is nil.
func (d *capData) addString(s []byte, cancelled bool) error {
	switch {
	case cancelled:
		d.offsets = append(d.offsets, cancelledCap)
	case s == nil:
		d.offsets = append(d.offsets, absentCap)
	case bytes.IndexByte(s, 0) != -1:
		return ErrInvalidStringTable
	default:
		d.offsets = append(d.offsets, len(d.table))
		d.table = append(append(d.table, s...), 0)
		d.used++
	}
	return nil
}

// append adds the values of d to buf, with width bits for each number.
func (d *capData) append(buf []byte, width int) []byte {
	buf = align(append(buf, d.bools...))
	buf = appendInts(buf, width, d.nums...)
	buf = appendInts(buf, 16, d.offsets...)
	return append(buf, d.table...)
}

// extKeys returns the indexes in names in order. It returns ErrInvalidNames
// when a name is empty, or when one of the values has no name.
func extKeys(names map[int][]byte, values ...iter.Seq[int]) ([]int, error) {
	for _, seq := range values {
		for i := range seq {
			if len(names[i]) == 0 {
				return nil, ErrInvalidNames
			}
		}
	}
	keys := slices.Sorted(maps.Keys(names))
	for _, i := range keys {
		if len(names[i]) == 0 {
			return nil, ErrInvalidNames
		}
	}
	return keys, nil
}

// numWidth returns the count of the bits that each number needs.
func numWidth(lists ...[]int) (int, error) {
	width := 16
	for _, n := range slices.Concat(lists...) {
		switch {
		case n > math.MaxInt32:
			return 0, ErrInvalidNumber
		case n > math.MaxInt16:
			width = 32
		}
	}
	return width, nil
}

// markedNum returns the value of the num capability n in a compiled entry.
func markedNum(n int, cancelled bool) int {
	switch {
	case cancelled, n == cancelledCap:
		return cancelledCap
	case n < 0:
		return absentCap
	}
	return n
}

// trimAbsent returns v without the absent values at the end.
func trimAbsent(v []int) []int {
	for len(v) != 0 && v[len(v)-1] == absentCap {
		v = v[:len(v)-1]
	}
	return v
}

// align adds a zero byte to buf when its length is odd.
func align(buf []byte) []byte {
	if len(buf)%2 != 0 {
		buf = append(buf, 0)
	}
	return buf
}

// appendInts adds each number of v to buf, with width bits.
func appendInts(buf []byte, width int, v ...int) []byte {
	for _, n := range v {
		if width == 32 {
			buf = binary.LittleEndian.AppendUint32(buf, uint32(n)) //nolint:gosec // numWidth checked the range, and a mark is negative
		} else {
			buf = binary.LittleEndian.AppendUint16(buf, uint16(n)) //nolint:gosec // as above, and Encode checks the length of the result
		}
	}
	return buf
}

// acsChars returns acs_chars in the order of the entry that ti comes from. It
// returns the sorted value when a caller changed it.
func (ti *Terminfo) acsChars() []byte {
	if s := ti.Strings[AcsChars]; !bytes.Equal(s, canonicalizeAscChars(ti.acs)) || s == nil {
		return s
	}
	return ti.acs
}

// shortenNumbers writes the number of a printable character in s, such as
// %{65}, as that character, %'A', as write_it in progs/tic.c of ncurses does.
func shortenNumbers(s []byte) []byte {
	if !bytes.Contains(s, []byte("%{")) {
		return s
	}
	r := make([]byte, 0, len(s))
	for len(s) != 0 {
		if s[0] == '\\' && len(s) > 1 {
			r, s = append(r, s[:2]...), s[2:]
			continue
		}
		if num, ok := bytes.CutPrefix(s, []byte("%{")); ok {
			num, rest, closed := bytes.Cut(num, []byte{'}'})
			// Printf reads a number that starts with 0 as a decimal one
			n, err := strconv.ParseUint(string(num), 10, 8)
			if closed && err == nil && num[0] != '0' && n >= ' ' && n < 0x7f && n != '\\' {
				r, s = append(r, '%', '\'', byte(n), '\''), rest
				continue
			}
		}
		r, s = append(r, s[0]), s[1:]
	}
	return r
}
