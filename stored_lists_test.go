package iceroot

import (
	"encoding/json"
	"testing"
)

// An empty list and a list that the node left out are two answers: AssetTotals is nil before the
// asset layer is in force, and Peers when the node does not disclose them. Writing an answer as JSON
// and reading it back keeps the two apart.
func TestAnEmptyListOfAnAnswerStaysWhenItIsStored(t *testing.T) {
	stored := func(t *testing.T, in, out any) {
		t.Helper()
		text, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(text, out); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, member string
		missing      bool
	}{{"left out", "", true}, {"empty", `,"asset_totals":[]`, false}} {
		t.Run("asset totals "+c.name, func(t *testing.T) {
			read, err := ParseNodeTransaction(json.RawMessage(`{"transaction_identifier":{"hash":"a1"},"operations":[],"metadata":{"nonce":"1"` + c.member + `}}`))
			if err != nil {
				t.Fatal(err)
			}
			var back IDNodeTransaction
			stored(t, read, &back)
			if (read.Metadata.AssetTotals == nil) != c.missing || (back.Metadata.AssetTotals == nil) != c.missing {
				t.Errorf("read %#v, stored and read again %#v", read.Metadata.AssetTotals, back.Metadata.AssetTotals)
			}
		})
	}
	for _, c := range []struct {
		name, member string
		missing      bool
	}{{"left out", "", true}, {"empty", `,"peers":[]`, false}} {
		t.Run("peers "+c.name, func(t *testing.T) {
			var read, back IDNetworkStatus
			if err := json.Unmarshal([]byte(`{"current_block_timestamp":1`+c.member+`}`), &read); err != nil {
				t.Fatal(err)
			}
			stored(t, read, &back)
			if (read.Peers == nil) != c.missing || (back.Peers == nil) != c.missing {
				t.Errorf("read %#v, stored and read again %#v", read.Peers, back.Peers)
			}
		})
	}
}
