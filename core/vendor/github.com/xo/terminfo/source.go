package terminfo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"os"
	"slices"
	"strings"
)

const (
	// maxSourceLength is the limit of the size of a source file. The largest
	// one known, that of NetBSD, is about 1.2 MB.
	maxSourceLength = 16 << 20
	// maxUses is the limit of the count of the entries that one entry
	// includes, as HARD_MAX_USES in ncurses.
	maxUses = 40
	// maxUseDepth is the limit of the depth of the entries that include each
	// other.
	maxUseDepth = 64
)

// The separators of the capabilities in the two forms of a source file.
const (
	terminfoSep = ','
	termcapSep  = ':'
)

// OpenSource reads the entry name from a file that holds terminal
// descriptions as text. The file can hold the source form of terminfo(5), as
// /usr/share/misc/terminfo of NetBSD does, or that of termcap(5), as
// /usr/share/misc/termcap of FreeBSD does. OpenSource converts an entry as tic
// in ncurses does. It returns ErrFileNotFound when there is no such file, or
// when the file does not hold the entry.
//
// OpenSource adds the entry to the cache of Load, so a caller must not change
// the returned value, as for Load.
func OpenSource(file, name string) (*Terminfo, error) {
	if name == "" {
		// before the file, which can be a missing one
		return nil, ErrEmptyTermName
	}
	buf, err := readSource(file)
	if err != nil {
		return nil, err
	}
	ti, err := DecodeSource(buf, name)
	if err != nil {
		return nil, fmt.Errorf("reading %s from %s: %w", name, file, err)
	}
	ti.File = file
	addToCache(ti)
	return ti, nil
}

// readSource reads a source file, up to maxSourceLength.
func readSource(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrFileNotFound
		}
		return nil, fmt.Errorf("opening source: %w", err)
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, maxSourceLength+1))
	if err != nil {
		return nil, fmt.Errorf("reading source: %w", err)
	}
	if len(buf) > maxSourceLength {
		return nil, ErrInvalidFileSize
	}
	return buf, nil
}

// DecodeSource decodes the entry name from buf, which holds the contents of a
// file that OpenSource reads. It returns ErrFileNotFound when buf does not hold
// the entry.
//
// As Decode does, DecodeSource leaves the cache of Load alone. The returned
// value holds no part of buf, so a caller can change buf afterwards.
func DecodeSource(buf []byte, name string) (*Terminfo, error) {
	if name == "" {
		return nil, ErrEmptyTermName
	}
	if len(buf) > maxSourceLength {
		return nil, ErrInvalidFileSize
	}
	return newSource(buf).Decode(name)
}

// Source holds the text of a file of terminal descriptions, which OpenSource
// also reads. Use it to go over all entries of a file, or to decode more than
// one of them. Only one goroutine at a time can use a Source.
type Source struct {
	// Lookup returns the entry name from another place, for a "use" or "tc"
	// capability that names an entry that is not in the text. It is also for
	// an entry that includes its own name, which stands for another entry of
	// that name. Load is such a function. When Lookup is nil, or when it
	// returns an error, there is no such entry. Set it before the first call
	// of Decode or DecodeEntry.
	Lookup func(name string) (*Terminfo, error)

	entries []sourceText
	// index holds the place in entries of each name.
	index map[string]int
	// done holds each entry that is decoded, with the entries that it
	// includes. A nil value marks an entry that is not finished yet.
	done map[int]*sourceEntry
	// outside holds each entry of Lookup.
	outside map[string]*sourceEntry
}

// sourceText is the text of one entry.
type sourceText struct {
	text []byte
	// line is the number of its first line in the file.
	line int
}

// SourceEntry describes one entry of a Source, without the entries that it
// includes. Source.Decode gives its capabilities.
type SourceEntry struct {
	// Names are the names of the entry. The last one is the description of
	// the terminal, when there is more than one.
	Names []string
	// Line is the number of the first line of the entry. The first line of
	// a file is 1.
	Line int
	// Uses are the entries to include, in the order of the text. An entry of
	// that name can be missing from the Source.
	Uses []SourceUse
	// Errors are the faults in the text, in the order of the text.
	Errors []SourceError
}

// SourceUse is a "use" or "tc" capability, which includes another entry.
type SourceUse struct {
	// Name is the name of the entry to include.
	Name string
	// Line is the number of the line of the capability.
	Line int
}

// SourceError is a fault in the text of an entry. The rest of the entry stays
// valid, and Source.Decode skips the part at fault or makes the best of it, as
// tic does.
type SourceError struct {
	// Line is the number of the line of the fault. For a capability of more
	// than one line, it can be the last of them.
	Line int
	// Name is the name of the capability at fault, or "" when the text is no
	// capability. For ErrInvalidNames, it is the name of the terminal.
	Name string
	// Err says what the fault is. It is one of the errors of this package:
	// ErrInvalidNames, ErrInvalidCharacter, ErrInvalidEscape,
	// ErrInvalidNumber, ErrInvalidType, ErrInvalidUse, ErrMissingBackslash
	// or ErrMissingSeparator.
	Err error
}

// Error satisfies the error interface.
func (f SourceError) Error() string {
	if f.Name == "" {
		return fmt.Sprintf("line %d: %v", f.Line, f.Err)
	}
	return fmt.Sprintf("line %d: %s: %v", f.Line, f.Name, f.Err)
}

// Unwrap returns f.Err.
func (f SourceError) Unwrap() error {
	return f.Err
}

// NewSource finds the entries in buf, which holds the contents of a file that
// OpenSource reads. The Source keeps buf, so a caller must not change buf while
// the Source is in use. NewSource returns ErrInvalidFileSize when buf is too
// large.
func NewSource(buf []byte) (*Source, error) {
	if len(buf) > maxSourceLength {
		return nil, ErrInvalidFileSize
	}
	return newSource(buf), nil
}

// newSource is NewSource for a buffer that is not too large. When two entries
// have the same name, the first one wins.
func newSource(buf []byte) *Source {
	s := &Source{
		index:   make(map[string]int),
		done:    make(map[int]*sourceEntry),
		outside: make(map[string]*sourceEntry),
	}
	start, startLine := -1, 0
	add := func(end int) {
		if start == -1 {
			return
		}
		text := buf[start:end]
		names, _ := newScanner(text).names()
		for name := range strings.SplitSeq(names, "|") {
			if _, ok := s.index[name]; !ok {
				s.index[name] = len(s.entries)
			}
		}
		s.entries = append(s.entries, sourceText{text, startLine})
	}
	for pos, line := 0, 1; pos < len(buf); line++ {
		// an entry starts at a name in the first column
		if c := buf[pos]; c != '#' && isNameStart(c) {
			add(pos)
			start, startLine = pos, line
		}
		i := bytes.IndexByte(buf[pos:], '\n')
		if i == -1 {
			break
		}
		pos += i + 1
	}
	add(len(buf))
	return s
}

// Entries goes over the entries in the order of the text. It gives each entry,
// also one with the names of an earlier entry, which only DecodeEntry reaches.
// Text before the first entry belongs to none.
func (s *Source) Entries() iter.Seq[SourceEntry] {
	return func(yield func(SourceEntry) bool) {
		for _, t := range s.entries {
			e := parseEntry(t)
			if !yield(SourceEntry{
				Names:  strings.Split(e.names, "|"),
				Line:   t.line,
				Uses:   e.uses,
				Errors: e.faults,
			}) {
				return
			}
		}
	}
}

// Decode decodes the entry name, as DecodeSource does. When two entries have
// the same name, it decodes the first one. It returns ErrFileNotFound when the
// text does not hold the entry, and does not ask Lookup for it.
func (s *Source) Decode(name string) (*Terminfo, error) {
	if name == "" {
		return nil, ErrEmptyTermName
	}
	i, ok := s.index[name]
	if !ok {
		return nil, ErrFileNotFound
	}
	return s.decode(i)
}

// DecodeEntry decodes the entry e, which comes from Entries of the same Source.
// It decodes that entry also when an earlier one has the same name.
func (s *Source) DecodeEntry(e SourceEntry) (*Terminfo, error) {
	i, ok := slices.BinarySearchFunc(s.entries, e.Line, func(t sourceText, line int) int {
		return t.line - line
	})
	if !ok {
		return nil, ErrFileNotFound
	}
	return s.decode(i)
}

// decode decodes the entry at the place i.
func (s *Source) decode(i int) (*Terminfo, error) {
	e, err := s.resolve(i, 0)
	if err != nil {
		return nil, err
	}
	return e.terminfo(), nil
}

// resolve parses the entry at the place i, and merges the entries that it
// includes.
func (s *Source) resolve(i, depth int) (*sourceEntry, error) {
	if e, ok := s.done[i]; ok {
		if e == nil || depth+e.height > maxUseDepth {
			// the entry includes itself, or is too deep from here
			return nil, ErrInvalidUse
		}
		return e, nil
	}
	switch {
	case depth > maxUseDepth:
		return nil, ErrInvalidUse
	case len(s.entries[i].text) >= maxSourceEntry:
		return nil, ErrInvalidFileSize
	}
	s.done[i] = nil
	e, err := s.include(i, depth)
	if err != nil {
		// another entry that includes this one can have a lower depth
		delete(s.done, i)
		return nil, err
	}
	s.done[i] = e
	return e, nil
}

// include returns the entry at the place i with the entries that it includes.
func (s *Source) include(i, depth int) (*sourceEntry, error) {
	own := parseEntry(s.entries[i])
	e := own.clone()
	// the last one goes first, so that an earlier one replaces its values
	for _, use := range slices.Backward(own.uses) {
		var from *sourceEntry
		var err error
		if j, ok := s.index[use.Name]; ok && j != i {
			from, err = s.resolve(j, depth+1)
		} else {
			from, err = s.lookup(use.Name)
		}
		if err != nil {
			return nil, fmt.Errorf("including %s: %w", use.Name, err)
		}
		e.merge(from)
		e.height = max(e.height, from.height+1)
	}
	e.merge(own)
	return e, nil
}

// lookup returns the entry name of Lookup.
func (s *Source) lookup(name string) (*sourceEntry, error) {
	if e, ok := s.outside[name]; ok {
		return e, nil
	}
	if s.Lookup == nil {
		return nil, ErrInvalidUse
	}
	ti, err := s.Lookup(name)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrInvalidUse, err)
	case ti == nil:
		return nil, ErrInvalidUse
	}
	e := newSourceEntry(ti)
	s.outside[name] = e
	return e, nil
}

// maxSourceEntry is the limit of the size of the text of one entry. The text
// is longer than the compiled entry, because of its comments and escapes.
const maxSourceEntry = 4 * maxFileLength

// capType is the type of a capability in a source file.
type capType int

const (
	capInvalid capType = iota
	capBool
	capNum
	capString
	// capCancel is a capability that the entry cancels, such as "am@".
	capCancel
)

// extCap is an extended capability, one that has no number of its own.
type extCap struct {
	typ       capType
	cancelled bool
	// absent is set when an included entry cancels the capability. tic keeps
	// the name of such a capability in the compiled entry.
	absent bool
	num    int
	str    []byte
}

// sourceEntry is an entry of a source file.
type sourceEntry struct {
	names string
	// sep is the separator, terminfoSep or termcapSep.
	sep byte
	// bools holds true for a present capability, and false for a cancelled
	// one.
	bools map[int]bool
	// nums holds cancelledCap for a cancelled capability.
	nums map[int]int
	// strs holds nil for a cancelled capability.
	strs map[int][]byte
	exts map[string]extCap
	// uses are the entries to include.
	uses []SourceUse
	// faults are the faults in the text.
	faults []SourceError
	// height is the depth of the entries that this one includes.
	height int
}

// newSourceEntry returns the capabilities of ti, for an entry that includes it.
func newSourceEntry(ti *Terminfo) *sourceEntry {
	e := &sourceEntry{
		bools: make(map[int]bool),
		nums:  make(map[int]int),
		strs:  make(map[int][]byte),
		exts:  make(map[string]extCap),
	}
	for i := range CapCountBool {
		if ti.Bools[i] || ti.BoolsM[i] {
			e.bools[i] = ti.Bools[i]
		}
	}
	for i := range CapCountNum {
		if n := markedNum(ti.Num(i), ti.NumsM[i]); n != absentCap {
			e.nums[i] = n
		}
	}
	for i := range CapCountString {
		s := ti.Strings[i]
		if i == AcsChars {
			s = ti.acsChars()
		}
		if s != nil || ti.StringsM[i] {
			e.strs[i] = bytes.Clone(s)
		}
	}
	for i, name := range ti.ExtBoolNames {
		cancelled := ti.ExtBoolsM[i]
		e.exts[string(name)] = extCap{typ: capBool, cancelled: cancelled, absent: !cancelled && !ti.ExtBools[i]}
	}
	for i, name := range ti.ExtNumNames {
		n, ok := ti.ExtNums[i]
		if !ok {
			n = absentCap
		}
		n = markedNum(n, false)
		e.exts[string(name)] = extCap{typ: capNum, cancelled: n == cancelledCap, absent: n == absentCap, num: n}
	}
	for i, name := range ti.ExtStringNames {
		s, cancelled := ti.ExtStrings[i], ti.ExtStringsM[i]
		e.exts[string(name)] = extCap{typ: capString, cancelled: cancelled, absent: !cancelled && s == nil, str: bytes.Clone(s)}
	}
	return e
}

// clone returns a copy of e.
func (e *sourceEntry) clone() *sourceEntry {
	return &sourceEntry{
		names: e.names,
		sep:   e.sep,
		bools: maps.Clone(e.bools),
		nums:  maps.Clone(e.nums),
		strs:  maps.Clone(e.strs),
		exts:  maps.Clone(e.exts),
	}
}

// merge puts the capabilities of from into e, as _nc_merge_entry in
// ncurses/tinfo/alloc_entry.c does. A capability that e cancels stays
// cancelled. One that from cancels becomes absent.
func (e *sourceEntry) merge(from *sourceEntry) {
	mergeCaps(e.bools, from.bools, func(v bool) bool { return !v })
	mergeCaps(e.nums, from.nums, func(v int) bool { return v == cancelledCap })
	mergeCaps(e.strs, from.strs, func(v []byte) bool { return v == nil })
	for name, v := range from.exts {
		cur, ok := e.exts[name]
		switch {
		case ok && cur.cancelled:
			// a name that e cancels has no type until an included entry gives
			// it one
			if !v.cancelled {
				cur.typ = v.typ
				e.exts[name] = cur
			}
		case v.cancelled:
			e.exts[name] = extCap{typ: v.typ, absent: true, num: absentCap}
		case !ok || !v.absent:
			e.exts[name] = v
		}
	}
}

// mergeCaps puts the values of from into to.
func mergeCaps[K comparable, V any](to, from map[K]V, cancelled func(V) bool) {
	for k, v := range from {
		if cur, ok := to[k]; ok && cancelled(cur) {
			continue
		}
		if cancelled(v) {
			delete(to, k)
		} else {
			to[k] = v
		}
	}
}

// terminfo returns e as a Terminfo, in the form that Decode gives.
func (e *sourceEntry) terminfo() *Terminfo {
	ti := &Terminfo{
		Names:          strings.Split(e.names, "|"),
		Bools:          make(map[int]bool),
		BoolsM:         make(map[int]bool),
		Nums:           maps.Clone(e.nums),
		NumsM:          make(map[int]bool),
		Strings:        make(map[int][]byte),
		StringsM:       make(map[int]bool),
		ExtBools:       make(map[int]bool),
		ExtBoolsM:      make(map[int]bool),
		ExtBoolNames:   make(map[int][]byte),
		ExtNums:        make(map[int]int),
		ExtNumNames:    make(map[int][]byte),
		ExtStrings:     make(map[int][]byte),
		ExtStringsM:    make(map[int]bool),
		ExtStringNames: make(map[int][]byte),
	}
	for i, v := range e.bools {
		if v {
			ti.Bools[i] = true
		} else {
			ti.BoolsM[i] = true
		}
	}
	for i, v := range e.nums {
		if v == cancelledCap {
			ti.NumsM[i] = true
		}
	}
	for i, v := range e.strs {
		switch {
		case v == nil:
			ti.StringsM[i] = true
		case i == AcsChars:
			ti.Strings[i], ti.acs = canonicalizeAscChars(v), v
		default:
			ti.Strings[i] = v
		}
	}
	for _, name := range slices.Sorted(maps.Keys(e.exts)) {
		switch v := e.exts[name]; v.typ {
		case capBool:
			i := len(ti.ExtBoolNames)
			ti.ExtBools[i], ti.ExtBoolNames[i] = !v.cancelled && !v.absent, []byte(name)
			if v.cancelled {
				ti.ExtBoolsM[i] = true
			}
		case capNum:
			i := len(ti.ExtNumNames)
			ti.ExtNums[i], ti.ExtNumNames[i] = v.num, []byte(name)
		case capString:
			i := len(ti.ExtStringNames)
			ti.ExtStringNames[i] = []byte(name)
			switch {
			case v.cancelled:
				ti.ExtStringsM[i] = true
			case !v.absent:
				ti.ExtStrings[i] = v.str
			}
		case capInvalid, capCancel:
			// no extended capability has one of these types
		}
	}
	return ti
}

// parseEntry parses one entry, as _nc_parse_entry in
// ncurses/tinfo/parse_entry.c does. It skips a capability that is not valid.
func parseEntry(t sourceText) *sourceEntry {
	sc := newScanner(t.text)
	sc.line = t.line
	names, sep := sc.names()
	sc.checkNames(names)
	e := &sourceEntry{
		names: names,
		sep:   sep,
		bools: make(map[int]bool),
		nums:  make(map[int]int),
		strs:  make(map[int][]byte),
		exts:  make(map[string]extCap),
	}
	for {
		tok, ok := sc.token()
		if !ok {
			break
		}
		if tok.name == "use" || tok.name == "tc" {
			if !isUseName(tok.str) || len(e.uses) == maxUses {
				sc.fault(tok.name, ErrInvalidUse)
				continue
			}
			e.uses = append(e.uses, SourceUse{string(tok.str), sc.lineNumber()})
			continue
		}
		if !e.add(tok) {
			sc.fault(tok.name, ErrInvalidType)
		}
	}
	e.faults = sc.faults
	if sep == termcapSep {
		e.finishTermcap()
	} else {
		e.finishTerminfo()
	}
	return e
}

// isUseName reports whether name can be the name of an entry to include, as
// valid_entryname in ncurses/tinfo/parse_entry.c does.
func isUseName(name []byte) bool {
	for i, c := range name {
		if c <= ' ' || c > '~' || strings.IndexByte(`/\|=,:`, c) != -1 || i > 0 && (c == '#' || c == '@') {
			return false
		}
	}
	return len(name) != 0
}

// add adds the capability tok to e. It reports false when the type of tok is
// not that of the capability.
func (e *sourceEntry) add(tok token) bool {
	typ, i, ok := e.lookup(tok)
	switch {
	case !ok:
		e.addExt(tok)
		return true
	case typ == capInvalid:
		// a name to ignore
		return true
	case tok.typ == capBool && typ == capString:
		// a string with no "=" is empty
		tok.str = []byte{}
	case tok.typ != capCancel && tok.typ != typ:
		// the scanner has a fault for text with no type
		return tok.typ == capInvalid
	}
	switch cancel := tok.typ == capCancel; typ {
	case capBool:
		e.bools[i] = !cancel
	case capNum:
		e.nums[i] = tok.num
	case capString:
		switch {
		case cancel:
			e.strs[i] = nil
		case e.sep == termcapSep:
			e.strs[i] = convertTermcap(tok.str, stringCapKinds[i])
		default:
			e.strs[i] = tok.str
		}
	case capInvalid, capCancel:
		// lookup gives neither of these
	}
	return true
}

// addExt adds the extended capability tok to e.
func (e *sourceEntry) addExt(tok token) {
	switch tok.typ {
	case capInvalid:
		// text that is not a capability
	case capCancel:
		// the type is that of the value that it cancels, when there is one
		typ := capString
		if v, ok := e.exts[tok.name]; ok {
			typ = v.typ
		}
		e.exts[tok.name] = extCap{typ: typ, cancelled: true, num: cancelledCap}
	case capBool, capNum, capString:
		if e.sep == termcapSep && tok.typ == capString {
			tok.str = convertTermcap(tok.str, termcapPadding)
		}
		e.exts[tok.name] = extCap{typ: tok.typ, num: tok.num, str: tok.str}
	}
}

// capRef is the type and the index of a capability.
type capRef struct {
	typ capType
	i   int
}

// lookup returns the type and the index of the capability tok. The type is
// capInvalid when the name is one to ignore. It reports false when the
// capability is an extended one.
func (e *sourceEntry) lookup(tok token) (capType, int, bool) {
	index, aliases, name := terminfoIndex(), infoAliases, tok.name
	if e.sep == termcapSep {
		// ncurses compares two characters of a termcap name
		name = name[:min(len(name), 2)]
		index, aliases = termcapIndex(), capAliases
		// two names have two meanings each, and the type tells them apart
		switch {
		case tok.name == "ma" && (tok.typ == capNum || tok.typ == capCancel):
			return capNum, MaxAttributes, true
		case tok.name == "MT" && tok.typ == capString:
			return capString, SetTbMargin, true
		}
	}
	ref, ok := index[name]
	if !ok {
		alias, isAlias := aliases[tok.name]
		if isAlias && alias == "" {
			return capInvalid, 0, true
		}
		ref, ok = index[alias]
	}
	return ref.typ, ref.i, ok
}

// finishTerminfo adds what an entry in the form of terminfo leaves out, as
// postprocess_terminfo in ncurses/tinfo/parse_entry.c does. It converts the
// box characters of AIX.
func (e *sourceEntry) finishTerminfo() {
	box := e.strs[BoxChars1]
	if len(box) == 0 {
		return
	}
	acs := slices.Clone(e.strs[AcsChars])
	const codes = "lqkxjmwuvtn"
	for i := range min(len(box), len(codes)) {
		acs = append(acs, codes[i], box[i])
	}
	e.strs[AcsChars] = acs
	delete(e.strs, BoxChars1)
}
