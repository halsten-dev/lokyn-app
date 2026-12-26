package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// codeBlock is a piece of a file with the lines that use an expression.
type codeBlock struct {
	file  string
	first int // The number of the first line.
	lines []string
	used  map[int]bool // By number.
}

// codeText shows every place that uses an expression in one text, so that all can be
// reached by scrolling. Each line has its number, and an arrow if it uses the expression.
// The arrow is made of plain characters, since others are not as wide in every font.
func codeText(snippets []workspace.Snippet, expression string) string {
	blocks := codeBlocks(snippets, 1+strings.Count(expression, "\n"))
	var parts []string
	for i, b := range blocks {
		text := ""
		if len(blocks) > 1 {
			var used []string
			for n := range b.lines {
				if b.used[b.first+n] {
					used = append(used, strconv.Itoa(b.first+n))
				}
			}
			// A comment in Go and TypeScript, so that it is coloured as one.
			text = fmt.Sprintf("// %d/%d  %s:%s\n", i+1, len(blocks), b.file, strings.Join(used, ", "))
		}
		width := len(strconv.Itoa(b.first + len(b.lines) - 1))
		margin := commonIndent(b.lines)
		for n, line := range b.lines {
			mark := "  "
			if b.used[b.first+n] {
				mark = ">>"
			}
			text += strings.TrimRight(fmt.Sprintf("%s %*d  %s", mark, width, b.first+n, strings.TrimPrefix(line, margin)), " \t") + "\n"
		}
		parts = append(parts, strings.TrimSuffix(text, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// codeBlocks joins the snippets that overlap. height is how many lines a use has.
func codeBlocks(snippets []workspace.Snippet, height int) []*codeBlock {
	snippets = slices.Clone(snippets)
	slices.SortStableFunc(snippets, func(a, b workspace.Snippet) int {
		return cmp.Or(cmp.Compare(a.Location.File, b.Location.File), cmp.Compare(a.FirstLine, b.FirstLine))
	})
	var blocks []*codeBlock
	for _, s := range snippets {
		lines := strings.Split(s.Text, "\n")
		var b *codeBlock
		if len(blocks) > 0 {
			b = blocks[len(blocks)-1]
		}
		if b == nil || b.file != s.Location.File || s.FirstLine > b.first+len(b.lines) {
			b = &codeBlock{file: s.Location.File, first: s.FirstLine, used: map[int]bool{}}
			blocks = append(blocks, b)
		}
		if known := b.first + len(b.lines) - s.FirstLine; known < len(lines) {
			b.lines = append(b.lines, lines[known:]...)
		}
		for n := range height {
			b.used[s.Location.Line+n] = true
		}
	}
	return blocks
}

// scopeText names the function of an expression. The rest of a scope only counts blocks.
func scopeText(scope string) string {
	name, _, _ := strings.Cut(scope, "/block")
	return name
}

// commonIndent returns the white space that all lines begin with, except empty ones.
func commonIndent(lines []string) string {
	common, found := "", false
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if !found {
			common, found = indent, true
		}
		for !strings.HasPrefix(indent, common) {
			common = common[:len(common)-1]
		}
	}
	return common
}
