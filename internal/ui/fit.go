package ui

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*m")

// minRoom is the narrowest line worth clipping for: a terminal that is narrower than this
// gets the values whole.
const minRoom = 24

// room is how many columns are left on the line that b is writing: 0 when the width of the
// terminal is not known (a pipe, a file), where nothing is clipped.
func (p *Printer) room(b *strings.Builder) int {
	if p.Width <= 0 {
		return 0
	}
	s := b.String()
	s = ansiRe.ReplaceAllString(s[strings.LastIndex(s, "\n")+1:], "")
	if room := p.Width - 1 - utf8.RuneCountInString(s); room >= minRoom {
		return room
	}
	return 0
}

// fit clips a one-line value that is too long for the rest of the line, so that it does
// not wrap into the lines below. A value of several lines, or one with colour, is left alone.
func (p *Printer) fit(b *strings.Builder, s string) string {
	room := p.room(b)
	if room == 0 || strings.ContainsAny(s, "\n\x1b") {
		return s
	}
	return clipRunes(s, room)
}

// fitPair clips the two sides of a change to share the rest of the line. The side that is
// short stays whole; a long one gives up the rest.
func (p *Printer) fitPair(b *strings.Builder, before, after string) (string, string) {
	room := p.room(b)
	if room == 0 || strings.ContainsAny(before+after, "\n\x1b") {
		return before, after
	}
	bn, an := utf8.RuneCountInString(before), utf8.RuneCountInString(after)
	room -= 3 // the arrow and its spaces
	switch {
	case bn+an <= room:
		return before, after
	case bn <= room/2:
		return before, clipRunes(after, room-bn)
	case an <= room/2:
		return clipRunes(before, room-an), after
	}
	return clipRunes(before, room/2), clipRunes(after, room-room/2)
}
