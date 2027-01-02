package iceroot

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
)

// JSON text that a caller passes on, such as a saved answer of a relay, can be cut short, empty or a
// proxy's HTML page. That is a wrong argument like any other: an *Error with the code
// InvalidArgument, not a bare error of Go's JSON package that a switch on Code never sees.
func TestAnArgumentThatIsNotJSONIsInvalidArgument(t *testing.T) {
	e := newTNEnv(t)
	ctx := t.Context()
	alice := e.account("alice")
	draft := e.mustDraft(e.chain.DraftTransfer(ctx, alice.Address, 1, []IDRecipient{{Address: alice.Address, Amount: "1"}}, e.opts()))
	defer draft.Release(ctx)
	signed, err := draft.Sign(ctx, IDSigner{Account: alice})
	if err != nil {
		t.Fatal(err)
	}
	swap := func(text json.RawMessage) error {
		_, err := e.chain.SwapOffer(ctx, signed.Bytes, text)
		return err
	}
	calls := map[string]func(text json.RawMessage) error{
		"PlanSigners": func(text json.RawMessage) error {
			_, err := e.chain.PlanSigners(ctx, text, alice)
			return err
		},
		"DecodeTransaction": func(text json.RawMessage) error {
			_, err := e.chain.DecodeTransaction(ctx, signed.Bytes, text)
			return err
		},
		"SwapOffer": swap,
		"a draft's Configuration": func(text json.RawMessage) error {
			options := e.opts()
			options.Configuration = text
			_, err := e.chain.DraftTransfer(ctx, alice.Address, 1, []IDRecipient{{Address: alice.Address, Amount: "1"}}, options)
			return err
		},
		"a draft's NetworkFees": func(text json.RawMessage) error {
			options := e.opts()
			options.NetworkFees = text
			_, err := e.chain.DraftTransfer(ctx, alice.Address, 1, []IDRecipient{{Address: alice.Address, Amount: "1"}}, options)
			return err
		},
	}
	whole := string(e.idRelay.Configuration)
	for name, call := range calls {
		for _, text := range []string{whole[:len(whole)/2], "<html>502 Bad Gateway</html>", "{} {}"} {
			err := call(json.RawMessage(text))
			var sdkErr *Error
			if !errors.As(err, &sdkErr) || sdkErr.Code != "InvalidArgument" {
				t.Errorf("%s: %.20q gave %T %v, want InvalidArgument", name, text, err, err)
			}
		}
	}
	if _, err := e.idRelay.Read(ctx, e.transport, "accountBalance", map[string]any{"address": alice.Address, "block": map[string]any{"index": math.NaN()}}); errorCode(err) != "InvalidArgument" {
		t.Errorf("a height that is NaN gave %T %v, want InvalidArgument", err, err)
	}
	// The runtime goes on: nothing reached it.
	if _, err := e.chain.DecodeTransaction(ctx, signed.Bytes, e.idRelay.Configuration); err != nil {
		t.Fatal(err)
	}
}
