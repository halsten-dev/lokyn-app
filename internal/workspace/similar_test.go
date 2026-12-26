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

// The distance with a limit is the same up to it, and above it otherwise.
func TestEditDistanceLimit(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	text := func() []rune {
		runes := make([]rune, random.IntN(12))
		for i := range runes {
			runes[i] = 'a' + rune(random.IntN(3))
		}
		return runes
	}
	for range 20_000 {
		a, b := text(), text()
		exact := editDistance(a, b, 12)
		for limit := range 12 {
			if got := editDistance(a, b, limit); got != exact && (exact <= limit || got <= limit) {
				t.Fatalf("%q, %q: %d with limit %d, want %d", string(a), string(b), got, limit, exact)
			}
		}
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
