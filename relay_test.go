package iceroot

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

var tnStamp = map[string]any{"index": 1, "hash": tnGenesis}

func tnAnswer(extra map[string]any) map[string]any {
	answer := map[string]any{"block_identifier": tnStamp, "timestamp": 1797012000000}
	for k, v := range extra {
		answer[k] = v
	}
	return answer
}

// The relay's reads of an account and its locks, and the submission, over the Go transport and the
// module, against a local relay that answers as the node's API does.
func TestRelayReadsAndSubmission(t *testing.T) {
	e := newTNEnv(t)
	ctx := t.Context()
	alice, bob := e.account("alice"), e.account("bob")
	asset := strings.Repeat("a1", 32)
	lockID := strings.Repeat("e5", 32)
	currency := map[string]any{"symbol": "GOLD", "decimals": 6, "metadata": map[string]any{"asset_id": asset}}

	e.relay.set("/account/details", tnAnswer(map[string]any{
		"address": alice.Address, "exists": true, "ever_validator": false, "nonce": "7", "mempool_nonce": "9",
		"authentication": map[string]any{"state": "key", "key_id": keyID(t, alice)},
		"locks":          map[string]any{"as_recipient": []any{}, "as_sender": []any{}, "recipient_count": 0, "sender_count": 0},
	}))
	got, raw, err := e.idRelay.AccountDetails(ctx, e.transport, alice.Address)
	if err != nil {
		t.Fatal(err)
	}
	if got.Nonce != 7 || got.MempoolNonce != 9 || !got.Exists || got.Address != alice.Address {
		t.Fatalf("details %+v", got)
	}
	if request := e.relay.last("/account/details"); !strings.Contains(request.Body, alice.Address) {
		t.Fatalf("the request: %s", request.Body)
	}
	// The raw answer is what the signer plan reads.
	plan, err := e.chain.PlanSigners(ctx, raw, alice)
	if err != nil || plan.Address != alice.Address || plan.State != "key" {
		t.Fatalf("plan %+v %v", plan, err)
	}

	e.relay.set("/account/locks", tnAnswer(map[string]any{
		"locks": []any{map[string]any{
			"lock_id": lockID, "kind": "time-lock", "role": "recipient", "currency": currency, "amount": "5000000",
			"sender": alice.Address, "recipient": bob.Address, "claimable_now": true,
			"state": "open", "created": map[string]any{"transaction_identifier": map[string]any{"hash": strings.Repeat("d4", 32)}, "height": 1},
			"unlock_slot": 100, "unlock_time": 600,
		}},
		"total_count": 1,
	}))
	locks, err := e.idRelay.AccountLocks(ctx, e.transport, bob.Address, IDLockQuery{Role: LockRoleRecipient, Kind: LockKindTimeLock, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(locks.Locks) != 1 || locks.Locks[0].LockID != lockID || !locks.Locks[0].ClaimableNow || locks.Locks[0].Currency.Metadata.AssetID != asset || locks.Locks[0].Amount != "5000000" {
		t.Fatalf("locks %+v", locks)
	}
	var asked map[string]any
	if err = json.Unmarshal([]byte(e.relay.last("/account/locks").Body), &asked); err != nil || asked["role"] != "recipient" || asked["kind"] != "time-lock" {
		t.Fatalf("the locks request: %v %v", asked, err)
	}

	e.relay.set("/lock", tnAnswer(map[string]any{"lock": map[string]any{
		"lock_id": lockID, "kind": "time-lock", "currency": currency, "amount": "5000000",
		"sender": alice.Address, "recipient": bob.Address, "state": "open",
		"created": map[string]any{"transaction_identifier": map[string]any{"hash": strings.Repeat("d4", 32)}, "height": 1},
		"closed":  nil, "secret": nil, "unlock_slot": 100, "unlock_time": 600,
	}}))
	lock, err := e.idRelay.Lock(ctx, e.transport, lockID)
	if err != nil || lock.LockID != lockID || lock.Kind != "time-lock" || lock.State != "open" || lock.UnlockSlot == nil || *lock.UnlockSlot != 100 {
		t.Fatalf("lock %+v %v", lock, err)
	}

	// The submission of a signed transfer, accepted and broadcast.
	draft := e.mustDraft(e.chain.DraftTransfer(ctx, alice.Address, 8, []IDRecipient{{Address: bob.Address, Amount: "1"}}, e.opts()))
	signed, err := draft.Sign(ctx, IDSigner{Account: alice})
	if err != nil {
		t.Fatal(err)
	}
	e.relay.set("/transaction/submit", map[string]any{
		"accepted": []any{map[string]any{"hash": signed.ID}}, "broadcast": []any{map[string]any{"hash": signed.ID}},
		"excess": []any{}, "invalid": []any{},
	})
	answer, err := e.idRelay.Submit(ctx, e.transport, signed)
	if err != nil {
		t.Fatal(err)
	}
	var verdict struct {
		Accepted []struct{ Hash string } `json:"accepted"`
	}
	if err = json.Unmarshal(answer, &verdict); err != nil || len(verdict.Accepted) != 1 || verdict.Accepted[0].Hash != signed.ID {
		t.Fatalf("the verdict %s %v", answer, err)
	}
	if body := e.relay.last("/transaction/submit").Body; !strings.Contains(body, hexOf(signed.Bytes)) {
		t.Fatal("the transaction's bytes were not sent")
	}
}

func hexOf(b []byte) string { return strings.ToLower(hex.EncodeToString(b)) }

// A hash lock is refunded only once its expiry is final, and an early refund is refused clearly,
// before anything is built, with the node's own name (htlc_not_expired) in the sdk-rust spelling.
func TestIDLockRefundWaitsForFinalExpiry(t *testing.T) {
	yes, no := true, false
	height := uint64(1200)
	open := IDLock{Kind: LockKindHTLC, State: "open", ExpiryHeight: &height}

	cases := []struct {
		name    string
		lock    IDLock
		problem string
	}{
		{"expiry final", withFinal(open, &yes), ""},
		{"expiry passed by the tip only", withFinal(open, &no), "htlc-not-expired"},
		{"the relay does not say", open, "htlc-not-expired"},
		{"a time lock", IDLock{Kind: LockKindTimeLock, State: "open"}, "escrow-kind-mismatch"},
		{"already refunded", IDLock{Kind: LockKindHTLC, State: "refunded", ExpiryFinal: &yes}, "escrow-entry-not-found"},
		{"already claimed", IDLock{Kind: LockKindHTLC, State: "claimed", ExpiryFinal: &yes}, "escrow-entry-not-found"},
	}
	for _, c := range cases {
		err := c.lock.CheckRefund()
		if c.problem == "" {
			if err != nil || !c.lock.RefundOpen() {
				t.Fatalf("%s: %v, RefundOpen %v", c.name, err, c.lock.RefundOpen())
			}
			continue
		}
		if problemOf(err) != c.problem || c.lock.RefundOpen() {
			t.Fatalf("%s: %v (problem %q), RefundOpen %v", c.name, err, problemOf(err), c.lock.RefundOpen())
		}
	}
	err := withFinal(open, &no).CheckRefund()
	var refused *Error
	if !asError(err, &refused) || !strings.Contains(refused.Message, "1200") || !strings.Contains(refused.Message, "final") || !strings.Contains(string(refused.Details), `"expiry_height":"1200"`) || !strings.Contains(string(refused.Details), `"expiry_final":false`) {
		t.Fatalf("the refusal does not say what to wait for: %v", err)
	}
}

func withFinal(lock IDLock, final *bool) IDLock {
	lock.ExpiryFinal = final
	return lock
}
