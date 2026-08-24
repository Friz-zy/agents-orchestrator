// Package pricing implements the Phase 5.3-follow-up cost catalog: per-token
// prices sourced from the public OpenRouter models endpoint (no auth), cached
// with a TTL, matched against configured model references. Prices are stored
// as integer nano-USD per token to keep accounting arithmetic in int64.
package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultCatalogURL is OpenRouter's public model catalog. It requires no
// authentication and carries per-token pricing for every listed model.
const DefaultCatalogURL = "https://openrouter.ai/api/v1/models"

const (
	maxCatalogBody = 32 << 20
	fetchTimeout   = 15 * time.Second
)

// Price is one model's per-token pricing in nano-USD.
type Price struct {
	InputNanoPerToken  int64
	OutputNanoPerToken int64
}

// Catalog caches provider pricing entries and refreshes them from sourceURL.
// A failed refresh keeps serving the previous snapshot; an empty first fetch
// makes every Lookup report unknown (gateway then skips cost reservation).
type Catalog struct {
	sourceURL string
	client    *http.Client

	mu         sync.Mutex
	prices     map[string]Price
	shortNames map[string]Price
	fetchedAt  time.Time
	fetches    int64
	nowFn      func() time.Time
}

func New(sourceURL string) *Catalog {
	if strings.TrimSpace(sourceURL) == "" {
		sourceURL = DefaultCatalogURL
	}
	return &Catalog{sourceURL: sourceURL, client: &http.Client{Timeout: fetchTimeout},
		prices: map[string]Price{}, shortNames: map[string]Price{}, nowFn: time.Now}
}

// Fetches reports how many network refreshes were attempted (test hook).
func (c *Catalog) Fetches() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fetches
}

type catalogPayload struct {
	Data []struct {
		ID      string `json:"id"`
		Pricing struct {
			Prompt     string `json:"prompt"`
			Completion string `json:"completion"`
		} `json:"pricing"`
	} `json:"data"`
}

// Refresh pulls the catalog from source. Bodies are size-bounded; malformed
// entries are skipped; a hard failure returns an error but leaves any prior
// snapshot intact.
func (c *Catalog) Refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.sourceURL, nil)
	if err != nil {
		return fmt.Errorf("pricing: build request: %w", err)
	}
	c.mu.Lock()
	c.fetches++
	c.mu.Unlock()
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("pricing: fetch: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBody+1))
	if err != nil {
		return fmt.Errorf("pricing: read: %w", err)
	}
	if len(body) > maxCatalogBody {
		return fmt.Errorf("pricing: catalog exceeds size bound")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("pricing: http %d", resp.StatusCode)
	}
	var payload catalogPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return fmt.Errorf("pricing: malformed catalog")
	}
	next := make(map[string]Price, len(payload.Data))
	for _, entry := range payload.Data {
		inNano, okIn := usdToNano(entry.Pricing.Prompt)
		outNano, okOut := usdToNano(entry.Pricing.Completion)
		if !okIn || !okOut || entry.ID == "" {
			continue
		}
		next[entry.ID] = Price{InputNanoPerToken: inNano, OutputNanoPerToken: outNano}
	}
	short := make(map[string]Price, len(next))
	for id, price := range next {
		if i := strings.LastIndexByte(id, '/'); i >= 0 && i+1 < len(id) {
			if _, exists := short[id[i+1:]]; !exists {
				short[id[i+1:]] = price
			}
		}
	}
	c.mu.Lock()
	c.prices = next
	c.shortNames = short
	c.fetchedAt = c.nowFn()
	c.fetches++
	c.mu.Unlock()
	return nil
}

// Lookup resolves pricing for a model reference against the current
// SNAPSHOT (no network I/O). Matching tries the exact id and a short-name
// index (id after the last '/') so "vendor/model" gateway references match
// OpenRouter ids directly. Callers own the refresh cadence (bootstrap
// ticker or explicit Refresh).
func (c *Catalog) Lookup(model string) (Price, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.prices[model]; ok {
		return p, true
	}
	if i := strings.LastIndexByte(model, '/'); i >= 0 && i+1 < len(model) {
		if p, ok := c.shortNames[model[i+1:]]; ok {
			return p, true
		}
	}
	return Price{}, false
}

var _ = context.Background // retained for API symmetry in examples

// usdToNano converts a decimal USD string into integer nano-USD (1e9),
// rounding half away from zero. Returns ok=false on garbage input.
func usdToNano(usd string) (int64, bool) {
	usd = strings.TrimSpace(usd)
	if usd == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(usd, 64)
	if err != nil || f < 0 {
		return 0, false
	}
	nano := f * 1e9
	rounded := int64(nano + 0.5)
	if nano < 0 { // unreachable after guard, kept for symmetry
		rounded = -rounded
	}
	return rounded, true
}
