package iceroot

import (
	"encoding/hex"
	"testing"
)

type keyOperationVector struct {
	Note  string `json:"note"`
	Input struct {
		Fields struct {
			Type    string `json:"type_name"`
			Sender  string `json:"sender"`
			Nonce   uint64 `json:"nonce,string"`
			Fee     string `json:"fee"`
			MemoHex string `json:"memo_hex"`
			Witness []struct {
				Member    uint8  `json:"member"`
				PublicKey string `json:"public_key"`
				Signature string `json:"signature"`
			} `json:"witness"`
			Body struct {
				PublicKey string `json:"public_key"`
				Proof     string `json:"proof"`
				Target    int    `json:"target"`
				Role      int    `json:"role"`
				Kind      int    `json:"kind"`
				Name      string `json:"name"`
				Keys      []struct {
					PublicKey string `json:"public_key"`
					Proof     string `json:"proof"`
				} `json:"keys"`
				Members []struct {
					PublicKey string `json:"public_key"`
				} `json:"members"`
				Threshold        uint8  `json:"threshold"`
				ShareBasisPoints uint16 `json:"share_basis_points"`
				IntervalDays     uint8  `json:"interval_days"`
				Payout           string `json:"payout"`
			} `json:"body"`
		} `json:"fields"`
	} `json:"input"`
	Output struct {
		ID       string `json:"txid"`
		Unsigned string `json:"u"`
		Signed   string `json:"t"`
	} `json:"output"`
}

// The key operations and a validator's operations of the frozen vectors (class I02, the records
// outside the genesis block) are rebuilt through the Go API from the fields of their description:
// the keys' proofs of possession are the stored ones, passed as IDProvenKey, and the stored witness
// entries are attached. The unsigned bytes, the id and the signed bytes are the core's.
func TestIDFrozenKeyOperations(t *testing.T) {
	chain := testChain(t, testSDK(t))
	seen := map[string]int{}
	for _, vector := range walletVectorLines[keyOperationVector](t, "I02-key-operations.jsonl") {
		t.Run(vector.Note, func(t *testing.T) {
			ctx := t.Context()
			fields := vector.Input.Fields
			body := fields.Body
			memo, err := hex.DecodeString(fields.MemoHex)
			if err != nil {
				t.Fatal(err)
			}
			options := IDDraftOptions{Memo: string(memo), Fee: &IDFee{Kind: "unchecked", Amount: fields.Fee}, Offline: &IDOfflineRules{AssetFees: true, Assets: true, TimeLocks: true, HTLC: true, Swaps: true}}
			var witnesses []IDWitness
			for _, witness := range fields.Witness {
				options.Signers = append(options.Signers, int(witness.Member))
				witnesses = append(witnesses, IDWitness{Member: witness.Member, PublicKey: witness.PublicKey, Signature: witness.Signature})
			}
			sender := walletAddress(t, chain, fields.Sender)
			proven := func(key, proof string) IDProvenKey { return IDProvenKey{PublicKey: key, Proof: proof} }
			var draft *IDDraft
			switch fields.Type {
			case "SECOND_KEY_REGISTER":
				draft, err = chain.DraftSecondKeyRegister(ctx, sender, fields.Nonce, proven(body.PublicKey, body.Proof), options)
			case "KEY_ROTATE":
				target := map[int]string{0: "account", 1: "second"}[body.Target]
				draft, err = chain.DraftKeyRotate(ctx, sender, fields.Nonce, target, proven(body.PublicKey, body.Proof), options)
			case "MULTISIG_REGISTER":
				var members []string
				for _, member := range body.Members {
					members = append(members, member.PublicKey)
				}
				draft, err = chain.DraftMultisigRegister(ctx, sender, fields.Nonce, body.Threshold, members, options)
			case "SHARE_DECLARE":
				draft, err = chain.DraftShareDeclare(ctx, sender, fields.Nonce, body.ShareBasisPoints, body.IntervalDays, walletAddress(t, chain, body.Payout), options)
			case "VALIDATOR_REGISTER":
				draft, err = chain.DraftValidatorRegister(ctx, sender, fields.Nonce, body.Name,
					proven(body.Keys[0].PublicKey, body.Keys[0].Proof), proven(body.Keys[1].PublicKey, body.Keys[1].Proof), options)
			case "VALIDATOR_UPDATE":
				slot := map[int]string{2: "consensus", 3: "node"}[body.Role]
				draft, err = chain.DraftValidatorUpdate(ctx, sender, fields.Nonce, slot, proven(body.PublicKey, body.Proof), options)
			case "VALIDATOR_RESIGN":
				kind := map[int]string{0: ResignTemporary, 1: ResignPermanent, 2: ResignRevoke}[body.Kind]
				draft, err = chain.DraftValidatorResign(ctx, sender, fields.Nonce, kind, options)
			default:
				t.Fatalf("unexpected operation %q", fields.Type)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer draft.Release(ctx)
			if draft.ID != vector.Output.ID || hex.EncodeToString(draft.UnsignedBytes) != vector.Output.Unsigned {
				t.Fatal("unsigned transaction differs from the frozen vector")
			}
			signed, err := draft.Attach(ctx, witnesses)
			if err != nil {
				t.Fatal(err)
			}
			if signed.ID != vector.Output.ID || hex.EncodeToString(signed.Bytes) != vector.Output.Signed {
				t.Fatal("signed transaction differs from the frozen vector")
			}
			read, err := chain.DecodeTransaction(ctx, signed.Bytes, nil)
			if err != nil {
				t.Fatal(err)
			}
			activity, err := read.Activity()
			if err != nil || activity.Label == "unknown operation" || read.ID != signed.ID {
				t.Fatalf("activity %+v %v", activity, err)
			}
			seen[fields.Type]++
		})
	}
	for _, kind := range []string{"SECOND_KEY_REGISTER", "KEY_ROTATE", "MULTISIG_REGISTER", "SHARE_DECLARE", "VALIDATOR_REGISTER", "VALIDATOR_UPDATE", "VALIDATOR_RESIGN"} {
		if seen[kind] == 0 {
			t.Errorf("%s: not replayed", kind)
		}
	}
}
