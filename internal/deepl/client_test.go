package deepl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/halsten-dev/lokyn-app/engine"
)

const testKey = "0a1b2c3d-secret:fx"

// serve gives a client whose requests go to a local server.
func serve(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := New(testKey)
	c.base = server.URL
	return c
}

// direct answers requests without a network, whose goroutines would keep the clock
// of synctest from advancing.
type direct http.HandlerFunc

func (d direct) RoundTrip(r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	d(recorder, r)
	return recorder.Result(), nil
}

func answer(w http.ResponseWriter, text string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"translations": []any{map[string]string{"text": text}}})
}

type sent struct {
	Text       []string `json:"text"`
	Source     string   `json:"source_lang"`
	Target     string   `json:"target_lang"`
	Tags       string   `json:"tag_handling"`
	Version    string   `json:"tag_handling_version"`
	IgnoreTags []string `json:"ignore_tags"`
}

func read(t *testing.T, r *http.Request) sent {
	t.Helper()
	var s sent
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil || len(s.Text) != 1 {
		t.Errorf("request %+v, error %v", s, err)
		s.Text = []string{""}
	}
	return s
}

func TestClientHosts(t *testing.T) {
	for key, host := range map[string]string{
		"abc:fx":     "api-free.deepl.com",
		"abc":        "api.deepl.com",
		" abc:fx \n": "api-free.deepl.com",
	} {
		c := New(key)
		var got []string
		c.http.Transport = direct(func(w http.ResponseWriter, r *http.Request) {
			got = append(got, r.Method+" "+r.URL.String()+" "+r.Header.Get("Authorization"))
			answer(w, "Salut")
		})
		if text, err := c.Translate(t.Context(), "Hi", "en", "fr"); err != nil || text != "Salut" {
			t.Errorf("text %q, error %v", text, err)
		}
		if err := c.Check(t.Context()); err != nil {
			t.Error(err)
		}
		auth := " DeepL-Auth-Key " + strings.TrimSpace(key)
		want := []string{"POST https://" + host + "/v2/translate" + auth, "GET https://" + host + "/v2/usage" + auth}
		if !slices.Equal(got, want) {
			t.Errorf("requests = %q, want %q", got, want)
		}
	}
}

func TestClientLanguages(t *testing.T) {
	var got sent
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = read(t, r)
		answer(w, "x")
	})
	for lang, want := range map[engine.Lang][2]string{ // As source and as target.
		"en": {"EN", "EN-US"}, "en_GB": {"EN", "EN-GB"}, "en-AU": {"EN", "EN-US"},
		"pt": {"PT", "PT-PT"}, "pt-BR": {"PT", "PT-BR"},
		"zh": {"ZH", "ZH-HANS"}, "zh_CN": {"ZH", "ZH-HANS"}, "zh_TW": {"ZH", "ZH-HANT"}, "zh-Hant-HK": {"ZH", "ZH-HANT"},
		"zh-Hans-HK": {"ZH", "ZH-HANS"},
		"fr":         {"FR", "FR"}, "fr_CH": {"FR", "FR"}, "fr-CA": {"FR", "FR-CA"},
		"de_CH": {"DE", "DE-CH"}, "de_AT": {"DE", "DE"}, "es-419": {"ES", "ES-419"}, "ja": {"JA", "JA"},
	} {
		if _, err := c.Translate(t.Context(), "x", lang, lang); err != nil {
			t.Fatal(err)
		}
		if got.Source != want[0] || got.Target != want[1] {
			t.Errorf("%s is sent as %s and %s, want %s", lang, got.Source, got.Target, want)
		}
	}
	if got.Tags != "xml" || got.Version != "v2" || !slices.Equal(got.IgnoreTags, []string{"x"}) {
		t.Errorf("tag handling = %+v", got)
	}
}

func TestClientErrors(t *testing.T) {
	for status, want := range map[int]error{403: ErrKeyRefused, 456: ErrQuota, 404: nil, 302: nil} {
		requests := 0
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			requests++
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"message": "Bad thing %s"}`, r.Header.Get("Authorization"))
		})
		_, err := c.Translate(t.Context(), "Hi", "en", "fr")
		for _, err := range []error{err, c.Check(t.Context())} {
			if err == nil || want != nil && !errors.Is(err, want) {
				t.Errorf("status %d: error %v, want %v", status, err, want)
			}
			requireNoKey(t, fmt.Sprintf("%v %+v %#v", err, err, err))
		}
		if requests != 2 {
			t.Errorf("status %d: %d requests, want no retry", status, requests)
		}
		if status == 404 && !strings.Contains(err.Error(), "Bad thing") {
			t.Errorf("error %q lacks the reason that DeepL gives", err)
		}
		if strings.Contains(err.Error(), "language") || errors.Is(err, ErrText) {
			t.Errorf("status %d: misleading error %q", status, err)
		}
	}
	for _, body := range []string{"", "{}", `{"translations": []}`, "<html>"} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) })
		if text, err := c.Translate(t.Context(), "Hi", "en", "fr"); err == nil {
			t.Errorf("answer %q gives %q without an error", body, text)
		}
	}
	for _, key := range []string{"", " "} {
		c := New(key)
		c.http.Transport = direct(func(http.ResponseWriter, *http.Request) { t.Error("request without a key") })
		_, err := c.Translate(t.Context(), "Hi", "en", "fr")
		if !errors.Is(err, ErrNoKey) || !errors.Is(c.Check(t.Context()), ErrNoKey) {
			t.Errorf("error = %v", err)
		}
	}
}

func requireNoKey(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, strings.TrimSuffix(testKey, ":fx")) {
		t.Errorf("the key is in %q", text)
	}
}

type failing struct{ err error }

func (f failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

func TestClientNeverShowsTheKey(t *testing.T) {
	c := New(testKey)
	for _, shown := range []any{c, *c, struct{ c *Client }{c}, struct{ c Client }{*c}} {
		requireNoKey(t, fmt.Sprintf("%v %+v %#v %s", shown, shown, shown, shown))
	}
	c.http.Transport = failing{fmt.Errorf("proxy refused %s", testKey)}
	err := c.Check(t.Context())
	if err == nil {
		t.Fatal("no error")
	}
	for ; err != nil; err = errors.Unwrap(err) {
		requireNoKey(t, fmt.Sprintf("%v %+v %#v", err, err, err))
	}
	// A cause without the key stays recognizable.
	c.http.Transport = failing{io.ErrUnexpectedEOF}
	if err := c.Check(t.Context()); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("error = %v", err)
	}
}

func TestClientFollowsNoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("redirect followed") }))
	defer other.Close()
	for _, status := range []int{301, 302, 307, 308} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, status) })
		if _, err := c.Translate(t.Context(), "Hi", "en", "fr"); err == nil {
			t.Errorf("status %d: no error", status)
		}
	}
}

func TestClientLimitsTheAnswer(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { answer(w, strings.Repeat("a", maxAnswer)) })
	if _, err := c.Translate(t.Context(), "Hi", "en", "fr"); err == nil {
		t.Error("no error")
	}
}

func TestClientTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(testKey)
		c.http.Transport = hanging{}
		start := time.Now()
		if err := c.Check(t.Context()); err == nil {
			t.Error("no error")
		}
		if took := time.Since(start); took != 30*time.Second {
			t.Errorf("took %v", took)
		}
	})
}

type hanging struct{}

func (hanging) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestClientRetries(t *testing.T) {
	const s = time.Second
	for name, tc := range map[string]struct {
		status, failures int
		retryAfter       func() string
		waits            []time.Duration
		want             error
	}{
		"429":                {429, 5, nil, []time.Duration{s, 2 * s, 4 * s, 8 * s, 16 * s}, nil},
		"503":                {503, 1, nil, []time.Duration{s}, nil},
		"500":                {500, 1, nil, []time.Duration{s}, nil},
		"504":                {504, 1, nil, []time.Duration{s}, nil},
		"529":                {529, 1, nil, []time.Duration{s}, nil},
		"gives up":           {503, 99, nil, []time.Duration{s, 2 * s, 4 * s, 8 * s, 16 * s}, ErrBusy},
		"Retry-After":        {429, 4, func() string { return "3" }, []time.Duration{3 * s, 3 * s, 4 * s, 8 * s}, nil},
		"long Retry-After":   {429, 1, func() string { return "9000000000000" }, []time.Duration{60 * s}, nil},
		"wrong Retry-After":  {429, 1, func() string { return "-5" }, []time.Duration{s}, nil},
		"Retry-After a date": {429, 1, func() string { return time.Now().Add(7 * s).UTC().Format(http.TimeFormat) }, []time.Duration{7 * s}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := New(testKey)
				var times []time.Time
				c.http.Transport = direct(func(w http.ResponseWriter, r *http.Request) {
					if read(t, r).Text[0] != "Hi" {
						t.Error("a retry sends something else")
					}
					if times = append(times, time.Now()); len(times) > tc.failures {
						answer(w, "Salut")
						return
					}
					if tc.retryAfter != nil {
						w.Header().Set("Retry-After", tc.retryAfter())
					}
					w.WriteHeader(tc.status)
				})
				text, err := c.Translate(t.Context(), "Hi", "en", "fr")
				if !errors.Is(err, tc.want) || err == nil && text != "Salut" {
					t.Errorf("text %q, error %v", text, err)
				}
				var waits []time.Duration
				for i := 1; i < len(times); i++ {
					waits = append(waits, times[i].Sub(times[i-1]))
				}
				if !slices.Equal(waits, tc.waits) {
					t.Errorf("waits = %v, want %v", waits, tc.waits)
				}
			})
		})
	}
}

func TestClientCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(testKey)
		requests := 0
		c.http.Transport = direct(func(w http.ResponseWriter, r *http.Request) {
			requests++
			w.WriteHeader(429)
		})
		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		time.AfterFunc(1500*time.Millisecond, cancel) // During the second wait.
		_, err := c.Translate(ctx, "Hi", "en", "fr")
		if !errors.Is(err, context.Canceled) || requests != 2 || time.Since(start) != 1500*time.Millisecond {
			t.Errorf("error %v, %d requests, took %v", err, requests, time.Since(start))
		}
		c.http.Transport = hanging{}
		ctx, cancel = context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		if _, err := c.Translate(ctx, "Hi", "en", "fr"); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v", err)
		}
	})
}

func TestClientPlaceholders(t *testing.T) {
	var change func(string) string
	var got string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = read(t, r).Text[0]
		answer(w, change(got))
	})
	same := func(s string) string { return s }
	for text, wantSent := range map[string]string{
		"Hello {{.Name}}, %d of %s & <b>": `Hello <x id="0">{{.Name}}</x>, <x id="1">%d</x> of <x id="2">%s</x> &amp; &lt;b&gt;`,
		"50% of users":                    "50% of users",
		"100%% of %+.2f\n\"it's\"":        "100<x id=\"0\">%%</x> of <x id=\"1\">%+.2f</x>\n\"it's\"",
		"%[1]d %-5s %#x %*d &amp;":        `<x id="0">%[1]d</x> <x id="1">%-5s</x> <x id="2">%#x</x> <x id="3">%*d</x> &amp;amp;`,
	} {
		change = same
		result, err := c.Translate(t.Context(), text, "en", "fr")
		if err != nil || result != text || got != wantSent {
			t.Errorf("%q gives %q, error %v; sent %q, want %q", text, result, err, got, wantSent)
		}
	}

	const text = "{{.A}} %d of %s & more"
	for name, tc := range map[string]struct{ answer, want string }{ // Refused if want is empty.
		"field moved":       {`<x id="1">%d</x> von <x id="2">%s</x> <x id="0">{{.A}}</x> &#39;`, "%d von %s {{.A}} '"},
		"spacing and case":  {`<x id="0">{{ .a }}</x><x id="1">% d</x><x id="2"/>`, "{{.A}}%d%s"},
		"other entity":      {`<x id="0"/>&nbsp;<x id="1"/><x id="2"/>`, "{{.A}}\u00a0%d%s"},
		"one missing":       {`<x id="0">{{.A}}</x> <x id="1">%d</x>`, ""},
		"all missing":       {`{{.A}} %d of %s`, ""},
		"one twice":         {`<x id="0"/><x id="1"/><x id="2"/><x id="0"/>`, ""},
		"verbs in disorder": {`<x id="0"/><x id="2"/><x id="1"/>`, ""},
		"unknown one":       {`<x id="0"/><x id="1"/><x id="2"/><x id="3"/>`, ""},
		"content changed":   {`<x id="0">{{.B}}</x> <x id="1"/><x id="2"/>`, ""},
		"words moved in":    {`<x id="0">{{.A}} moved words</x> <x id="1"/><x id="2"/> end`, ""},
		"not closed":        {`<x id="1"/><x id="2"/><x id="0">{{.A}} all the rest`, ""},
		"text outside":      {`<x id="0"/><x id="1"/><x id="2"/></r> lost <r>`, ""},
		"comment":           {`<x id="0"/><x id="1"/><x id="2"/><!-- lost -->`, ""},
		"other tag":         {`<x id="0"/><x id="1"/><x id="2"/><b>x</b>`, ""},
		"broken":            {`<x id="0"/><x id="1"/><x id="2"/><`, ""},
	} {
		change = func(string) string { return tc.answer }
		result, err := c.Translate(t.Context(), text, "en", "fr")
		if result != tc.want || (tc.want == "") != errors.Is(err, ErrPlaceholder) {
			t.Errorf("%s: text %q, error %v, want %q", name, result, err, tc.want)
		}
	}
}

func TestClientPlaceholderOrder(t *testing.T) {
	const swapped = `<x id="1"/> <x id="0"/>`
	for text, allowed := range map[string]bool{
		"{{.A}} {{.B}}":     true,
		"{{.A}} %d":         true,
		"%[1]d %[2]s":       true,
		"%% %d":             true,
		"%d %d":             false,
		"%[2]d %s":          false,
		"{{if .A}} {{end}}": false,
		"{{.A}} {{end}}":    false,
	} {
		_, o := protect(text)
		if len(o.placeholders) != 2 {
			t.Errorf("placeholders of %q = %q", text, o.placeholders)
			continue
		}
		if _, err := o.restore(swapped); (err == nil) != allowed {
			t.Errorf("%q: error %v", text, err)
		}
	}
}

func TestClientKeepsWhiteSpace(t *testing.T) {
	var got string
	change := func(s string) string { return s }
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = read(t, r).Text[0]
		answer(w, change(got))
	})
	translate := func(text, want string) {
		t.Helper()
		if result, err := c.Translate(t.Context(), text, "en", "fr"); err != nil || result != want {
			t.Errorf("%q gives %q, error %v, want %q", text, result, err, want)
		}
	}
	for _, text := range []string{
		" a\r\nb\rc \n", "\u00a0a\t", "a\r\n\r\nb", "a\n\rb",
		"a\rb {{if\r\n.A}}\nc\r\nd{{end}}\r", " {{.A}}\n",
	} {
		translate(text, text)
	}
	change = func(string) string { return "éléments" }
	translate(" items\n", " éléments\n")
	if got != "items" {
		t.Errorf("sent %q", got)
	}
	change = func(string) string { return "  x\r\ny &#13;\nz\n" }
	translate("a\rb\r\nc", "x\ry \r\nz")
	translate("a\r\nb", "x\r\ny \r\nz") // More lines than before.
	translate("a", "x\ny \nz")
	c.http.Transport = direct(func(http.ResponseWriter, *http.Request) { t.Error("request for a blank text") })
	translate(" \n", " \n")
}

// Errors about one text differ from those that every text would get.
func TestClientErrorsOfOneText(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { answer(w, " ") })
	if _, err := c.Translate(t.Context(), "Hi", "en", "fr"); !errors.Is(err, ErrText) {
		t.Errorf("empty answer: error %v", err)
	}
	c = serve(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(413) })
	if _, err := c.Translate(t.Context(), "Hi", "en", "fr"); !errors.Is(err, ErrText) {
		t.Errorf("status 413: error %v", err)
	}
	c = serve(t, func(http.ResponseWriter, *http.Request) { t.Error("request for a text that XML cannot hold") })
	for _, text := range []string{"a\vb", "{{.A\x00}}", "a\xffb", "\x1b[0m"} {
		_, err := c.Translate(t.Context(), text, "en", "fr")
		if !errors.Is(err, ErrText) || errors.Is(err, ErrPlaceholder) || !strings.Contains(err.Error(), "character") {
			t.Errorf("%q: error %v", text, err)
		}
	}
}

// DeepL does not tell what a refused request is about, so the client finds out.
func TestClientRefusedRequests(t *testing.T) {
	var refuse func(text string) int
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		s := read(t, r)
		if s.Source != "EN" || s.Target != "EN-GB" {
			t.Errorf("sent %+v", s)
		}
		if status := refuse(s.Text[0]); status != 200 {
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"message": "Bad thing %s"}`, testKey)
			return
		}
		answer(w, s.Text[0])
	})
	for name, tc := range map[string]struct {
		refuse func(text string) int
		want   error
	}{
		"text":            {func(text string) int { return map[bool]int{true: 400, false: 200}[text == "bad"] }, ErrText},
		"languages":       {func(string) int { return 400 }, ErrLanguages},
		"quota meanwhile": {func(text string) int { return map[bool]int{true: 400, false: 456}[text == "bad"] }, ErrQuota},
	} {
		refuse = tc.refuse
		_, err := c.Translate(t.Context(), "bad", "en", "en-GB")
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: error %v, want %v", name, err, tc.want)
			continue
		}
		requireNoKey(t, err.Error())
		if tc.want != ErrQuota && !strings.Contains(err.Error(), "Bad thing") {
			t.Errorf("%s: error %q lacks the reason that DeepL gives", name, err)
		}
	}
}
