package iceroot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A chain whose description has no genesis hash cannot judge a signature: it says so, as signing
// on it does, instead of calling a good signature wrong.
func TestVerifyOnAChainWithoutAGenesisHashSaysSo(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	account := idAccount(t, s, chain, "signer")
	signed, err := account.SignMessage(ctx, chain, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	message, err := chain.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	signIn, err := account.SignSignIn(ctx, chain, message, idOrigin, idNow)
	if err != nil {
		t.Fatal(err)
	}
	network := strings.Replace(string(idNetwork(t, "iceroot-devnet", idGenesis)), `"genesisHash":"`+idGenesis+`"`, `"genesisHash":null`, 1)
	bare, err := s.LoadIDChain(ctx, IDDevnet("http://127.0.0.1:4003/api"), json.RawMessage(network))
	if err != nil || bare.GenesisHash != "" {
		t.Fatal(bare, err)
	}
	t.Cleanup(func() { _ = bare.Release(context.Background()) })
	_, signing := account.SignMessage(ctx, bare, []byte("hello"))
	ok, verifying := bare.VerifyMessage(ctx, []byte("hello"), signed)
	_, server := bare.VerifySignIn(ctx, message, idExpected(account), idNow.Add(2*time.Second), signIn.Signature)
	for name, err := range map[string]error{"SignMessage": signing, "VerifyMessage": verifying, "VerifySignIn": server} {
		if ok || err == nil || errorCode(err) != "ChainMismatch" || err.Error() != signing.Error() {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
}
