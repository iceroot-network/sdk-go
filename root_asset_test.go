package iceroot

import (
	"strings"
	"testing"
)

// The string "ROOT" names the asset ROOT wherever a draft or an offer asks for an asset: it is the
// same draft, byte for byte, as the one made with the 64-zero id.
func TestROOTNamesTheRootAssetEverywhere(t *testing.T) {
	if AssetID("ROOT") != tnRoot || AssetID(RootAssetID) != tnRoot || AssetID("root") != "root" || AssetID("") != "" {
		t.Fatalf("AssetID: %q %q %q", AssetID("ROOT"), AssetID("root"), AssetID(""))
	}
	e := newTNEnv(t)
	ctx := t.Context()
	alice, bob := e.account("alice"), e.account("bob")

	same := func(name string, byName, byID *IDDraft, errName, errID error) {
		t.Helper()
		if errName != nil || errID != nil {
			t.Fatalf("%s: %v / %v", name, errName, errID)
		}
		t.Cleanup(func() { _ = byName.Release(ctx); _ = byID.Release(ctx) })
		if byName.ID != byID.ID || string(byName.UnsignedBytes) != string(byID.UnsignedBytes) {
			t.Fatalf("%s: \"ROOT\" and the zero id make different transactions", name)
		}
	}
	outputs := []IDRecipient{{Address: bob.Address, Amount: "1000"}}
	a, ea := e.chain.DraftAssetTransfer(ctx, alice.Address, 5, "ROOT", outputs, e.opts())
	b, eb := e.chain.DraftAssetTransfer(ctx, alice.Address, 5, tnRoot, outputs, e.opts())
	same("transfer", a, b, ea, eb)
	a, ea = e.chain.DraftBurnAsset(ctx, alice.Address, 5, "ROOT", "20000000000000000", e.opts())
	b, eb = e.chain.DraftBurnAsset(ctx, alice.Address, 5, tnRoot, "20000000000000000", e.opts())
	same("burn", a, b, ea, eb)
	entries := []IDTimeLockEntry{{Address: bob.Address, Amount: "1000000000000000000", UnlockSlot: 100000}}
	a, ea = e.chain.DraftTimeLockTransfer(ctx, alice.Address, 5, "ROOT", entries, e.opts())
	b, eb = e.chain.DraftTimeLockTransfer(ctx, alice.Address, 5, tnRoot, entries, e.opts())
	same("time lock", a, b, ea, eb)
	hashLock := strings.Repeat("ab", 32)
	a, ea = e.chain.DraftHTLCLock(ctx, alice.Address, 5, "ROOT", bob.Address, "77", hashLock, 1000, e.opts())
	b, eb = e.chain.DraftHTLCLock(ctx, alice.Address, 5, tnRoot, bob.Address, "77", hashLock, 1000, e.opts())
	same("hash lock", a, b, ea, eb)
	a, ea = e.chain.DraftTimeLockClaim(ctx, bob.Address, 5, "ROOT", entries0(a), e.opts())
	b, eb = e.chain.DraftTimeLockClaim(ctx, bob.Address, 5, tnRoot, entries0(b), e.opts())
	same("time lock claim", a, b, ea, eb)

	// ROOT never exits and has no authority: the refusal is the module's own, not a malformed id.
	if _, err := e.chain.DraftAssetExit(ctx, alice.Address, 5, "ROOT", "3", e.withMemo("ethereum:0xabc")); errorCode(err) != "BuildRefused" {
		t.Fatalf("a ROOT exit: %v", err)
	}

	// A swap offer of ROOT for a native asset, as the documentation says it can be made.
	asset := strings.Repeat("b2", 32)
	byName, err := e.chain.DraftOffer(ctx, IDOfferTerms{Maker: alice.Address, Give: IDOfferSide{Asset: "ROOT", Amount: "9000"}, Want: IDOfferSide{Asset: asset, Amount: "500"}, ExpiryHeight: 5000, MakerNonce: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer byName.Release(ctx)
	byID, err := e.chain.DraftOffer(ctx, IDOfferTerms{Maker: alice.Address, Give: IDOfferSide{Asset: tnRoot, Amount: "9000"}, Want: IDOfferSide{Asset: asset, Amount: "500"}, ExpiryHeight: 5000, MakerNonce: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer byID.Release(ctx)
	if byName.ID != byID.ID || byName.Preview.Give.Asset != tnRoot {
		t.Fatalf("offer of ROOT: %+v / %+v", byName.Preview, byID.Preview)
	}
	// Text that is neither is still refused by the module, not guessed at.
	if _, err = e.chain.DraftBurnAsset(ctx, alice.Address, 5, "root", "1", e.opts()); errorCode(err) == "" {
		t.Fatal("the asset \"root\" was taken")
	}
}

func entries0(d *IDDraft) []string {
	if d == nil || len(d.EscrowIDs) == 0 {
		return []string{strings.Repeat("00", 32)}
	}
	return d.EscrowIDs[:1]
}

// An exit's memo must show something: no-break spaces, zero-width characters and bare combining
// marks are not a destination.
func TestAssetExitMemoNeedsAVisibleCharacter(t *testing.T) {
	e := newTNEnv(t)
	ctx := t.Context()
	alice := e.account("alice")
	asset := strings.Repeat("a1", 32)
	for _, memo := range []string{"", " ", " \t\n", "\u00a0\u200b", "\u200b", "\u200d\ufeff", "\u2003\u2060", "\u0301", "\u00a0 \u200c\u00a0"} {
		_, err := e.chain.DraftAssetExit(ctx, alice.Address, 5, asset, "3", e.withMemo(memo))
		var refused *Error
		if err == nil || !asError(err, &refused) || refused.Code != "BuildRefused" || !strings.Contains(string(refused.Details), "exit-needs-memo") {
			t.Fatalf("exit with memo %q: %v", memo, err)
		}
	}
	for _, memo := range []string{"0", "x", "ethereum:0xabc", "\u00a0\u200bbob\u200b", "\u2192", "\u00e9"} {
		exit, err := e.chain.DraftAssetExit(ctx, alice.Address, 5, asset, "3", e.withMemo(memo))
		if err != nil {
			t.Fatalf("exit with memo %q: %v", memo, err)
		}
		_ = exit.Release(ctx)
	}
}
