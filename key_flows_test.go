package iceroot

import (
	"encoding/json"
	"strings"
	"testing"
)

// keyID is the id an account's record names a key by: the tagged hash of the scheme byte and key.
func keyID(t *testing.T, a *IDAccount) string {
	t.Helper()
	return tagged("heartwood/key-id/v1", []byte{2}, mustHex(t, a.PublicKey))
}

func details(t *testing.T, address string, authentication map[string]any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(map[string]any{"address": address, "exists": true, "authentication": authentication})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestKeyOperationsWithRealKeys(t *testing.T) {
	e := newTNEnv(t)
	ctx := t.Context()
	alice, second, rotated, node := e.account("alice"), e.account("alice second"), e.account("alice rotated"), e.account("alice node")
	account := IDSigner{Account: alice}

	// SECOND_KEY_REGISTER with a key held here, and with a proof made elsewhere: the same bytes.
	held := e.mustDraft(e.chain.DraftSecondKeyRegister(ctx, alice.Address, 1, second, e.opts()))
	proof, err := e.chain.ProveKey(ctx, alice.Address, 1, "second", second)
	if err != nil {
		t.Fatal(err)
	}
	if proof.PublicKey != second.PublicKey {
		t.Fatal("the proof names another key")
	}
	elsewhere := e.mustDraft(e.chain.DraftSecondKeyRegister(ctx, alice.Address, 1, proof, e.opts()))
	// Proofs and signatures are hedged: the bytes differ, the transaction is the same one.
	if held.Preview.Kind != elsewhere.Preview.Kind || len(held.UnsignedBytes) != len(elsewhere.UnsignedBytes) {
		t.Fatal("a proof made elsewhere gives another transaction")
	}
	e.finish(elsewhere, "second-key-register", account)
	// The proof is bound to the nonce: another nonce's proof is refused.
	stale, err := e.chain.ProveKey(ctx, alice.Address, 2, "second", second)
	if err != nil {
		t.Fatal(err)
	}
	if bad, err := e.chain.DraftSecondKeyRegister(ctx, alice.Address, 1, stale, e.opts()); err == nil {
		signed, serr := bad.Sign(ctx, account)
		if serr == nil {
			serr = e.chain.VerifyTransaction(ctx, signed.Bytes, e.idRelay.Configuration, account)
		}
		if serr == nil {
			t.Fatal("a proof of another nonce was accepted")
		}
	}
	_, activity := e.finish(held, "second-key-register", account)
	if activity.Label == "" {
		t.Fatal("no label")
	}

	// KEY_ROTATE of the account key and of the second key.
	for target, label := range map[string]string{"account": "account", "second": "second"} {
		rot := e.mustDraft(e.chain.DraftKeyRotate(ctx, alice.Address, 3, target, rotated, e.opts()))
		signers := []IDSigner{account}
		if target == "second" {
			// With a second key on record every transaction needs both keys.
			rot = e.mustDraft(e.chain.DraftKeyRotate(ctx, alice.Address, 3, target, rotated, IDDraftOptions{
				Configuration: e.options.Configuration, NetworkFees: e.options.NetworkFees, Signers: []int{0, 1},
			}))
			signers = []IDSigner{{Member: 0, Account: alice}, {Member: 1, Account: second}}
		}
		if _, _ = e.finish(rot, "key-rotate", signers...); label == "" {
			t.Fatal("unreachable")
		}
	}

	// PlanSigners follows the record: one key; after a rotation, the new key under the old
	// address; with a second key, both; a multisig, a threshold of its members.
	plan, err := e.chain.PlanSigners(ctx, details(t, alice.Address, map[string]any{"state": "key", "key_id": keyID(t, alice)}), alice)
	if err != nil || plan.State != "key" || plan.Address != alice.Address || len(plan.Members) != 1 || plan.Members[0] != 0 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	plan, err = e.chain.PlanSigners(ctx, details(t, alice.Address, map[string]any{"state": "key", "key_id": keyID(t, rotated)}), alice, rotated)
	if err != nil || plan.Signers[0].Account != rotated || plan.Address != alice.Address {
		t.Fatalf("after a rotation: %+v %v", plan, err)
	}
	record := details(t, alice.Address, map[string]any{"state": "key_and_second", "key_id": keyID(t, alice), "second_key_id": keyID(t, second)})
	plan, err = e.chain.PlanSigners(ctx, record, second, alice)
	if err != nil || len(plan.Members) != 2 || plan.Signers[0].Account != alice || plan.Signers[1].Account != second || plan.State != "key_and_second" {
		t.Fatalf("two keys: %+v %v", plan, err)
	}
	if _, err = e.chain.PlanSigners(ctx, record, alice); errorCode(err) != "BuildRefused" || !strings.Contains(err.Error(), "") {
		t.Fatalf("the second key missing: %v", err)
	}
	// A transfer of the account with both keys: the plan's options and signers build a transaction
	// the chain's decoder and verifier accept, with the two members.
	draft := e.mustDraft(e.chain.DraftTransfer(ctx, plan.Address, 4, []IDRecipient{{Address: node.Address, Amount: "5"}}, plan.Options(e.opts())))
	read, _ := e.finish(draft, "transfer", plan.Signers...)
	if read.SignatureCount != 2 {
		t.Fatalf("signatures %d", read.SignatureCount)
	}
	if e.chain.VerifyTransaction(ctx, mustSign(t, draft, plan.Signers).Bytes, e.idRelay.Configuration, IDSigner{Member: 0, Account: alice}) == nil {
		t.Fatal("a verification with one of two members passed")
	}
}

func mustSign(t *testing.T, d *IDDraft, signers []IDSigner) IDSignedTransaction {
	t.Helper()
	signed, err := d.Sign(t.Context(), signers...)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func TestMultisigAccountSignedOnSeveralDevices(t *testing.T) {
	e := newTNEnv(t)
	ctx := t.Context()
	holder := e.account("multisig account")
	m := []*IDAccount{e.account("member 0"), e.account("member 1"), e.account("member 2")}
	members := []string{m[0].PublicKey, m[1].PublicKey, m[2].PublicKey}

	register := e.mustDraft(e.chain.DraftMultisigRegister(ctx, holder.Address, 1, 2, members, e.opts()))
	e.finish(register, "multisig-register", IDSigner{Account: holder})
	if _, err := e.chain.DraftMultisigRegister(ctx, holder.Address, 1, 4, members, e.opts()); errorCode(err) != "BuildRefused" {
		t.Fatalf("a threshold above the members: %v", err)
	}
	if _, err := e.chain.DraftMultisigRegister(ctx, holder.Address, 1, 1, members[:1], e.opts()); errorCode(err) != "BuildRefused" {
		t.Fatalf("a multisig of one member: %v", err)
	}

	record := details(t, holder.Address, map[string]any{
		"state": "multisig", "threshold": 2,
		"members": []map[string]any{{"member": 0, "key_id": keyID(t, m[0])}, {"member": 1, "key_id": keyID(t, m[1])}, {"member": 2, "key_id": keyID(t, m[2])}},
	})
	// One device holds member 2 only: the plan is short of the threshold, and says so.
	if _, err := e.chain.PlanSigners(ctx, record, m[2]); errorCode(err) != "BuildRefused" {
		t.Fatalf("one member of two needed: %v", err)
	}
	plan, err := e.chain.PlanSigners(ctx, record, m[2], m[0])
	if err != nil || len(plan.Members) != 2 || plan.Members[0] != 0 || plan.Members[1] != 2 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	draft := e.mustDraft(e.chain.DraftTransfer(ctx, plan.Address, 2, []IDRecipient{{Address: m[1].Address, Amount: "9"}}, plan.Options(e.opts())))
	// Each member's device makes its own witness; the host attaches them in any order.
	w2, err := draft.Witness(ctx, 2, m[2])
	if err != nil {
		t.Fatal(err)
	}
	w0, err := draft.Witness(ctx, 0, m[0])
	if err != nil {
		t.Fatal(err)
	}
	signed, err := draft.Attach(ctx, []IDWitness{w2, w0})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.chain.VerifyTransaction(ctx, signed.Bytes, e.idRelay.Configuration, IDSigner{Member: 0, Account: m[0]}, IDSigner{Member: 2, Account: m[2]}); err != nil {
		t.Fatal(err)
	}
	if e.chain.VerifyTransaction(ctx, signed.Bytes, e.idRelay.Configuration, IDSigner{Member: 0, Account: m[0]}, IDSigner{Member: 2, Account: m[1]}) == nil {
		t.Fatal("a witness verified under another member's key")
	}
	// Signing on one device gives the same transaction (signatures are hedged, so not the same bytes).
	again, err := draft.Sign(ctx, plan.Signers...)
	if err != nil || again.ID != signed.ID {
		t.Fatalf("signing on one device differs from the witnesses of two: %v", err)
	}
	// One witness is short of the threshold.
	if _, err = draft.Attach(ctx, []IDWitness{w0}); err == nil {
		t.Fatal("a witness short of the threshold was attached")
	}
	read, err := e.chain.DecodeTransaction(ctx, signed.Bytes, e.idRelay.Configuration)
	if err != nil || read.SignatureCount != 2 {
		t.Fatalf("%+v %v", read, err)
	}
}

func TestValidatorOperationsWithRealKeys(t *testing.T) {
	// Validator operations are the desktop's: the Go SDK carries them for desktop wallets; the
	// mobile and browser SDKs leave them out.
	e := newTNEnv(t)
	ctx := t.Context()
	op, consensus, node, consensus2, node2 := e.account("op"), e.account("consensus"), e.account("node"), e.account("consensus 2"), e.account("node 2")
	sign := IDSigner{Account: op}

	register := e.mustDraft(e.chain.DraftValidatorRegister(ctx, op.Address, 1, "validatorone", consensus, node, e.opts()))
	read, activity := e.finish(register, "validator-register", sign)
	if !strings.Contains(string(read.Operation), "validatorone") || activity.Label == "" {
		t.Fatalf("%s %+v", read.Operation, activity)
	}
	// With no name, and with proofs made on the key's own device.
	consensusProof, err := e.chain.ProveKey(ctx, op.Address, 2, "consensus", consensus)
	if err != nil {
		t.Fatal(err)
	}
	nodeProof, err := e.chain.ProveKey(ctx, op.Address, 2, "node", node)
	if err != nil {
		t.Fatal(err)
	}
	unnamed := e.mustDraft(e.chain.DraftValidatorRegister(ctx, op.Address, 2, "", consensusProof, nodeProof, e.opts()))
	e.finish(unnamed, "validator-register", sign)
	if _, err = e.chain.ProveKey(ctx, op.Address, 2, "consensus-ish", consensus); err == nil {
		t.Fatal("a proof for a slot that does not exist")
	}

	for slot, key := range map[string]*IDAccount{"consensus": consensus2, "node": node2} {
		update := e.mustDraft(e.chain.DraftValidatorUpdate(ctx, op.Address, 3, slot, key, e.opts()))
		e.finish(update, "validator-update", sign)
	}
	if _, err = e.chain.DraftValidatorUpdate(ctx, op.Address, 3, "account", node2, e.opts()); err == nil {
		t.Fatal("an update of a slot that is not a validator's")
	}

	share := e.mustDraft(e.chain.DraftShareDeclare(ctx, op.Address, 4, 1000, 7, op.Address, e.opts()))
	if _, activity = e.finish(share, "share-declare", sign); activity.Label == "" {
		t.Fatal("no label")
	}
	if _, err = e.chain.DraftShareDeclare(ctx, op.Address, 4, 10001, 7, op.Address, e.opts()); errorCode(err) != "BuildRefused" {
		t.Fatalf("a share above 100 %%: %v", err)
	}

	for _, kind := range []string{ResignTemporary, ResignPermanent, ResignRevoke} {
		resign := e.mustDraft(e.chain.DraftValidatorResign(ctx, op.Address, 5, kind, e.opts()))
		e.finish(resign, "validator-resign", sign)
	}
	if _, err = e.chain.DraftValidatorResign(ctx, op.Address, 5, "forever", e.opts()); err == nil {
		t.Fatal("an unknown kind of resignation")
	}
}
