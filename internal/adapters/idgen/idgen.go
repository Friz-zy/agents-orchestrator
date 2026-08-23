// Package idgen provides Clock and IDGenerator adapters built on the standard
// library (crypto/rand for identifiers, time.Now for the clock). These are the
// concrete ports wired by bootstrap; tests may substitute fakes.
package idgen

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/rzv/agents-orchestrator/internal/domain"
	"github.com/rzv/agents-orchestrator/internal/ports"
)

// Compile-time interface checks.
var (
	_ ports.Clock       = (*SystemClock)(nil)
	_ ports.IDGenerator = (*RandomGenerator)(nil)
	_ ports.IDGenerator = (PrefixedGenerator)(nil)
)

// SystemClock returns the wall-clock time. It is the production Clock.
type SystemClock struct{}

// New returns a SystemClock.
func NewClock() *SystemClock { return &SystemClock{} }

// Now returns time.Now.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// idBytes is the entropy length (16 bytes = 128 bits) of a generated id.
const idBytes = 16

// RandomGenerator produces untyped hex identifiers from crypto/rand.
type RandomGenerator struct{}

// New returns a RandomGenerator.
func NewGenerator() *RandomGenerator { return &RandomGenerator{} }

// New returns a fresh 32-char hex id (128 bits of entropy).
func (RandomGenerator) New() (domain.ID, error) {
	b := make([]byte, idBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("idgen: generate id: %w", err)
	}
	return domain.ID(hex.EncodeToString(b)), nil
}

// PrefixedGenerator produces identifiers of the form "<prefix>_<hex>" so that
// stored ids are human-scannable (e.g. proj_, task_, sess_) while remaining
// collision-resistant. The prefix must be a short alphanumeric token.
type PrefixedGenerator func() (domain.ID, error)

// NewPrefixed returns an IDGenerator that emits "<prefix>_<hex>" ids.
func NewPrefixed(prefix string) PrefixedGenerator {
	g := RandomGenerator{}
	return func() (domain.ID, error) {
		id, err := g.New()
		if err != nil {
			return "", err
		}
		return domain.ID(prefix + "_" + string(id)), nil
	}
}

// New implements ports.IDGenerator so PrefixedGenerator satisfies the interface.
func (g PrefixedGenerator) New() (domain.ID, error) { return g() }
