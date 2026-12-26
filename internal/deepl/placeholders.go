package deepl

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// placeholderTag is the XML element whose content DeepL leaves alone.
const placeholderTag = "x"

var (
	// placeholder matches template actions and the verbs of fmt. The space flag is
	// left out: "50% of users" has no verb.
	placeholder = regexp.MustCompile(`(?s)\{\{.*?\}\}|%%|` +
		`%[-+#0]*(?:\[\d+\])?(?:\d+|\*)?(?:\.(?:\[\d+\])?(?:\d+|\*)?)?(?:\[\d+\])?[vTtbcdoOqxXUeEfFgGspw]`)
	plainField  = regexp.MustCompile(`^\{\{-?\s*\.[\w.]*\s*-?\}\}$`)
	indexedVerb = regexp.MustCompile(`^%[-+#0]*\[\d+\][a-zA-Z]$`)

	lineEnding = regexp.MustCompile(`\r\n|\r|\n`)

	escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

// original holds what a translation must not change.
type original struct {
	placeholders []string
	// lineEndings holds those outside of placeholders. XML turns each into "\n".
	lineEndings []string
}

// protect returns text as XML with each placeholder in a numbered element, and what
// restore needs.
func protect(text string) (string, original) {
	var b strings.Builder
	var o original
	plain := func(s string) {
		o.lineEndings = append(o.lineEndings, lineEnding.FindAllString(s, -1)...)
		b.WriteString(escaper.Replace(unixLines(s)))
	}
	end := 0
	for i, at := range placeholder.FindAllStringIndex(text, -1) {
		plain(text[end:at[0]])
		found := text[at[0]:at[1]]
		fmt.Fprintf(&b, `<%s id="%d">%s</%[1]s>`, placeholderTag, i, escaper.Replace(found))
		o.placeholders = append(o.placeholders, found)
		end = at[1]
	}
	plain(text[end:])
	return b.String(), o
}

func unixLines(s string) string { return lineEnding.ReplaceAllString(s, "\n") }

// withLineEndings puts the line endings back, in turn. If there are more lines than
// before, the last one serves for the others.
func (o original) withLineEndings(s string, next *int) string {
	if len(o.lineEndings) == 0 {
		return unixLines(s)
	}
	return lineEnding.ReplaceAllStringFunc(s, func(string) string {
		ending := o.lineEndings[min(*next, len(o.lineEndings)-1)]
		*next++
		return ending
	})
}

// validXML reports whether XML can hold the characters of a text.
func validXML(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF
	})
}

// restore turns a translated text of protect back into plain text. Unless each
// placeholder is there once, alone in its element or left out of it, and in an order
// that still works, the error is ErrPlaceholder. So it is for anything else that
// protect does not write, since words could be lost with it.
func (o original) restore(translated string) (string, error) {
	d := xml.NewDecoder(strings.NewReader("<r>" + translated + "</r>"))
	d.Entity = xml.HTMLEntity
	var b, inside strings.Builder
	var order []int
	depth, roots, lines := 0, 0, 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w (%v)", ErrPlaceholder, err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			if depth++; depth == 1 {
				if roots++; roots > 1 {
					return "", ErrPlaceholder
				}
				continue
			}
			i := number(token)
			if depth != 2 || i < 0 || i >= len(o.placeholders) || slices.Contains(order, i) {
				return "", ErrPlaceholder
			}
			order = append(order, i)
			inside.Reset()
		case xml.EndElement:
			if depth--; depth == 1 {
				found := o.placeholders[order[len(order)-1]]
				if content := withoutSpace(inside.String()); content != "" && !strings.EqualFold(content, withoutSpace(found)) {
					return "", ErrPlaceholder
				}
				b.WriteString(found)
			}
		case xml.CharData:
			switch depth {
			case 1:
				b.WriteString(o.withLineEndings(string(token), &lines))
			case 2:
				inside.Write(token)
			default:
				return "", ErrPlaceholder
			}
		default:
			return "", ErrPlaceholder
		}
	}
	if len(order) != len(o.placeholders) || !worksIn(order, o.placeholders) {
		return "", ErrPlaceholder
	}
	return b.String(), nil
}

func withoutSpace(s string) string { return strings.Join(strings.Fields(s), "") }

// number returns which placeholder an element stands for, or -1.
func number(e xml.StartElement) int {
	if e.Name.Local == placeholderTag {
		for _, attribute := range e.Attr {
			if i, err := strconv.Atoi(attribute.Value); err == nil && attribute.Name.Local == "id" {
				return i
			}
		}
	}
	return -1
}

// worksIn reports whether placeholders mean the same in another order. Verbs take
// the arguments in turn unless they are numbered, and actions such as {{if}} and
// {{end}} enclose others.
func worksIn(order []int, placeholders []string) bool {
	var verbs, actions []int
	verbsMove, actionsMove := true, true
	for _, i := range order {
		switch p := placeholders[i]; {
		case p == "%%":
		case p[0] == '%':
			verbs = append(verbs, i)
			verbsMove = verbsMove && indexedVerb.MatchString(p)
		default:
			actions = append(actions, i)
			actionsMove = actionsMove && plainField.MatchString(p)
		}
	}
	return (verbsMove || slices.IsSorted(verbs)) && (actionsMove || slices.IsSorted(actions))
}
