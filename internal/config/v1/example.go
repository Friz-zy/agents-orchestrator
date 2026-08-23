package v1

import (
	"fmt"
)

// ExampleYAML returns the YAML configuration emitted by `agents init`. It is
// derived from Default() so the generated example is always valid against
// Validate() and the generated JSON Schema.
func ExampleYAML() ([]byte, error) {
	cfg := Default()
	header := "# Agents Orchestrator v1 configuration (ADR-010).\n" +
		"# This is the single config contract; no legacy compatibility.\n" +
		"# Validate with: agents config validate\n\n"
	body, err := MarshalYAML(cfg)
	if err != nil {
		return nil, fmt.Errorf("generate example: %w", err)
	}
	return append([]byte(header), body...), nil
}
