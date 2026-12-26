package engine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
)

// These limits keep the time and size of origins in proportion to the source,
// even if it is generated or malformed.
const (
	maxOriginLength       = 500 // In bytes.
	maxOrigins            = 10
	maxFollowedStatements = 100
)

// originVariable is a variable and the statements that give it a value.
type originVariable struct {
	statements []*originStatement
	sorted     bool
	text       string // Of all the statements, once needed.
}

// originStatement is a declaration or an assignment of one variable.
type originStatement struct {
	order int // Its position; only comparable within the same language.
	block *originBlock
	// conditional tells that it can be skipped although its block runs.
	conditional bool

	// read gives the text and the variables that the value is made from. It is
	// called at most once, since most statements are never needed.
	read  func() (string, []*originVariable)
	text  string
	names []*originVariable // Nil elements are names without a known variable.
}

// originBlock is the code from start up to end, in the order of the statements.
type originBlock struct{ start, end int }

func (s *originStatement) load() {
	if s.read != nil {
		s.text, s.names = s.read()
		s.read = nil
	}
}

// originsOf tells where the values of an expression's variables come from. First
// come the variables themselves with all their statements, then the ones that
// those values are made from, and so on, each variable once.
//
// A variable on the way counts only with the statements that can have given it
// the value that is read. This matters for Go's err, which a function assigns
// again and again: a new call above must not send every later link to review.
func originsOf(variables []*originVariable) []string {
	order := slices.Clone(variables)
	statements := make(map[*originVariable][]*originStatement)
	seen := make(map[*originStatement]bool)
	var queue []*originStatement
	for _, variable := range variables {
		all := variable.sortedStatements()
		queue = append(queue, all[:min(len(all), maxFollowedStatements)]...)
	}
	for i := 0; i < len(queue) && i < maxFollowedStatements; i++ {
		queue[i].load()
		for _, variable := range queue[i].names {
			if variable == nil || slices.Contains(variables, variable) {
				continue
			}
			for _, statement := range variable.before(queue[i]) {
				if seen[statement] {
					continue
				}
				seen[statement] = true
				queue = append(queue, statement)
				if len(statements[variable]) == 0 {
					order = append(order, variable)
				}
				statements[variable] = append(statements[variable], statement)
			}
		}
	}
	var origins []string
	for i, variable := range order {
		text := ""
		if i < len(variables) {
			text = variable.allText()
		} else {
			sortStatements(statements[variable])
			text = statementsText(statements[variable])
		}
		if text != "" {
			origins = append(origins, text)
		}
	}
	if len(origins) > maxOrigins {
		rest := shortenOrigin(strings.Join(origins[maxOrigins:], "; "))
		origins = append(origins[:maxOrigins:maxOrigins], rest)
	}
	return origins
}

// before returns the statements that can have given the variable the value that
// the statement at reads: those before it, from the last one that always runs. It
// is about the order in the source, so a loop's later assignments are left out.
func (v *originVariable) before(at *originStatement) []*originStatement {
	all := v.sortedStatements()
	if len(all) == 0 {
		return nil
	}
	end := sort.Search(len(all), func(i int) bool { return all[i].order >= at.order })
	for i := end - 1; i >= 0 && end-i <= maxFollowedStatements; i-- {
		block := all[i].block
		if !all[i].conditional && block.start <= at.order && at.order < block.end {
			return all[i:end]
		}
	}
	// A function can stand above the variables that it uses.
	return all[max(0, end-maxFollowedStatements):max(1, end)]
}

func (v *originVariable) sortedStatements() []*originStatement {
	if !v.sorted {
		sortStatements(v.statements)
		v.sorted = true
	}
	return v.statements
}

func sortStatements(statements []*originStatement) {
	slices.SortFunc(statements, func(a, b *originStatement) int { return cmp.Compare(a.order, b.order) })
}

func (v *originVariable) allText() string {
	if v.text == "" {
		v.text = statementsText(v.sortedStatements())
	}
	return v.text
}

func statementsText(statements []*originStatement) string {
	texts := make([]string, len(statements))
	for i, statement := range statements {
		statement.load()
		texts[i] = statement.text
	}
	return shortenOrigin(strings.Join(texts, "; "))
}

// shortenOrigin limits the text of an origin, which can be a whole table and is
// repeated in every use. The hash makes a change past the limit count.
func shortenOrigin(text string) string {
	if len(text) <= maxOriginLength {
		return text
	}
	hash := sha256.Sum256([]byte(text))
	return strings.ToValidUTF8(text[:maxOriginLength], "") + "… " + hex.EncodeToString(hash[:])
}
