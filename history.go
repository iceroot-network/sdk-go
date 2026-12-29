package iceroot

import (
	"encoding/json"
	"math/big"
	"strings"
)

// The API writes amounts as unsigned 128-bit decimal strings. Bound their
// length before doing arithmetic on a node's distribution.
func viewUnits(value any) (*big.Int, bool) {
	text, ok := value.(string)
	if !ok || len(text) == 0 || len(text) > 39 || (len(text) > 1 && text[0] == '0') ||
		strings.Trim(text, "0123456789") != "" {
		return nil, false
	}
	n, ok := new(big.Int).SetString(text, 10)
	return n, ok && n.BitLen() <= 128
}

func historyHex(text string) bool {
	return len(text) > 0 && len(text)%2 == 0 && strings.Trim(text, "0123456789abcdef") == ""
}

// viewText is a required non-empty string field of a node's transaction view.
func viewText(value any) bool {
	text, ok := value.(string)
	return ok && text != ""
}

// viewHex64 is a required 64-digit hexadecimal field (an asset, lock, offer
// or key id) of a node's transaction view.
func viewHex64(value any) bool {
	text, ok := value.(string)
	return ok && len(text) == 64 && historyHex(text)
}

// viewInt is a required whole-number field of a node's transaction view, in
// the range lo to hi. A missing field is not the zero it would decode to.
func viewInt(value any, lo, hi int64) bool {
	number, ok := value.(json.Number)
	if !ok {
		return false
	}
	n, err := number.Int64()
	return err == nil && n >= lo && n <= hi
}

// viewActivity translates the API's view form into the operation fields used
// by describe. Keep amounts as decimal strings and never construct a signed
// summary (signature count, members or original length) from this view.
func (t IDNodeTransaction) viewActivity(viewer string) (IDActivity, error) {
	m := t.Metadata
	a := IDActivity{
		ID: t.TransactionIdentifier.Hash, Kind: strings.ReplaceAll(strings.ToLower(m.TypeName), "_", "-"),
		Sender: m.Sender, Nonce: m.Nonce, Fee: m.Fee, Memo: m.Memo,
	}
	bad := &Error{Code: "BadResponse", Message: "the node's transaction view could not be read"}
	var body map[string]any
	if m.Kind != "transaction" || !viewHex64(a.ID) || a.Kind == "" || m.Sender == "" || m.Fee == "" ||
		m.Raw != "" || !historyHex(m.Unsigned) || len(m.WitnessDigest) != 64 || !historyHex(m.WitnessDigest) ||
		(m.CarriedKey != "" && !historyHex(m.CarriedKey)) || (m.WitnessStatus == "full" && m.Size == nil) ||
		DecodeJSON(m.Body, &body) != nil || body == nil {
		return IDActivity{}, bad
	}
	// The API names assets and keys explicitly. The signed decoder uses
	// camelCase and groups a swap's two amounts under its offer.
	switch a.Kind {
	case "transfer", "burn", "asset-metadata-update", "asset-exit", "time-lock-transfer", "time-lock-claim",
		"authority-propose", "authority-accept", "authority-cancel", "authority-renounce", "htlc-lock", "htlc-claim", "htlc-refund":
		id, _ := body["asset_id"].(string)
		if len(id) != 64 || !historyHex(id) {
			return IDActivity{}, bad
		}
		body["asset"] = id
	}
	switch a.Kind {
	case "transfer", "time-lock-transfer", "asset-create":
		field := map[string]string{"transfer": "outputs", "time-lock-transfer": "entries", "asset-create": "distribution"}[a.Kind]
		lines, ok := body[field].([]any)
		if !ok || (a.Kind != "asset-create" && len(lines) == 0) {
			return IDActivity{}, bad
		}
		var total big.Int
		for _, line := range lines {
			entry, _ := line.(map[string]any)
			recipient, _ := entry["recipient"].(string)
			n, ok := viewUnits(entry["amount"])
			if !ok || recipient == "" || (a.Kind == "time-lock-transfer" && !viewInt(entry["unlock_slot"], 0, 4294967295)) {
				return IDActivity{}, bad
			}
			total.Add(&total, n)
			entry["address"], entry["unlockSlot"] = recipient, entry["unlock_slot"]
		}
		if a.Kind == "asset-create" {
			n, ok := viewUnits(body["supply"])
			if !ok || n.Cmp(&total) < 0 || !viewText(body["name"]) || !viewText(body["symbol"]) ||
				!viewInt(body["decimals"], 0, 255) {
				return IDActivity{}, bad
			}
			body["creatorRemainder"] = n.Sub(n, &total).String()
		}
	case "vote":
		votes, ok := body["votes"].([]any)
		if !ok {
			return IDActivity{}, bad
		}
		for _, vote := range votes {
			entry, ok := vote.(map[string]any)
			if !ok || !viewText(entry["validator"]) || !viewInt(entry["basis_points"], 1, 10000) {
				return IDActivity{}, bad
			}
			entry["basisPoints"] = entry["basis_points"]
		}
		body["entries"] = votes
	case "share-declare":
		if !viewInt(body["share_basis_points"], 0, 10000) ||
			!(viewInt(body["interval_days"], 1, 1) || viewInt(body["interval_days"], 7, 7)) ||
			!viewText(body["payout"]) {
			return IDActivity{}, bad
		}
		body["shareBasisPoints"], body["intervalDays"] = body["share_basis_points"], body["interval_days"]
	case "name-register":
		if !viewText(body["name"]) {
			return IDActivity{}, bad
		}
	case "name-claim":
		if !viewText(body["name"]) || !viewText(body["holder"]) {
			return IDActivity{}, bad
		}
	case "authority-propose":
		if !viewText(body["holder"]) {
			return IDActivity{}, bad
		}
	case "asset-metadata-update":
		if metadata, present := body["metadata"]; present && metadata != nil {
			entry, ok := metadata.(map[string]any)
			if !ok || !viewText(entry["uri"]) {
				return IDActivity{}, bad
			}
		}
	case "time-lock-claim":
		ids, ok := body["lock_ids"].([]any)
		if !ok || len(ids) == 0 {
			return IDActivity{}, bad
		}
		for _, id := range ids {
			if !viewHex64(id) {
				return IDActivity{}, bad
			}
		}
		body["ids"] = body["lock_ids"]
	case "htlc-claim", "htlc-refund":
		if !viewHex64(body["lock_id"]) {
			return IDActivity{}, bad
		}
		body["lockId"] = body["lock_id"]
	case "htlc-lock":
		if !viewText(body["recipient"]) ||
			!viewHex64(body["hash_lock"]) || !viewInt(body["expiry_height"], 1, 4294967295) {
			return IDActivity{}, bad
		}
		body["hashLock"], body["expiryHeight"] = body["hash_lock"], body["expiry_height"]
	case "swap":
		if !viewHex64(body["offer_id"]) || !viewText(body["maker"]) ||
			!viewHex64(body["give_asset"]) ||
			!viewHex64(body["want_asset"]) ||
			!viewInt(body["expiry_height"], 1, 4294967295) {
			return IDActivity{}, bad
		}
		body["offer"] = map[string]any{
			"id": body["offer_id"], "maker": body["maker"], "expiryHeight": body["expiry_height"],
			"give": map[string]any{"asset": body["give_asset"], "amount": body["give_amount"]},
			"want": map[string]any{"asset": body["want_asset"], "amount": body["want_amount"]},
		}
	// Key operations stay full, including on search pages that omit raw bytes.
	case "second-key-register", "key-rotate", "validator-update":
		body["keyId"], body["newKeyId"] = body["key_id"], body["key_id"]
		body["slot"] = "consensus"
		if body["role"] == json.Number("3") {
			body["slot"] = "node"
		}
	case "validator-register":
		keys, ok := body["keys"].([]any)
		if !ok {
			return IDActivity{}, bad
		}
		for _, key := range keys {
			entry, ok := key.(map[string]any)
			if !ok || !viewHex64(entry["key_id"]) {
				return IDActivity{}, bad
			}
			switch entry["role"] {
			case json.Number("2"):
				body["consensusKeyId"] = entry["key_id"]
			case json.Number("3"):
				body["nodeKeyId"] = entry["key_id"]
			}
		}
	case "multisig-register":
		members, ok := body["members"].([]any)
		if !ok || len(members) < 2 || len(members) > 5 ||
			!viewInt(body["threshold"], 1, int64(len(members))) {
			return IDActivity{}, bad
		}
		for i, member := range members {
			entry, ok := member.(map[string]any)
			if !ok || !viewHex64(entry["key_id"]) {
				return IDActivity{}, bad
			}
			members[i] = entry["key_id"]
		}
		body["memberCount"] = len(members)
	}
	operation, err := json.Marshal(body)
	if err != nil {
		return IDActivity{}, bad
	}
	row, err := a.describe(operation, viewer)
	if err != nil {
		return IDActivity{}, err
	}
	return row.WithNodeOperations(t.Operations), nil
}
