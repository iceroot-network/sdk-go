package iceroot

import (
	"errors"
	"strings"
	"testing"
)

// An offer whose signatures cannot be checked with the keys given is not called forged.
func TestOfferVerifySaysWhichMembersSigned(t *testing.T) {
	e := newTNEnv(t)
	ctx := t.Context()
	maker, second, third, other := e.account("offer maker"), e.account("offer second"), e.account("offer third"), e.account("offer other")
	offer, err := e.chain.DraftOffer(ctx, IDOfferTerms{
		Maker: maker.Address, Give: IDOfferSide{Asset: strings.Repeat("b2", 32), Amount: "500"}, Want: IDOfferSide{Asset: tnRoot, Amount: "9000"},
		ExpiryHeight: 5000, MakerNonce: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer offer.Release(ctx)
	one, two, three := IDSigner{Member: 0, Account: maker}, IDSigner{Member: 1, Account: second}, IDSigner{Member: 2, Account: third}
	const wrong, unchecked = "does not verify", "were not checked"
	for _, test := range []struct {
		name        string
		signers     []IDSigner
		key, second *IDAccount
		want        string
	}{
		{"one key", []IDSigner{one}, maker, nil, ""},
		{"one key, another account's", []IDSigner{one}, other, nil, wrong},
		{"two keys", []IDSigner{one, two}, maker, second, ""},
		{"two keys, a wrong second", []IDSigner{one, two}, maker, other, wrong},
		{"two keys, the second missing", []IDSigner{one, two}, maker, nil, unchecked},
		{"one key, a second given", []IDSigner{one}, maker, second, unchecked},
		{"three members, two keys", []IDSigner{one, two, three}, maker, second, unchecked},
		{"members 1 and 2, their keys", []IDSigner{two, three}, second, third, unchecked},
	} {
		signed, err := offer.Sign(ctx, false, test.signers...)
		if err != nil {
			t.Fatal(test.name, err)
		}
		err = signed.Verify(ctx, test.key, test.second)
		if test.want == "" && err != nil || test.want != "" && (errorCode(err) != "InvalidSignature" || !strings.Contains(err.Error(), test.want)) {
			t.Errorf("%s: %v", test.name, err)
		}
		if refused := (*Error)(nil); errors.As(err, &refused) && strings.Contains(string(refused.Details), "signers") != (test.want == unchecked) {
			t.Errorf("%s: details %s", test.name, refused.Details)
		}
		if err = signed.Release(ctx); err != nil {
			t.Fatal(err)
		}
	}
}
