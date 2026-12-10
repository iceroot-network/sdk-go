package iceroot

import (
	"context"
	"strconv"
	"unicode"
)

// IDAssetMetadata is the pointer to the hosted document of a native asset: the document's URI
// and the SHA-256 of its bytes (64 hexadecimal digits).
type IDAssetMetadata struct {
	URI         string `json:"uri"`
	ContentHash string `json:"contentHash"`
}

// IDAssetSpec describes a new native asset. Supply is the whole supply in base units, a decimal
// string; the creator holds what Distribution does not give to others.
type IDAssetSpec struct {
	Name         string           `json:"name"`
	Symbol       string           `json:"symbol"`
	Decimals     uint8            `json:"decimals"`
	Supply       string           `json:"supply"`
	Metadata     *IDAssetMetadata `json:"metadata,omitempty"`
	Distribution []IDRecipient    `json:"distribution,omitempty"`
}

// IDTimeLockEntry is one entry of a time-locked transfer: Amount base units for Address, claimable
// from the slot UnlockSlot on (a slot counts from the network's epoch, one block time each).
type IDTimeLockEntry struct {
	Address    string `json:"address"`
	Amount     string `json:"amount"`
	UnlockSlot uint32 `json:"unlockSlot"`
}

// The kinds of a validator's resignation.
const (
	// ResignTemporary resigns for a time; the validator may return.
	ResignTemporary = "temporary"
	// ResignPermanent resigns for good.
	ResignPermanent = "permanent"
	// ResignRevoke revokes a temporary resignation.
	ResignRevoke = "revoke"
)

// DraftBurnAsset prepares a burn of amount base units of asset (a 32-byte asset ID as lowercase
// hex, or "ROOT", which is the 64-zero id): the units leave the supply for good. To take them to another chain use
// DraftAssetExit. The fee is in ROOT. Read the network's fee floor for a burn from the draft's
// Preview.FeeFloor: the relay's /network/fees answer can be 0 for a native burn.
func (c *IDChain) DraftBurnAsset(ctx context.Context, sender string, nonce uint64, asset, amount string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftBurnAsset", sender, nonce, o, map[string]any{"asset": asset, "amount": amount})
}

// DraftAssetCreate prepares a new native asset whose authority is the sender. The whole supply is
// credited at the creation. The id of the new asset is the draft's CreatedAsset.
func (c *IDChain) DraftAssetCreate(ctx context.Context, sender string, nonce uint64, spec IDAssetSpec, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftAssetCreate", sender, nonce, o, map[string]any{"spec": spec})
}

// DraftAssetMetadataUpdate prepares the change of the pointer to the hosted document of asset,
// which only its authority may make. A nil metadata removes the pointer.
func (c *IDChain) DraftAssetMetadataUpdate(ctx context.Context, sender string, nonce uint64, asset string, metadata *IDAssetMetadata, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftAssetMetadataUpdate", sender, nonce, o, map[string]any{"asset": asset, "metadata": metadata})
}

// DraftAuthorityPropose prepares the offer of asset's authority to holder (an address). The
// holder takes it with DraftAuthorityAccept; the authority withdraws the offer with
// DraftAuthorityCancel.
func (c *IDChain) DraftAuthorityPropose(ctx context.Context, sender string, nonce uint64, asset, holder string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftAuthorityPropose", sender, nonce, o, map[string]any{"asset": asset, "holder": holder})
}

// DraftAuthorityAccept prepares the acceptance of asset's authority by the holder a proposal names.
func (c *IDChain) DraftAuthorityAccept(ctx context.Context, sender string, nonce uint64, asset string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftAuthorityAccept", sender, nonce, o, map[string]any{"asset": asset})
}

// DraftAuthorityCancel prepares the authority's withdrawal of its pending proposal.
func (c *IDChain) DraftAuthorityCancel(ctx context.Context, sender string, nonce uint64, asset string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftAuthorityCancel", sender, nonce, o, map[string]any{"asset": asset})
}

// DraftAuthorityRenounce prepares the authority giving up asset's authority for good.
func (c *IDChain) DraftAuthorityRenounce(ctx context.Context, sender string, nonce uint64, asset string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftAuthorityRenounce", sender, nonce, o, map[string]any{"asset": asset})
}

// DraftAssetExit prepares the exit of amount base units of asset from this chain. The memo of
// IDDraftOptions names the destination, and an exit without one (or with a memo that shows nothing:
// blanks, no-break spaces, zero-width or other invisible characters only) is refused as BuildRefused, problem "exit-needs-memo", before anything is built: the units
// would be lost. ROOT never exits.
func (c *IDChain) DraftAssetExit(ctx context.Context, sender string, nonce uint64, asset, amount string, o IDDraftOptions) (*IDDraft, error) {
	if !hasVisibleCharacter(o.Memo) {
		return nil, buildRefused("an asset exit needs a memo naming its destination; nothing was built", "exit-needs-memo")
	}
	return c.draft(ctx, "idDraftAssetExit", sender, nonce, o, map[string]any{"asset": asset, "amount": amount})
}

// DraftTimeLockTransfer prepares a transfer of asset into time locks: 1 to 256 entries (the
// milestone's limit), each held in escrow for its address until its slot. The ids of the locks
// are the draft's EscrowIDs. Call CheckTimeLockMinimum first.
func (c *IDChain) DraftTimeLockTransfer(ctx context.Context, sender string, nonce uint64, asset string, entries []IDTimeLockEntry, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftTimeLockTransfer", sender, nonce, o, map[string]any{"asset": asset, "entries": entries})
}

// DraftTimeLockClaim prepares the claim of 1 to 256 distinct unlocked time locks of asset, named
// by their ids. The locks an account can claim are listed by the relay's accountLocks read.
func (c *IDChain) DraftTimeLockClaim(ctx context.Context, sender string, nonce uint64, asset string, ids []string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftTimeLockClaim", sender, nonce, o, map[string]any{"asset": asset, "ids": ids})
}

// DraftHTLCLock prepares a hash lock: amount base units of asset for recipient, claimable with
// the secret whose SHA-256 is hashLock until the block height expiryHeight, refundable to the
// sender after it. The id of the lock is the draft's ID (also in EscrowIDs). Call CheckHTLCExpiry
// first.
func (c *IDChain) DraftHTLCLock(ctx context.Context, sender string, nonce uint64, asset, recipient, amount, hashLock string, expiryHeight uint32, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftHtlcLock", sender, nonce, o, map[string]any{
		"asset": asset, "recipient": recipient, "amount": amount, "hashLock": hashLock, "expiryHeight": expiryHeight,
	})
}

// DraftHTLCClaim prepares the recipient's claim of the lock lockID of asset with secret (64
// hexadecimal digits), which the claim makes public.
func (c *IDChain) DraftHTLCClaim(ctx context.Context, sender string, nonce uint64, asset, lockID, secret string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftHtlcClaim", sender, nonce, o, map[string]any{"asset": asset, "lockId": lockID, "secret": secret})
}

// DraftHTLCRefund prepares the sender's refund of the lock lockID of asset after its expiry.
func (c *IDChain) DraftHTLCRefund(ctx context.Context, sender string, nonce uint64, asset, lockID string, o IDDraftOptions) (*IDDraft, error) {
	return c.draft(ctx, "idDraftHtlcRefund", sender, nonce, o, map[string]any{"asset": asset, "lockId": lockID})
}

// DraftSwap prepares the taker's side of a swap: the sender carries the maker's signed offer. The
// maker cannot be the taker. Check the offer's expiry with CheckOfferExpiry and verify its
// signatures with IDSignedOffer.Verify first. The fee counts the offer's signatures too.
func (c *IDChain) DraftSwap(ctx context.Context, sender string, nonce uint64, offer *IDSignedOffer, o IDDraftOptions) (*IDDraft, error) {
	if offer == nil || offer.sdk != c.sdk {
		return nil, &Error{Code: "InvalidArgument", Message: "the offer must belong to this runtime"}
	}
	return c.draft(ctx, "idDraftSwap", sender, nonce, o, map[string]any{"offer": offer.handle})
}

// checkArgs are the arguments of the checks that read the network's rules: they need a valid
// sender and nonce and the same rule options as a draft.
func (c *IDChain) checkArgs(sender string, o IDDraftOptions) map[string]any {
	args := map[string]any{"chain": c.handle, "sender": sender, "nonce": "2", "options": map[string]any{"assets": o.Assets}}
	if len(o.Configuration) != 0 {
		args["configuration"] = o.Configuration
	}
	if len(o.NetworkFees) != 0 {
		args["networkFees"] = o.NetworkFees
	}
	if o.Offline != nil {
		args["offline"] = o.Offline
	}
	return args
}

// CheckTimeLockMinimum reports whether every entry is at least the network's minimum
// (timeLocks.minEntryWholeUnits whole units) for an asset of decimals decimals; the node judges
// this against the asset's record, so read the asset's decimals and call this before building a
// time-locked transfer. A refusal is BuildRefused with problem "other" and a message naming the
// minimum. Nothing is checked where the milestone states no minimum.
func (c *IDChain) CheckTimeLockMinimum(ctx context.Context, sender string, decimals uint8, entries []IDTimeLockEntry, o IDDraftOptions) error {
	args := c.checkArgs(sender, o)
	args["decimals"], args["entries"] = decimals, entries
	return c.sdk.call(ctx, "idCheckTimeLockMinimum", args, nil)
}

// CheckHTLCExpiry reports whether a hash lock may expire at expiryHeight when the next block is at
// nextHeight: the node refuses an expiry fewer than htlc.minLockBlocks blocks away. Nothing is
// checked where the milestone states no minimum.
func (c *IDChain) CheckHTLCExpiry(ctx context.Context, sender string, nextHeight uint64, expiryHeight uint32, o IDDraftOptions) error {
	args := c.checkArgs(sender, o)
	args["nextHeight"], args["expiryHeight"] = strconv.FormatUint(nextHeight, 10), expiryHeight
	return c.sdk.call(ctx, "idCheckHtlcExpiry", args, nil)
}

// CheckOfferExpiry reports whether a swap offer is still open when the next block is at
// nextHeight: the node takes a swap only below the offer's expiry height.
func (c *IDChain) CheckOfferExpiry(ctx context.Context, nextHeight uint64, expiryHeight uint32) error {
	return c.sdk.call(ctx, "idCheckOfferExpiry", map[string]any{"nextHeight": strconv.FormatUint(nextHeight, 10), "expiryHeight": expiryHeight}, nil)
}

// NewHTLCSecret makes a random secret for a hash lock, as 64 hexadecimal digits. Keep it private
// until the claim; anyone who learns it can claim the lock.
func (s *SDK) NewHTLCSecret(ctx context.Context) (string, error) {
	var out string
	err := s.call(ctx, "idHtlcSecretNew", nil, &out)
	return out, err
}

// HTLCHashLock returns the hash lock of secret (64 hexadecimal digits): its SHA-256, as 64
// hexadecimal digits, which a lock names and a claim's secret must hash to.
func (s *SDK) HTLCHashLock(ctx context.Context, secret string) (string, error) {
	var out string
	err := s.call(ctx, "idHtlcHashLock", map[string]any{"secret": secret}, &out)
	return out, err
}

// hasVisibleCharacter reports whether text holds a letter, a number, a punctuation mark or a symbol:
// something a person reads. White space of any kind (a no-break space too) and the invisible
// format characters (a zero-width space, a joiner, a byte-order mark) do not count, and neither
// does a lone combining mark.
func hasVisibleCharacter(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return true
		}
	}
	return false
}

// buildRefused is the refusal of a builder, in the shape the module reports: BuildRefused with
// the named problem in the details.
func buildRefused(message, problem string) error {
	return &Error{Code: "BuildRefused", Message: message, Details: []byte(`{"problem":"` + problem + `"}`)}
}
