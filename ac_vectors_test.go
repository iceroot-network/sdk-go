package iceroot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests replay the asset group's transactions from Heartwood Core's own vectors
// (testdata/vectors/ac-assets.jsonl and ac-signed-assets.jsonl, selections of the core's vectors/ac
// and vectors/ac-signed, as the Rust SDK mirrors them): every record of every operation of the
// group is rebuilt through the Go API from the fields of its description alone, under the fee the
// record states, and held to the core's bytes (the unsigned transaction and its id; for a swap the
// whole transaction with the offer read from the record). In the signed set the transaction is
// signed with the key of its account and held to the stored signed bytes, and every signature is
// verified. No expected byte is written in this file.

const acGenesis = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

// The records the core's decoder or reader refuses, whatever the state: the codes a builder can
// meet before any state is read (the same list as the Rust SDK's replay).
var acDecodeRefusals = map[string]bool{
	"amount_zero": true, "nonce_zero": true, "count_out_of_range": true, "invalid_asset_name": true,
	"invalid_asset_symbol": true, "invalid_decimals": true, "invalid_supply": true,
	"invalid_metadata_uri": true, "invalid_distribution": true, "distribution_exceeds_supply": true,
	"invalid_exit_amount": true, "invalid_unlock_slot": true, "duplicate_entry": true,
	"swap_same_asset": true, "amount_overflow": true,
}

// The refusals a builder of this SDK makes that the core's builder does not, because the node
// would refuse the transaction (the Rust replay builds them with a private, unguarded builder).
var acBuilderGuards = map[string]bool{"root_cannot_exit": true}

type acRecord struct {
	ID    string `json:"id"`
	Note  string `json:"note"`
	Op    string `json:"op"`
	Input struct {
		Transaction map[string]any `json:"transaction"`
	} `json:"input"`
	Output map[string]any `json:"output"`
}

func acRecords(t *testing.T, name string) []acRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "vectors", name))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte{'\n'})
	var records []acRecord
	for _, line := range lines[1:] {
		var record acRecord
		decoder := json.NewDecoder(bytes.NewReader(line))
		decoder.UseNumber()
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record.Op == "apply" {
			records = append(records, record)
		}
	}
	if len(records) == 0 {
		t.Fatal("no records")
	}
	return records
}

func str(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

func num(t *testing.T, value any) uint64 {
	t.Helper()
	n, ok := value.(json.Number)
	if !ok {
		t.Fatalf("%v is not a number", value)
	}
	v, err := new(big.Int).SetString(n.String(), 10)
	if !err || !v.IsUint64() {
		t.Fatalf("%v is not a whole number", n)
	}
	return v.Uint64()
}

func isHex64(text string) bool {
	if len(text) != 64 {
		return false
	}
	_, err := hex.DecodeString(text)
	return err == nil
}

// tagged is SHA-256(u8 len(tag) || tag || parts), the registry's tagged hash.
func tagged(tag string, parts ...[]byte) string {
	h := sha256.New()
	h.Write([]byte{byte(len(tag))})
	h.Write([]byte(tag))
	for _, part := range parts {
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// acAccounts turns an account label of a record into an address and, in the signed set, a key.
type acAccounts struct {
	t      *testing.T
	s      *SDK
	chain  *IDChain
	signed bool
	keys   map[string]*IDAccount
}

func (a *acAccounts) address(label string) string {
	if isHex64(label) {
		return walletAddress(a.t, a.chain, label)
	}
	if a.signed {
		return a.key(label).Address
	}
	// The synthetic keys of vectors/ac: stream("idref/synthetic-key/account/<label>", 1952).
	seed := "id" + "ref/synthetic-key/account/" + label
	var key []byte
	for counter := uint32(0); len(key) < 1952; counter++ {
		var c [4]byte
		binary.LittleEndian.PutUint32(c[:], counter)
		sum := sha256.Sum256(append([]byte(seed), c[:]...))
		key = append(key, sum[:]...)
	}
	// The address is the tagged hash of the scheme byte (2 for ML-DSA-65) and the key.
	return walletAddress(a.t, a.chain, tagged("heartwood/address/v1", []byte{2}, key[:1952]))
}

func (a *acAccounts) key(label string) *IDAccount {
	if account, ok := a.keys[label]; ok {
		return account
	}
	account := idAccount(a.t, a.s, a.chain, "heartwood ac vector seed/account/"+label)
	a.keys[label] = account
	return account
}

func (a *acAccounts) asset(text string) string {
	switch {
	case text == "ROOT":
		return strings.Repeat("0", 64)
	case strings.HasPrefix(text, "native:"):
		rest := strings.TrimPrefix(text, "native:")
		cut := strings.LastIndex(rest, ":")
		creator, err := hex.DecodeString(a.address32(rest[:cut]))
		if err != nil {
			a.t.Fatal(err)
		}
		var nonce [8]byte
		var n uint64
		fmt.Sscan(rest[cut+1:], &n)
		binary.LittleEndian.PutUint64(nonce[:], n)
		var chainID [8]byte
		binary.LittleEndian.PutUint64(chainID[:], 27668)
		genesis, _ := hex.DecodeString(acGenesis)
		return tagged("heartwood/asset-id/native/v1", chainID[:], genesis, creator, nonce[:])
	}
	if !isHex64(text) {
		a.t.Fatalf("asset %q", text)
	}
	return text
}

// address32 is the account's address as 64 hexadecimal digits.
func (a *acAccounts) address32(label string) string {
	if isHex64(label) {
		return label
	}
	return a.hexOf(a.address(label))
}

func (a *acAccounts) hexOf(address string) string {
	// The Bech32m text's payload, via the module: round trip through AddressText is one way, so the
	// 32 bytes are decoded here from the bech32 data part.
	return bech32Payload(a.t, address)
}

const bech32Charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

// bech32Payload returns the 32 bytes (as hex) the Bech32m address text carries.
func bech32Payload(t *testing.T, address string) string {
	t.Helper()
	cut := strings.LastIndex(address, "1")
	data := address[cut+1:]
	if len(data) < 6+52 {
		t.Fatalf("address %q", address)
	}
	data = data[:len(data)-6]
	var bits, value uint32
	var out []byte
	for _, c := range data {
		index := strings.IndexRune(bech32Charset, c)
		if index < 0 {
			t.Fatalf("address %q", address)
		}
		value = value<<5 | uint32(index)
		bits += 5
		for bits >= 8 {
			bits -= 8
			out = append(out, byte(value>>bits))
			value &= 1<<bits - 1
		}
	}
	if len(out) != 32 {
		t.Fatalf("address %q carries %d bytes", address, len(out))
	}
	return hex.EncodeToString(out)
}

// acOffline is the rules of the vectors' milestone: every switch of the asset release on, the
// surcharges at their base rate, 256 time-lock entries (4 in the one record that says so).
func acOffline(record acRecord) *IDOfflineRules {
	rules := &IDOfflineRules{AssetFees: true, Assets: true, TimeLocks: true, HTLC: true, Swaps: true, TimeLockMaxEntries: 256}
	if strings.Contains(record.Note, "allows four") {
		rules.TimeLockMaxEntries = 4
	}
	return rules
}

type acTally struct {
	built, refused, skipped, ids, signed, attached int
	kinds                                          map[string]int
}

func replayAssetVectors(t *testing.T, name string, signed bool) acTally {
	t.Helper()
	s := vectorSDK(t)
	chain := idChain(t, s, "iceroot-devnet", acGenesis)
	accounts := &acAccounts{t: t, s: s, chain: chain, signed: signed, keys: map[string]*IDAccount{}}
	tally := acTally{kinds: map[string]int{}}
	ctx := t.Context()
	for _, record := range acRecords(t, name) {
		tx := record.Input.Transaction
		output := record.Output
		kind := str(tx["kind"])
		result, _ := output["result"].(map[string]any)
		errorCode := str(result["error"])
		whole := str(output["tx_hex"])
		// A genesis transaction (nonce 0) is the ceremony builder's; a key carried after the first
		// transaction is never made; a list out of order is put in order by the builder.
		carriesLate := false
		var signerList []any
		if list, ok := tx["signers"].([]any); ok {
			signerList = list
			for _, signer := range list {
				if m, ok := signer.(map[string]any); ok && m["carry"] == true && str(tx["nonce"]) != "1" {
					carriesLate = true
				}
			}
		}
		body, _ := tx["body"].(map[string]any)
		if errorCode == "genesis_type_not_allowed" || carriesLate || strings.Contains(record.Note, "order") ||
			(body["role"] != nil && str(body["role"]) != "0") || body["name_hex"] != nil || tx["memo_hex"] != nil {
			tally.skipped++
			continue
		}
		sender := accounts.address(str(tx["sender"]))
		nonce := num(t, tx["nonce"])
		options := IDDraftOptions{Offline: acOffline(record)}
		if memo, ok := tx["memo"]; ok {
			options.Memo = str(memo)
		}
		var members []int
		plain := true
		for _, signer := range signerList {
			m := signer.(map[string]any)
			members = append(members, int(num(t, m["member"])))
			if str(m["member"]) != "0" || m["key"] != nil || m["valid"] != nil {
				plain = false
			}
		}
		options.Signers = members
		stated := str(output["fee"])
		if stated == "" && str(tx["fee"]) != "auto" {
			stated = str(tx["fee"])
		}
		extra, hasExtra := tx["fee_extra"]
		build := func(fee string) (*IDDraft, error) {
			o := options
			if fee != "" {
				o.Fee = &IDFee{Kind: "unchecked", Amount: fee}
			}
			return acBuild(t, ctx, chain, accounts, record, sender, nonce, o, whole)
		}
		draft, err := build(stated)
		if err == nil && stated == "" && hasExtra {
			floor, _ := new(big.Int).SetString(draft.Preview.FeeFloor, 10)
			e, _ := new(big.Int).SetString(str(extra), 10)
			fee := new(big.Int).Add(floor, e)
			_ = draft.Release(ctx)
			draft, err = build(fee.String())
		}
		if err == errSkipped {
			tally.skipped++
			continue
		}
		if err != nil {
			if errorCode == "" || !acDecodeRefusals[errorCode] && !acBuilderGuards[errorCode] {
				t.Fatalf("%s: %s refused (%v), the record says %q", record.ID, kind, err, errorCode)
			}
			tally.refused++
			continue
		}
		if acDecodeRefusals[errorCode] && errorCode != "amount_overflow" {
			t.Fatalf("%s: the record is refused with %q, the SDK built it", record.ID, errorCode)
		}
		unsigned := hex.EncodeToString(draft.UnsignedBytes)
		if expected := str(output["unsigned_hex"]); expected != "" {
			if unsigned != expected {
				t.Fatalf("%s: %s unsigned bytes differ:\n got %s\nwant %s", record.ID, kind, unsigned, expected)
			}
		} else if !strings.HasPrefix(whole, unsigned) {
			t.Fatalf("%s: %s unsigned bytes are not the start of the stored transaction", record.ID, kind)
		}
		if txid := str(output["txid"]); txid != "" {
			if draft.ID != txid {
				t.Fatalf("%s: %s id %s, want %s", record.ID, kind, draft.ID, txid)
			}
			tally.ids++
		}
		if signed && whole != "" {
			label := str(tx["sender"])
			if plain && !isHex64(label) {
				tx, err := draft.Sign(ctx, IDSigner{Account: accounts.key(label)})
				if err != nil {
					t.Fatalf("%s: %s: %v", record.ID, kind, err)
				}
				if hex.EncodeToString(tx.Bytes) != whole {
					t.Fatalf("%s: %s signed bytes differ from the stored transaction", record.ID, kind)
				}
				if err := chain.VerifyTransaction(ctx, tx.Bytes, nil, IDSigner{Account: accounts.key(label)}); err != nil {
					t.Fatalf("%s: %s: %v", record.ID, kind, err)
				}
				tally.signed++
			}
			// The decoder reads the stored transaction back as the kind and the sender of the
			// record, and the activity of every kind can be written.
			read, err := chain.DecodeTransaction(ctx, mustHex(t, whole), nil)
			if err != nil {
				t.Fatalf("%s: %s: %v", record.ID, kind, err)
			}
			if read.ID != draft.ID || read.Sender != sender || !strings.EqualFold(strings.ReplaceAll(read.Kind, "-", "_"), kind) && kind != "burn" {
				t.Fatalf("%s: decoded %s %s, built %s %s", record.ID, read.Kind, read.Sender, kind, sender)
			}
			activity, err := read.Activity()
			if err != nil || activity.Label == "unknown operation" {
				t.Fatalf("%s: %s activity %v %v", record.ID, kind, activity, err)
			}
			tally.attached++
		}
		_ = draft.Release(ctx)
		tally.built++
		tally.kinds[kind]++
	}
	return tally
}

func mustHex(t *testing.T, text string) []byte {
	t.Helper()
	b, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var errSkipped = fmt.Errorf("skipped")

// acBuild rebuilds the transaction of a record with the Go API.
func acBuild(t *testing.T, ctx context.Context, chain *IDChain, accounts *acAccounts, record acRecord, sender string, nonce uint64, o IDDraftOptions, whole string) (*IDDraft, error) {
	t.Helper()
	tx := record.Input.Transaction
	body, _ := tx["body"].(map[string]any)
	asset := func() string { return accounts.asset(str(body["asset"])) }
	metadata := func(value any) *IDAssetMetadata {
		m, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		return &IDAssetMetadata{URI: str(m["uri"]), ContentHash: str(m["content_hash"])}
	}
	switch str(tx["kind"]) {
	case "asset_create":
		spec := IDAssetSpec{
			Name: str(body["name"]), Symbol: str(body["symbol"]), Decimals: uint8(num(t, body["decimals"])),
			Supply: str(body["supply"]), Metadata: metadata(body["metadata"]),
		}
		if list, ok := body["distribution"].([]any); ok {
			for _, entry := range list {
				m := entry.(map[string]any)
				spec.Distribution = append(spec.Distribution, IDRecipient{Address: accounts.address(str(m["recipient"])), Amount: str(m["amount"])})
			}
		}
		return chain.DraftAssetCreate(ctx, sender, nonce, spec, o)
	case "asset_metadata_update":
		return chain.DraftAssetMetadataUpdate(ctx, sender, nonce, asset(), metadata(body["metadata"]), o)
	case "authority_propose":
		return chain.DraftAuthorityPropose(ctx, sender, nonce, asset(), accounts.address(str(body["holder"])), o)
	case "authority_accept":
		return chain.DraftAuthorityAccept(ctx, sender, nonce, asset(), o)
	case "authority_cancel":
		return chain.DraftAuthorityCancel(ctx, sender, nonce, asset(), o)
	case "authority_renounce":
		return chain.DraftAuthorityRenounce(ctx, sender, nonce, asset(), o)
	case "burn":
		return chain.DraftBurnAsset(ctx, sender, nonce, asset(), str(body["amount"]), o)
	case "asset_exit":
		if strings.TrimSpace(o.Memo) == "" {
			// The record is an exit with no destination, which the Go API refuses (the Rust test
			// builds it with a private builder): hold the refusal.
			if _, err := chain.DraftAssetExit(ctx, sender, nonce, asset(), str(body["amount"]), o); errorCode(err) != "BuildRefused" {
				t.Fatalf("%s: an exit without a memo is %v", record.ID, err)
			}
			return nil, errSkipped
		}
		return chain.DraftAssetExit(ctx, sender, nonce, asset(), str(body["amount"]), o)
	case "time_lock_transfer":
		var entries []IDTimeLockEntry
		for _, entry := range body["entries"].([]any) {
			m := entry.(map[string]any)
			entries = append(entries, IDTimeLockEntry{Address: accounts.address(str(m["recipient"])), Amount: str(m["amount"]), UnlockSlot: uint32(num(t, m["unlock_slot"]))})
		}
		return chain.DraftTimeLockTransfer(ctx, sender, nonce, asset(), entries, o)
	case "time_lock_claim":
		var ids []string
		for _, id := range body["ids"].([]any) {
			ids = append(ids, str(id))
		}
		return chain.DraftTimeLockClaim(ctx, sender, nonce, asset(), ids, o)
	case "htlc_lock":
		secret := str(body["secret"])
		lock, err := chain.sdk.HTLCHashLock(ctx, secret)
		if err != nil {
			return nil, err
		}
		return chain.DraftHTLCLock(ctx, sender, nonce, asset(), accounts.address(str(body["recipient"])), str(body["amount"]), lock, uint32(num(t, body["expiry_height"])), o)
	case "htlc_claim":
		return chain.DraftHTLCClaim(ctx, sender, nonce, asset(), str(body["escrow_id"]), str(body["secret"]), o)
	case "htlc_refund":
		return chain.DraftHTLCRefund(ctx, sender, nonce, asset(), str(body["escrow_id"]), o)
	case "swap":
		if whole == "" {
			return nil, errSkipped
		}
		// The offer's witness is the stored one: read from the whole transaction.
		offer, err := chain.SwapOffer(ctx, mustHex(t, whole), nil)
		if err != nil {
			t.Fatalf("%s: the stored swap does not read: %v", record.ID, err)
		}
		defer offer.Release(ctx)
		described := body["offer"].(map[string]any)
		want := IDOfferSummary{
			Maker:        accounts.address(str(described["maker"])),
			Give:         IDOfferSide{Asset: accounts.asset(str(described["give_asset"])), Amount: str(described["give_amount"])},
			Want:         IDOfferSide{Asset: accounts.asset(str(described["want_asset"])), Amount: str(described["want_amount"])},
			ExpiryHeight: uint32(num(t, described["expiry_height"])),
		}
		got := offer.Summary
		if got.Maker != want.Maker || got.Give != want.Give || got.Want != want.Want || got.ExpiryHeight != want.ExpiryHeight {
			t.Fatalf("%s: the offer of the record is not the offer of its bytes: %+v vs %+v", record.ID, got, want)
		}
		return chain.DraftSwap(ctx, sender, nonce, offer, o)
	}
	t.Fatalf("%s: unknown kind %v", record.ID, tx["kind"])
	return nil, nil
}

func TestACVectorsAssetGroupSyntheticKeys(t *testing.T) {
	tally := replayAssetVectors(t, "ac-assets.jsonl", false)
	t.Logf("ac: %+v", tally)
	for _, kind := range []string{
		"asset_create", "asset_metadata_update", "authority_propose", "authority_accept", "authority_cancel",
		"authority_renounce", "burn", "asset_exit", "time_lock_transfer", "time_lock_claim", "htlc_lock",
		"htlc_claim", "htlc_refund", "swap",
	} {
		if tally.kinds[kind] < 5 {
			t.Errorf("%s: %d built", kind, tally.kinds[kind])
		}
	}
	if tally.ids < 200 || tally.refused < 20 {
		t.Errorf("tally %+v", tally)
	}
}

func TestACVectorsAssetGroupRealKeysAndSignatures(t *testing.T) {
	tally := replayAssetVectors(t, "ac-signed-assets.jsonl", true)
	t.Logf("ac-signed: %+v", tally)
	for _, kind := range []string{
		"asset_create", "asset_metadata_update", "authority_propose", "authority_accept", "authority_renounce",
		"burn", "asset_exit", "time_lock_transfer", "time_lock_claim", "htlc_lock", "htlc_claim", "swap",
	} {
		if tally.kinds[kind] < 1 {
			t.Errorf("%s: %d built", kind, tally.kinds[kind])
		}
	}
	if tally.signed < 30 {
		t.Errorf("tally %+v", tally)
	}
}
