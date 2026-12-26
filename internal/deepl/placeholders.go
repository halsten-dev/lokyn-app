package deepl

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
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

	escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

// protect returns text as XML with each placeholder in a numbered element, and the
// placeholders.
func protect(text string) (string, []string) {
	var b strings.Builder
	var placeholders []string
	end := 0
	for i, at := range placeholder.FindAllStringIndex(text, -1) {
		b.WriteString(escaper.Replace(text[end:at[0]]))
		found := text[at[0]:at[1]]
		fmt.Fprintf(&b, `<%s id="%d">%s</%[1]s>`, placeholderTag, i, escaper.Replace(found))
		placeholders = append(placeholders, found)
		end = at[1]
	}
	b.WriteString(escaper.Replace(text[end:]))
	return b.String(), placeholders
}

// restore turns a translated text of protect back into plain text. The original
// placeholders are put back, whatever their elements hold by now. Unless each is
// there once, in an order that still works, the error is ErrPlaceholder.
func restore(translated string, placeholders []string) (string, error) {
	d := xml.NewDecoder(strings.NewReader("<r>" + translated + "</r>"))
	d.Strict = false // A lone "&" does no harm.
	d.Entity = xml.HTMLEntity
	var b strings.Builder
	var order []int
	depth := 0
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
				continue
			}
			i := number(token)
			if depth != 2 || i < 0 || i >= len(placeholders) || slices.Contains(order, i) {
				return "", ErrPlaceholder
			}
			b.WriteString(placeholders[i])
			order = append(order, i)
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 1 {
				b.Write(token)
			}
		}
	}
	if len(order) != len(placeholders) || !worksIn(order, placeholders) {
		return "", ErrPlaceholder
	}
	return b.String(), nil
}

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
