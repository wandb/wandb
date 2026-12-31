package terminfo

// BoolCapName returns the bool capability name.
func BoolCapName(i int) string {
	return boolCapNames[2*i]
}

// BoolCapNameShort returns the short bool capability name.
func BoolCapNameShort(i int) string {
	return boolCapNames[2*i+1]
}

// BoolCapNameTermcap returns the termcap name of the bool capability i, such as
// "am" for auto_right_margin. It returns "" when termcap has no name for it.
func BoolCapNameTermcap(i int) string {
	return boolCapCodes[i]
}

// NumCapName returns the num capability name.
func NumCapName(i int) string {
	return numCapNames[2*i]
}

// NumCapNameShort returns the short num capability name.
func NumCapNameShort(i int) string {
	return numCapNames[2*i+1]
}

// NumCapNameTermcap returns the termcap name of the num capability i, such as
// "co" for columns. It returns "" when termcap has no name for it.
func NumCapNameTermcap(i int) string {
	return numCapCodes[i]
}

// StringCapName returns the string capability name.
func StringCapName(i int) string {
	return stringCapNames[2*i]
}

// StringCapNameShort returns the short string capability name.
func StringCapNameShort(i int) string {
	return stringCapNames[2*i+1]
}

// StringCapNameTermcap returns the termcap name of the string capability i, such as
// "cm" for cursor_address. It returns "" when termcap has no name for it.
func StringCapNameTermcap(i int) string {
	return stringCapCodes[i]
}
