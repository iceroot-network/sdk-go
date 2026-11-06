package iceroot

import (
	"context"
	"encoding/json"
)

// Vote calls the Rust vote library. Structured arguments use its canonical JSON schema.
// first, second and third follow the shared binding: select(snapshot, request),
// evaluate(snapshot, mode), check(selection, snapshot), validate(entries, rules, voter),
// split(validators), voter(snapshot, address), or validateSnapshot(snapshot).
func (s *SDK) Vote(ctx context.Context, operation, first, second, third string) (json.RawMessage, error) {
	var out json.RawMessage
	err := s.call(ctx, "vote", map[string]any{"operation": operation, "first": first, "second": second, "third": third}, &out)
	return out, err
}
