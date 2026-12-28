package iceroot

import (
	"encoding/json"
	"strings"
	"testing"
)

// The members that signed are numbers in the JSON of a summary, as in the answers they came from.
func TestSummariesWriteMembersAsNumbers(t *testing.T) {
	for want, members := range map[string]IDMembers{`[0]`: {0}, `[0,2]`: {0, 2}, `[]`: {}, `null`: nil} {
		for name, value := range map[string]any{"members": IDTransactionSummary{Members: members}, "signers": IDOfferSummary{Signers: members}} {
			text, err := json.Marshal(value)
			if err != nil || !strings.Contains(string(text), `"`+name+`":`+want) {
				t.Errorf("%s of %v: %s %v", name, []uint8(members), text, err)
			}
		}
	}
	// What was stored before is still read, and so is the list of numbers.
	for _, text := range []string{`{"signers":"AAI="}`, `{"signers":[0,2]}`} {
		var summary IDOfferSummary
		if err := json.Unmarshal([]byte(text), &summary); err != nil || string(summary.Signers) != "\x00\x02" {
			t.Errorf("%s: %v %v", text, []uint8(summary.Signers), err)
		}
	}
}
