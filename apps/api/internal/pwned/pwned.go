// Package pwned checks passwords using the Pwned Passwords range API.
package pwned

import (
	"bufio"
	"context"
	"crypto/sha1" // The HIBP range protocol uses SHA-1, only for the lookup.
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Result int

const (
	Unknown Result = iota
	Clean
	Pwned
)

type Checker struct {
	HTTP     *http.Client
	RangeURL string
}

func (c Checker) Check(ctx context.Context, password string) Result {
	digest := sha1.Sum([]byte(password))
	hash := strings.ToUpper(hex.EncodeToString(digest[:]))
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	base := c.RangeURL
	if base == "" {
		base = "https://api.pwnedpasswords.com/range/"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+hash[:5], nil)
	if err != nil {
		return Unknown
	}
	req.Header.Set("Add-Padding", "true")
	client := c.HTTP
	if client == nil {
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	res, err := client.Do(req)
	if err != nil {
		return Unknown
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Unknown
	}

	const maxRangeSize = 1 << 20
	body := &io.LimitedReader{R: res.Body, N: maxRangeSize + 1}
	lines := bufio.NewScanner(body)
	hasEntries := false
	var decoded [18]byte
	found := false
	for lines.Scan() {
		suffix, countText, ok := strings.Cut(strings.TrimSpace(lines.Text()), ":")
		if !ok || len(suffix) != 35 {
			return Unknown
		}
		// The omitted first nibble makes suffixes odd-length.
		if _, err := hex.Decode(decoded[:], []byte("0"+suffix)); err != nil {
			return Unknown
		}
		count, err := strconv.ParseUint(countText, 10, 64)
		if err != nil {
			return Unknown
		}
		hasEntries = true
		if count > 0 && strings.EqualFold(suffix, hash[5:]) {
			found = true
		}
	}
	if lines.Err() != nil || body.N == 0 || !hasEntries {
		return Unknown
	}
	if found {
		return Pwned
	}
	return Clean
}
