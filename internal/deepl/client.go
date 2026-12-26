// Package deepl translates texts with the DeepL API.
package deepl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/halsten-dev/lokyn-app/engine"
)

var (
	ErrNoKey      = errors.New("there is no DeepL key; enter one in the app settings")
	ErrKeyRefused = errors.New("DeepL refused the key; check it in the app settings")
	ErrQuota      = errors.New("the DeepL usage limit is reached; raise it in the DeepL account or wait for the next period")
	// ErrBusy is returned once every retry has failed.
	ErrBusy = errors.New("DeepL is overloaded or unavailable; try again later")
	// ErrLanguages is about every text between two languages.
	ErrLanguages = errors.New("DeepL does not translate between these languages; check the languages of the project")
	// ErrText and ErrPlaceholder are about one text only: others can still be
	// translated.
	ErrText        = errors.New("DeepL cannot translate this text; translate it by hand")
	ErrPlaceholder = errors.New("the translation lost or changed a placeholder; translate the text by hand")

	// errRequest is an answer that does not tell what is wrong with the request.
	errRequest = errors.New("DeepL refused the request")
)

const (
	timeout   = 30 * time.Second // Of one request.
	maxAnswer = 1 << 20          // DeepL accepts at most 128 KiB.
	maxWait   = 60 * time.Second
)

// backoff holds the waits before each retry.
var backoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}

// Client calls the DeepL API with one key. It is safe for concurrent use.
type Client struct {
	key  *string // A pointer, so that printing a Client shows an address.
	base string
	http *http.Client
}

// New returns a client for a key of the Free or the Pro plan.
func New(key string) *Client {
	key = strings.TrimSpace(key)
	base := "https://api.deepl.com"
	if strings.HasSuffix(key, ":fx") {
		base = "https://api-free.deepl.com"
	}
	return NewAt(base, key)
}

// NewAt is New for a server at another address, such as one of a test.
func NewAt(base, key string) *Client {
	key = strings.TrimSpace(key)
	return &Client{key: &key, base: base, http: &http.Client{
		Timeout: timeout,
		// The API has no redirects, and another host must not get the key.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Translate translates a text. Its placeholders, outer white space and line endings
// come back unchanged. If only this text is the problem, the error is ErrText or
// ErrPlaceholder.
func (c *Client) Translate(ctx context.Context, text string, source, target engine.Lang) (string, error) {
	core := strings.TrimSpace(text)
	if core == "" {
		return text, nil
	}
	if !validXML(text) {
		return "", fmt.Errorf("%w: it has an invisible control character or invalid UTF-8", ErrText)
	}
	protected, original := protect(core)
	answer, err := c.translateXML(ctx, protected, source, target)
	if errors.Is(err, errRequest) {
		// DeepL documents no code that tells a refused language from a refused text.
		// A text that cannot be the problem does, for two characters of the quota.
		switch _, probe := c.translateXML(ctx, "OK", source, target); {
		case probe == nil:
			return "", fmt.Errorf("%w (%v)", ErrText, err)
		case errors.Is(probe, errRequest):
			return "", fmt.Errorf("%w (%v)", ErrLanguages, probe)
		default:
			return "", probe
		}
	}
	if err != nil {
		return "", err
	}
	translated, err := original.restore(answer)
	if err != nil {
		return "", err
	}
	if translated = strings.TrimSpace(translated); translated == "" {
		return "", fmt.Errorf("%w: the answer is empty", ErrText)
	}
	before, after, _ := strings.Cut(text, core)
	return before + translated + after, nil
}

// translateXML sends a text of protect and returns the answer as it is.
func (c *Client) translateXML(ctx context.Context, text string, source, target engine.Lang) (string, error) {
	body, err := json.Marshal(map[string]any{
		"text":                 []string{text},
		"source_lang":          sourceCode(source),
		"target_lang":          targetCode(target),
		"preserve_formatting":  true,
		"tag_handling":         "xml",
		"tag_handling_version": "v2", // Older accounts still default to v1.
		"ignore_tags":          []string{placeholderTag},
	})
	if err != nil {
		return "", err
	}
	data, err := c.request(ctx, http.MethodPost, "/v2/translate", body)
	if err != nil {
		return "", err
	}
	var answer struct {
		Translations []struct {
			Text string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(data, &answer); err != nil || len(answer.Translations) != 1 {
		return "", errors.New("DeepL sent an answer that cannot be read; try again later")
	}
	return answer.Translations[0].Text, nil
}

// Check tells whether DeepL accepts the key. It uses no quota.
func (c *Client) Check(ctx context.Context) error {
	_, err := c.request(ctx, http.MethodGet, "/v2/usage", nil)
	return err
}

// request sends a request, again after a while if DeepL is busy, and returns the
// body of the answer.
func (c *Client) request(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	if *c.key == "" {
		return nil, ErrNoKey
	}
	for attempt := 0; ; attempt++ {
		response, data, err := c.send(ctx, method, path, body)
		switch {
		case ctx.Err() != nil:
			return nil, fmt.Errorf("calling DeepL: %w", ctx.Err())
		case err != nil:
			return nil, c.withoutKey(fmt.Errorf("calling DeepL: %w; check the connection and try again", err))
		case !temporary(response.StatusCode):
			return data, c.statusError(response.StatusCode, data)
		case attempt == len(backoff):
			return nil, fmt.Errorf("%w (status %d)", ErrBusy, response.StatusCode)
		}
		wait := max(backoff[attempt], retryAfter(response.Header))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for DeepL: %w", ctx.Err())
		}
	}
}

// send sends one request. The body of the response is already read.
func (c *Client) send(ctx context.Context, method, path string, body []byte) (*http.Response, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Authorization", "DeepL-Auth-Key "+*c.key)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer+1))
	if err == nil && len(data) > maxAnswer {
		err = errors.New("the answer is too long")
	}
	return response, data, err
}

// temporary reports whether DeepL's documentation advises to send the request again.
func temporary(status int) bool {
	return slices.Contains([]int{429, 500, 503, 504, 529}, status)
}

// retryAfter returns how long the server asks to wait, at most maxWait, or 0.
func retryAfter(h http.Header) time.Duration {
	value := h.Get("Retry-After")
	if seconds, err := strconv.Atoi(value); err == nil {
		// Limited first: the product could overflow.
		return time.Duration(min(max(seconds, 0), int(maxWait/time.Second))) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return min(max(time.Until(date), 0), maxWait)
	}
	return 0
}

func (c *Client) statusError(status int, body []byte) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusForbidden:
		return ErrKeyRefused
	case 456:
		return ErrQuota
	case http.StatusRequestEntityTooLarge:
		return fmt.Errorf("%w: it is too long", ErrText)
	}
	var answer struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &answer) // Without a reason, the status must do.
	// The key goes first: shortening could leave a part of it.
	reason := []rune(c.hideKey(answer.Message))
	if len(reason) > 200 {
		reason = append(reason[:200], '…')
	}
	if status == http.StatusBadRequest {
		return fmt.Errorf("%w: %q", errRequest, string(reason))
	}
	return fmt.Errorf("DeepL answered with status %d %q; check the connection and try again later", status, string(reason))
}

func (c *Client) hideKey(text string) string {
	text = strings.ReplaceAll(text, *c.key, "***")
	if short := strings.TrimSuffix(*c.key, ":fx"); short != "" {
		text = strings.ReplaceAll(text, short, "***")
	}
	return text
}

// withoutKey returns err, or only its text if a proxy or server put the key in it:
// the errors that it wraps would show it too.
func (c *Client) withoutKey(err error) error {
	if hidden := c.hideKey(err.Error()); hidden != err.Error() {
		return errors.New(hidden)
	}
	return err
}
