// Package report writes what pravo reports where GitHub renders it: the comment of a
// plan on a pull request, the summary of a job, and the issue of a drift or of a
// discovery. Every report is built from the same few parts, so that they read alike:
// a heading that says the outcome, a small line of who and when, a box for a verdict
// that needs a person, the changes as rows in the colours of a diff, a graph of how
// the changes connect, and a table of the other facts.
//
// A report names resources, actions and attributes, and never a value: the readers
// of a pull request are not always the readers of the state.
package report

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/pravo-systems/pravo/internal/engine"
)

// Limit is the most bytes a report has. GitHub refuses a comment of more than 65536
// characters; the rest is left for what a workflow adds.
const Limit = 60000

// The kinds of box that GitHub draws for a quoted block that begins with "[!KIND]".
const (
	boxNote      = "NOTE"
	boxImportant = "IMPORTANT"
	boxWarning   = "WARNING"
	boxCaution   = "CAUTION"
)

// Code writes a name as inline code.
func Code(s string) string {
	s = strings.NewReplacer("`", "'", "\n", " ").Replace(engine.PlainText(s))
	return "`" + s + "`"
}

// noMention is an "@" that GitHub does not read as the start of a mention: an empty
// element parts it from the name. A character reference for the "@" does not do it, and
// neither does a space of no width, which GitHub drops before it looks for mentions.
const noMention = "@<span></span>"

// Line is text from outside as one line of Markdown. It cannot open an HTML tag, a link
// or an image, and it cannot mention anybody: the author of the words (a reason that
// holds the title of a pull request) is not the author of the report.
func Line(s string) string {
	return plain(strings.TrimSpace(engine.PlainText(s)))
}

// plain takes from text the characters that Markdown reads as something else. The
// backslash is one of them: before a bracket it would undo the escape of the bracket. So is
// the ampersand, which begins a character reference: one can stand for an "@" or a bracket.
func plain(s string) string {
	return strings.NewReplacer("\\", "\\\\", "&", "&amp;", "|", "\\|", "\n", " ", "\r", "", "<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]",
		"@", noMention, "*", "\\*", "_", "\\_", "`", "'", "#", "\\#", "~", "\\~").Replace(s)
}

// cell is text from outside inside an HTML table, where Markdown is not read.
func cell(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "@", noMention).Replace(strings.TrimSpace(engine.PlainText(s)))
}

// cellCode is a name as code inside an HTML table.
func cellCode(s string) string {
	return "<code>" + strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(strings.TrimSpace(engine.PlainText(s))) + "</code>"
}

func cellCodes(names []string, most int) string {
	var parts []string
	for i, n := range names {
		if i == most {
			parts = append(parts, fmt.Sprintf("and %d more", len(names)-most))
			break
		}
		parts = append(parts, cellCode(n))
	}
	return strings.Join(parts, " ")
}

// box writes a quoted block that GitHub draws as a coloured box. The body is Markdown,
// and may have several lines.
func box(b *strings.Builder, kind, body string) {
	fmt.Fprintf(b, "\n> [!%s]\n", kind)
	for _, l := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		if l == "" {
			b.WriteString(">\n")
			continue
		}
		b.WriteString("> " + l + "\n")
	}
}

// Note writes a line that a command prints, "Label: text" with commands indented below
// it, for a report: the label in bold and the commands as a block of shell.
func Note(line string) string {
	head, rest, _ := strings.Cut(line, "\n")
	var b strings.Builder
	if label, text, ok := strings.Cut(head, ": "); ok && label != "" && !strings.Contains(label, " ") {
		fmt.Fprintf(&b, "**%s:** %s", Line(label), Line(text))
	} else {
		b.WriteString(Line(head))
	}
	var cmds []string
	for _, l := range strings.Split(rest, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			cmds = append(cmds, strings.ReplaceAll(engine.PlainText(t), "`", "'"))
		}
	}
	if len(cmds) > 0 {
		fmt.Fprintf(&b, "\n\n```sh\n%s\n```", strings.Join(cmds, "\n"))
	}
	return b.String()
}

// fact is one row of the table of facts: a label and HTML.
type fact struct{ label, html string }

// facts writes the table of facts. It is HTML, since a Markdown table needs a header.
func facts(b *strings.Builder, rows []fact) {
	if len(rows) == 0 {
		return
	}
	b.WriteString("\n<table>\n")
	for _, r := range rows {
		fmt.Fprintf(b, "<tr><td><b>%s</b></td><td>%s</td></tr>\n", r.label, r.html)
	}
	b.WriteString("</table>\n")
}

// small writes a line of small print: who, why and when.
func small(b *strings.Builder, parts []string) {
	if len(parts) > 0 {
		fmt.Fprintf(b, "\n<sub>%s</sub>\n", strings.Join(parts, " · "))
	}
}

// shell writes commands as a block that GitHub gives a button to copy.
func shell(b *strings.Builder, cmds ...string) {
	b.WriteString("\n```sh\n")
	for _, c := range cmds {
		b.WriteString(strings.ReplaceAll(engine.PlainText(c), "`", "'") + "\n")
	}
	b.WriteString("```\n")
}

// A row is one line of a block of changes. GitHub colours a block of the language
// "diff" by the first character of each line, which is what a mark is: green for an
// addition, red for a removal, orange for a change and grey for a line that changes
// no object.
type row struct {
	mark                 byte
	addr, typ, verb, why string
}

const (
	markAdd    = '+'
	markRemove = '-'
	markChange = '!'
	markQuiet  = '#'
	markPlain  = ' '
)

// The widest an address and a type are written in a row, and the most rows a block
// shows before it folds the rest away.
const (
	maxAddr   = 56
	maxType   = 32
	maxWhy    = 72
	rowsShown = 40
)

// rows writes the rows in columns, the first rowsShown in the open and the rest folded
// under a line that counts them. It stops before the report passes budget bytes, and
// says how many rows it left out with the noun given.
func rows(b *strings.Builder, all []row, budget int, noun string) {
	if len(all) == 0 {
		return
	}
	aw, tw, vw := 0, 0, 0
	for _, r := range all {
		aw = max(aw, utf8.RuneCountInString(r.addr))
		tw = max(tw, utf8.RuneCountInString(r.typ))
		vw = max(vw, utf8.RuneCountInString(r.verb))
	}
	aw, tw = min(aw, maxAddr), min(tw, maxType)
	line := func(r row) string {
		l := string(r.mark) + " " + pad(clip(text(r.addr), aw), aw)
		if tw > 0 {
			l += "  " + pad(clip(text(r.typ), tw), tw)
		}
		l += "  " + pad(text(r.verb), vw)
		if r.why != "" {
			l += "  " + clip(text(r.why), maxWhy)
		}
		return strings.TrimRight(l, " ") + "\n"
	}
	budget -= b.Len() + 400 // the fences and the lines that count
	written, folded := 0, false
	b.WriteString("\n```diff\n")
	for i, r := range all {
		l := line(r)
		if budget -= len(l); budget < 0 {
			break
		}
		if i == rowsShown && len(all) > rowsShown+5 {
			fmt.Fprintf(b, "```\n\n<details><summary>%s: %s</summary>\n\n```diff\n", countOf(len(all)-rowsShown, "more "+noun), verbCounts(all[rowsShown:]))
			folded = true
		}
		b.WriteString(l)
		written++
	}
	b.WriteString("```\n")
	if folded {
		b.WriteString("\n</details>\n")
	}
	if written < len(all) {
		fmt.Fprintf(b, "\n%s not listed here.\n", areOf(len(all)-written, "more "+noun))
	}
}

// verbCounts says what the rows do, in their order: "24 update, 176 create".
func verbCounts(list []row) string {
	var verbs []string
	n := map[string]int{}
	for _, r := range list {
		if n[r.verb] == 0 {
			verbs = append(verbs, r.verb)
		}
		n[r.verb]++
	}
	for i, v := range verbs {
		verbs[i] = fmt.Sprintf("%d %s", n[v], v)
	}
	return strings.Join(verbs, ", ")
}

// text is a name inside a block of code: one line, and no character that moves a
// reader's eye from where it is.
func text(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(engine.PlainText(s)), " "), "`", "'")
}

func pad(s string, w int) string {
	if n := utf8.RuneCountInString(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

func clip(s string, w int) string {
	if utf8.RuneCountInString(s) <= w {
		return s
	}
	r := []rune(s)
	return string(r[:w-1]) + "…"
}

// countOf is a number and its noun: "1 change", "3 changes".
func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// areOf is countOf with its verb: "1 more change is", "3 more changes are".
func areOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun + " is"
	}
	return fmt.Sprintf("%d %ss are", n, noun)
}

// names joins names in words: "a", "a and b", "a, b and c".
func names(list []string) string {
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}
