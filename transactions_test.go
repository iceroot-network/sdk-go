package iceroot

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type transferLineVector struct {
	Recipient string `json:"recipient"`
	Amount    string `json:"amount"`
}

type idTransactionVector struct {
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
				Outputs []transferLineVector `json:"outputs"`
				Amount  string               `json:"amount"`
				Votes   []struct {
					Validator   string `json:"validator"`
					BasisPoints uint16 `json:"basis_points"`
				} `json:"votes"`
				Name          string                 `json:"name"`
				Holder        string                 `json:"holder"`
				HolderNonce   uint64                 `json:"holder_nonce,string"`
				Expiry        uint32                 `json:"expiry"`
				Authorization []IDAuthorizationEntry `json:"authorization"`
			} `json:"body"`
		} `json:"fields"`
	} `json:"input"`
	Output struct {
		ID       string `json:"txid"`
		Unsigned string `json:"u"`
		Signed   string `json:"t"`
	} `json:"output"`
}

func walletVectorFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "vectors", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func walletVectorLines[T any](t *testing.T, name string) []T {
	t.Helper()
	var records []T
	for _, line := range bytes.Split(bytes.TrimSpace(walletVectorFile(t, name)), []byte{'\n'}) {
		var record T
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	return records
}

func walletAddress(t *testing.T, chain *IDChain, address string) string {
	t.Helper()
	text, err := chain.AddressText(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func walletOutputs(t *testing.T, chain *IDChain, lines []transferLineVector) []IDRecipient {
	t.Helper()
	outputs := make([]IDRecipient, 0, len(lines))
	for _, line := range lines {
		outputs = append(outputs, IDRecipient{
			Address: walletAddress(t, chain, line.Recipient), Amount: line.Amount,
		})
	}
	return outputs
}

func TestIDFrozenWalletTransactions(t *testing.T) {
	chain := testChain(t, testSDK(t))
	for _, vector := range walletVectorLines[idTransactionVector](t, "I02-transactions.jsonl") {
		t.Run(vector.Note, func(t *testing.T) {
			ctx := t.Context()
			fields := vector.Input.Fields
			memo, err := hex.DecodeString(fields.MemoHex)
			if err != nil {
				t.Fatal(err)
			}
			options := IDDraftOptions{Memo: string(memo), Fee: &IDFee{Kind: "unchecked", Amount: fields.Fee}}
			var witnesses []IDWitness
			for _, witness := range fields.Witness {
				options.Signers = append(options.Signers, int(witness.Member))
				witnesses = append(witnesses, IDWitness{
					Member: witness.Member, PublicKey: witness.PublicKey, Signature: witness.Signature,
				})
			}

			sender := walletAddress(t, chain, fields.Sender)
			body := fields.Body
			var draft *IDDraft
			switch fields.Type {
			case "TRANSFER":
				draft, err = chain.DraftTransfer(ctx, sender, fields.Nonce, walletOutputs(t, chain, body.Outputs), options)
			case "BURN":
				draft, err = chain.DraftBurn(ctx, sender, fields.Nonce, body.Amount, options)
			case "VOTE":
				var votes []IDVoteEntry
				for _, vote := range body.Votes {
					votes = append(votes, IDVoteEntry{Validator: vote.Validator, BasisPoints: vote.BasisPoints})
				}
				slices.Reverse(votes)
				draft, err = chain.DraftVote(ctx, sender, fields.Nonce, votes, options)
			case "NAME_REGISTER":
				draft, err = chain.DraftNameRegister(ctx, sender, fields.Nonce, body.Name, options)
			case "NAME_CLAIM":
				request := IDNameAuthorizationRequest{
					Name: body.Name, Holder: walletAddress(t, chain, body.Holder), Claimant: sender,
					HolderNonce: body.HolderNonce, Expiry: body.Expiry,
				}
				authorization := IDNameAuthorization{IDNameAuthorizationRequest: request, Entries: body.Authorization}
				draft, err = chain.DraftNameClaim(ctx, sender, authorization, body.HolderNonce, 1, options)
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
			if draft.Preview.Sender != sender || draft.Preview.Nonce != fields.Nonce || draft.Preview.Fee != fields.Fee {
				t.Fatalf("preview = %+v", draft.Preview)
			}
			signed, err := draft.Attach(ctx, witnesses)
			if err != nil {
				t.Fatal(err)
			}
			if signed.ID != vector.Output.ID || hex.EncodeToString(signed.Bytes) != vector.Output.Signed {
				t.Fatal("signed transaction differs from the frozen vector")
			}
		})
	}
}

// The vector signer uses all-zero auxiliary randomness. The production constructor uses the
// system's cryptographic randomness. This reader is installed only in this test's private runtime.
type vectorRandomness struct{}

func (vectorRandomness) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func vectorSDK(t *testing.T) *SDK {
	t.Helper()
	s, err := newSDKWithRandom(t.Context(), core, vectorRandomness{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

func TestIDFrozenNameAuthorization(t *testing.T) {
	s := vectorSDK(t)
	type record struct {
		Input struct {
			Name        string `json:"name"`
			Holder      string `json:"holder"`
			Recipient   string `json:"recipient"`
			HolderNonce uint64 `json:"holder_nonce,string"`
			Expiry      uint32 `json:"expiry"`
			Context     string `json:"context"`
		} `json:"input"`
		Output struct {
			Message string `json:"message"`
		} `json:"output"`
	}
	var claim idTransactionVector
	for _, candidate := range walletVectorLines[idTransactionVector](t, "I02-transactions.jsonl") {
		if candidate.Input.Fields.Type == "NAME_CLAIM" {
			claim = candidate
			break
		}
	}
	if claim.Output.ID == "" {
		t.Fatal("missing frozen claim")
	}
	for _, vector := range walletVectorLines[record](t, "I03-name-authorization.jsonl") {
		t.Run(vector.Input.Name, func(t *testing.T) {
			ctx := t.Context()
			input := vector.Input
			chain := idChain(t, s, "iceroot-devnet", input.Context)
			request := IDNameAuthorizationRequest{
				Name: input.Name, Holder: walletAddress(t, chain, input.Holder),
				Claimant: walletAddress(t, chain, input.Recipient), HolderNonce: input.HolderNonce, Expiry: input.Expiry,
			}
			draft, err := chain.DraftNameAuthorization(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			defer draft.Release(ctx)
			if draft.Preview != request || hex.EncodeToString(draft.SigningPayload) != vector.Output.Message {
				t.Fatal("authorization draft differs from the frozen vector")
			}
			if input.Name != claim.Input.Fields.Body.Name {
				return
			}
			holder := idAccount(t, s, chain, "heartwood vector seed/alice")
			claimant := idAccount(t, s, chain, "heartwood vector seed/dave")
			if holder.Address != request.Holder || claimant.Address != request.Claimant {
				t.Fatal("the test keys do not match the recorded accounts")
			}
			authorization, err := draft.SignNameAuthorization(ctx, IDSigner{Account: holder})
			if err != nil {
				t.Fatal(err)
			}
			if authorization.IDNameAuthorizationRequest != request || !slices.Equal(authorization.Entries, claim.Input.Fields.Body.Authorization) {
				t.Fatal("authorization signature differs from the frozen claim")
			}
			o := IDDraftOptions{Fee: &IDFee{Kind: "unchecked", Amount: claim.Input.Fields.Fee}}
			if _, err := chain.DraftNameClaim(ctx, claimant.Address, authorization, request.HolderNonce+1, 1, o); errorCode(err) != "BuildRefused" {
				t.Fatalf("stale authorization = %v", err)
			}
			if _, err := chain.DraftNameClaim(ctx, claimant.Address, authorization, request.HolderNonce, uint64(request.Expiry), o); errorCode(err) != "BuildRefused" {
				t.Fatalf("expired authorization = %v", err)
			}
			claimDraft, err := chain.DraftNameClaim(ctx, claimant.Address, authorization, request.HolderNonce, 1, o)
			if err != nil {
				t.Fatal(err)
			}
			defer claimDraft.Release(ctx)
			signed, err := claimDraft.Sign(ctx, IDSigner{Account: claimant})
			if err != nil {
				t.Fatal(err)
			}
			if signed.ID != claim.Output.ID || hex.EncodeToString(signed.Bytes) != claim.Output.Signed {
				t.Fatal("claim signed by the SDK differs from the frozen vector")
			}
		})
	}
}

func TestIDFrozenAssetTransfer(t *testing.T) {
	var vector struct {
		Input struct {
			Transaction struct {
				Sender string `json:"sender"`
				Nonce  uint64 `json:"nonce"`
				Body   struct {
					Items []transferLineVector `json:"items"`
				} `json:"body"`
			} `json:"transaction"`
		} `json:"input"`
		Output struct {
			Fee      string                       `json:"fee"`
			ID       string                       `json:"txid"`
			Unsigned string                       `json:"unsigned_hex"`
			Signed   string                       `json:"tx_hex"`
			Balances map[string]map[string]string `json:"balance_changes"`
		} `json:"output"`
	}
	if err := json.Unmarshal(walletVectorFile(t, "asset-transfer.json"), &vector); err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Keys map[string]struct {
			Address string `json:"address"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(walletVectorFile(t, "ac-keys.json"), &catalog); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	s := vectorSDK(t)
	// The asset vector generator's default chain in seedbed/params.py uses bytes 0 through 31.
	genesis := make([]byte, 32)
	for i := range genesis {
		genesis[i] = byte(i)
	}
	chain := idChain(t, s, "iceroot-devnet", hex.EncodeToString(genesis))
	transaction := vector.Input.Transaction
	sender := walletAddress(t, chain, catalog.Keys["account/"+transaction.Sender].Address)
	var asset string
	for id, change := range vector.Output.Balances[transaction.Body.Items[0].Recipient] {
		if change == "+"+transaction.Body.Items[0].Amount {
			asset = id
		}
	}
	if asset == "" {
		t.Fatal("the frozen balance changes do not identify the transferred asset")
	}
	for i := range transaction.Body.Items {
		item := &transaction.Body.Items[i]
		item.Recipient = catalog.Keys["account/"+item.Recipient].Address
	}
	outputs := walletOutputs(t, chain, transaction.Body.Items)
	options := IDDraftOptions{Fee: &IDFee{Kind: "unchecked", Amount: vector.Output.Fee}}
	if _, err := chain.DraftAssetTransfer(ctx, sender, transaction.Nonce, asset, outputs, options); errorCode(err) != "BuildRefused" || idReason(err) != "asset_not_accepted" {
		t.Fatalf("asset draft before release = %v", err)
	}

	options.Assets = true
	draft, err := chain.DraftAssetTransfer(ctx, sender, transaction.Nonce, asset, outputs, options)
	if err != nil {
		t.Fatal(err)
	}
	defer draft.Release(ctx)
	if draft.ID != vector.Output.ID || hex.EncodeToString(draft.UnsignedBytes) != vector.Output.Unsigned {
		t.Fatal("unsigned asset transaction differs from the frozen vector")
	}
	account := idAccount(t, s, chain, "heartwood ac vector seed/account/"+transaction.Sender)
	if sender != account.Address {
		t.Fatal("the test key does not match the recorded sender")
	}
	signed, err := draft.Sign(ctx, IDSigner{Account: account})
	if err != nil {
		t.Fatal(err)
	}
	if signed.ID != vector.Output.ID || hex.EncodeToString(signed.Bytes) != vector.Output.Signed {
		t.Fatal("signed asset transaction differs from the frozen vector")
	}
}

func TestIDDraftUsesCheckedFees(t *testing.T) {
	ctx := t.Context()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", finGenesis)
	account := idAccount(t, s, chain, "draft fee check")
	configuration := finFixture(t, "network-configuration.full-milestone.answer.json")
	fees := finFixture(t, "network-fees.answer.json")
	var recorded struct {
		Estimates []struct {
			Fee string `json:"fee"`
		} `json:"estimates"`
	}
	if err := json.Unmarshal(fees, &recorded); err != nil {
		t.Fatal(err)
	}
	outputs := []IDRecipient{{Address: account.Address, Amount: "1"}}
	// The recorded estimate is for a 5,426-byte transfer, including a 12-byte memo.
	options := IDDraftOptions{Configuration: configuration, NetworkFees: fees, Memo: strings.Repeat("x", 12)}
	draft, err := chain.DraftTransfer(ctx, account.Address, 1, outputs, options)
	if err != nil {
		t.Fatal(err)
	}
	defer draft.Release(ctx)
	if len(recorded.Estimates) != 1 || draft.Preview.Fee != recorded.Estimates[0].Fee {
		t.Fatalf("fee = %s, fixture estimates = %+v", draft.Preview.Fee, recorded.Estimates)
	}
	options.Configuration = finFixture(t, "network-configuration.other-genesis.answer.json")
	if _, err := chain.DraftTransfer(ctx, account.Address, 1, outputs, options); errorCode(err) != "WrongChain" {
		t.Fatalf("configuration from another chain = %v", err)
	}
}
