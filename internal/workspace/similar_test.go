package workspace

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/halsten-dev/lokyn-app/engine"
)

func TestSimilarity(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want float64
	}{
		{"", "", 1}, {"", "abc", 0}, {"same", "same", 1}, {"abc", "xyz", 0},
		{"wellcome", "welcome", 1 - 1.0/8}, {"kitten", "sitting", 1 - 3.0/7},
		{"été", "ete", 1 - 2.0/3}, {"ab", "ba", 0}, {"abcd", "bcde", 0.5},
		{"Save", "save", 0.75}, {"prefix one suffix", "prefix two suffix", 1 - 3.0/17},
	} {
		if got := similarity(test.a, test.b); math.Abs(got-test.want) > 1e-9 {
			t.Errorf("similarity(%q, %q) = %v, want %v", test.a, test.b, got, test.want)
		}
		if a, b := similarity(test.a, test.b), similarity(test.b, test.a); a != b {
			t.Errorf("%q, %q: %v one way, %v the other", test.a, test.b, a, b)
		}
	}
}

// plainDistance fills the usual table.
func plainDistance(a, b []rune) int {
	table := make([][]int, len(a)+1)
	for i := range table {
		table[i] = make([]int, len(b)+1)
		for j := range table[i] {
			switch {
			case i == 0 || j == 0:
				table[i][j] = i + j
			case a[i-1] == b[j-1]:
				table[i][j] = table[i-1][j-1]
			default:
				table[i][j] = 1 + min(table[i-1][j-1], table[i-1][j], table[i][j-1])
			}
		}
	}
	return table[len(a)][len(b)]
}

// The distance is right up to its limit, and above the limit otherwise.
func TestDistance(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	text := func(length int) []rune {
		runes := make([]rune, length)
		for i := range runes {
			runes[i] = []rune("aéb日c")[random.IntN(5)]
		}
		return runes
	}
	check := func(a, b []rune) {
		t.Helper()
		symbols := make(alphabet)
		p := symbols.pattern(string(a))
		symbols.pattern(string(b)) // Its symbols are newer than p.
		exact := plainDistance(a, b)
		for _, limit := range []int{0, exact - 1, exact, exact + 1, len(a) + len(b)} {
			if got := p.distance(symbols.encode(string(b)), limit); got != exact && (exact <= limit || got <= limit) {
				t.Fatalf("%q, %q: %d with limit %d, want %d", string(a), string(b), got, limit, exact)
			}
		}
	}
	for range 3000 {
		check(text(random.IntN(12)), text(random.IntN(12)))
	}
	for range 1000 { // Around the size of a word, alike and not.
		a := text(60 + random.IntN(80))
		b := slices.Clone(a)
		for range random.IntN(20) {
			at := random.IntN(len(b))
			b = slices.Replace(b, at, at+random.IntN(2), text(random.IntN(2))...)
		}
		check(a, b)
		check(a, text(60+random.IntN(80)))
	}
}

func TestExpressionSimilarKeys(t *testing.T) {
	w := openFiles(t, files{
		"a.go": source(`lokyn.L(x)`, `lokyn.L("abcdefghij")`),
		"tr/en.json": `{"ABCDEFGHIX": "1", "abcdefghxx": "2", "abcdefgxxx": "3", "abcdefxxxx": "4", "abcdexxxxx": "5",
			"abcdefghixx": "6", "other": "7"}`,
	})
	v := expression(t, w, "x").Var
	check := w.CheckLinks(v, engine.Keys{"abcdefghiy", "zzz"})
	// Equally similar ones are in alphabetical order. abcdefxxxx is the sixth.
	want := []engine.Key{"abcdefghij", "ABCDEFGHIX", "abcdefghixx", "abcdefghxx", "abcdefgxxx"}
	if got := check[0].Similar; !slices.Equal(got, want) {
		t.Errorf("similar = %q, want %q", got, want)
	}
	if got := w.CheckLinks(v, engine.Keys{"abcdefyyyy"})[0].Similar; !slices.Contains(got, "abcdefxxxx") {
		t.Errorf("similar = %q, want the one at exactly 0.6", got)
	}
	if got := check[1]; !got.WillBeCreated || len(got.Similar) != 0 {
		t.Errorf("check = %+v", got)
	}
}

// CheckLinks runs while the user types, on 10,000 long keys.
func TestExpressionCheckSpeed(t *testing.T) {
	var entries []string
	for i := range 10_000 {
		entries = append(entries, fmt.Sprintf(`"The document number %d could not be saved, so check the folder and try again": "x"`, i))
	}
	w := openFiles(t, files{"a.go": source(`lokyn.L(x)`), "tr/en.json": "{" + strings.Join(entries, ",") + "}"})
	v := expression(t, w, "x").Var
	for _, key := range []engine.Key{
		"The document number 500 could not be saved, so check the folder and try agan",
		"Nothing here has much to do with those many keys, even if it has the same length",
	} {
		best := time.Hour
		for range 3 {
			start := time.Now()
			w.CheckLinks(v, engine.Keys{key})
			best = min(best, time.Since(start))
		}
		t.Logf("%.20s: %v", key, best)
		limit := 100 * time.Millisecond
		if raceEnabled {
			limit *= 20
		}
		if best > limit {
			t.Errorf("took %v, want under %v", best, limit)
		}
	}
}
