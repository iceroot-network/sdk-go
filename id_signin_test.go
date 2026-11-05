package iceroot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// Sign-in version 2 and message signatures on the chain's own format. The message equals the one
// the Rust SDK builds for the same inputs (the digest below is the Rust test's, tests/signin.rs
// of iceroot-sdk-id), the checked path signs a well-formed message and refuses one that breaks a
// stated rule, and the plain path refuses sign-in text of both versions. Every refusal here is a
// well-formed message that breaks a rule, or a valid signature by another key or on another
// chain.

const (
	idOrigin        = "https://validators.example"
	idNonce         = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	idIssued        = int64(1_790_426_096)
	idGenesis       = "5c97bf2648551e10290801149f85a3fdd5c874d9dc2b1522e834152fb2e6b0f5"
	idOtherGenesis  = "745c690eeb2919b8eb82643a220ac49d880e8765d9bc134aa88ca69e0c7d30eb"
	idGoldenAddress = "tice1x4wtj2svtzrx027rvg5xse8t3036xwl5y04aghkx87n3fhsa2daskdh2t5"
	idGoldenDigest  = "8a17f2c25e0c509110e5b9aa45b2fd34a84662753fc2377d666d19180969c6c4"
	idPlainRefusal  = "a sign-in message is signed only for the page that asks for it, never as a plain message"
)

var idNow = time.Unix(idIssued+1, 0)

func idNetwork(t *testing.T, name, genesis string) json.RawMessage {
	t.Helper()
	network, err := json.Marshal(map[string]any{
		"name": name, "chainId": 27668, "hrp": "tice", "genesisHash": genesis,
		"epoch": "2026-01-01T00:00:00Z", "token": map[string]any{"symbol": "ROOT", "decimals": 18}, "slip44": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return network
}

func idChain(t *testing.T, s *SDK, name, genesis string) *IDChain {
	t.Helper()
	chain, err := s.LoadIDChain(context.Background(), IDDevnet("http://127.0.0.1:4003/api"), idNetwork(t, name, genesis))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = chain.Release(context.Background()) })
	return chain
}

func idAccount(t *testing.T, s *SDK, chain *IDChain, label string) *IDAccount {
	t.Helper()
	seed := sha256.Sum256([]byte(label))
	account, err := s.IDAccountFromSeed(context.Background(), chain, seed[:])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = account.Release(context.Background()) })
	return account
}

func idRequest(account *IDAccount, origin string) SignInRequest {
	return SignInRequest{Origin: origin, PublicKey: account.PublicKey, Nonce: idNonce, IssuedAt: idIssued, ExpiresAt: idIssued + 300}
}

func idExpected(account *IDAccount) SignInExpected {
	return SignInExpected{Origin: idOrigin, PublicKey: account.PublicKey, Address: account.Address}
}

// idReason is the reason in the details of an SDK error, or empty.
func idReason(err error) string {
	var e *Error
	if !errors.As(err, &e) {
		return ""
	}
	var details struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(e.Details, &details) != nil {
		return ""
	}
	return details.Reason
}

func TestIDSignInMessageEqualsTheRustSDKs(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	seed := sha256.Sum256([]byte("heartwood vector seed/signin"))
	account, err := s.IDAccountFromSeed(ctx, chain, seed[:])
	if err != nil {
		t.Fatal(err)
	}
	defer account.Release(ctx)
	if account.Address != idGoldenAddress {
		t.Fatalf("address = %s", account.Address)
	}
	message, err := chain.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(message))
	if hex.EncodeToString(digest[:]) != idGoldenDigest {
		t.Fatalf("digest = %x", digest)
	}
	lines := strings.Split(message, "\n")
	if len(lines) != 13 || strings.Contains(message, "\r") || lines[1] != "Version: 2" || lines[5] != "Algorithm: ml-dsa-65" {
		t.Fatalf("message = %q", message)
	}
}

func TestIDSignInIsSignedAndVerified(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	account := idAccount(t, s, chain, "signer")
	message, err := chain.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	fields, err := chain.ParseSignIn(ctx, message, idExpected(account), idNow)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Network string `json:"network"`
		Nonce   string `json:"nonce"`
		Address string `json:"address"`
	}
	if err = json.Unmarshal(fields, &parsed); err != nil || parsed.Network != "iceroot-devnet" || parsed.Nonce != idNonce || parsed.Address != account.Address {
		t.Fatal(string(fields), err)
	}
	signed, err := account.SignSignIn(ctx, chain, message, idOrigin, idNow)
	if err != nil {
		t.Fatal(err)
	}
	if signed.Algorithm != "ml-dsa-65" || signed.Network != "iceroot-devnet" || signed.PublicKey != account.PublicKey || len(signed.Signature) != 2*3309 {
		t.Fatal(signed)
	}
	if _, err = chain.VerifySignIn(ctx, message, idExpected(account), idNow.Add(2*time.Second), signed.Signature); err != nil {
		t.Fatal(err)
	}
	if ok, err := chain.VerifyMessage(ctx, []byte(message), signed); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestIDSignInServerRefusesAValidSignatureOfAnotherKeyOrChain(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	elsewhere := idChain(t, s, "iceroot-devnet", idOtherGenesis)
	account, other := idAccount(t, s, chain, "signer"), idAccount(t, s, chain, "another")
	message, err := chain.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := chain.BuildSignIn(ctx, idRequest(other, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	byOther, err := other.SignSignIn(ctx, chain, theirs, idOrigin, idNow)
	if err != nil {
		t.Fatal(err)
	}
	there, err := account.SignSignIn(ctx, elsewhere, message, idOrigin, idNow)
	if err != nil {
		t.Fatal(err)
	}
	for name, signature := range map[string]MessageSignature{"another key": byOther, "another chain": there} {
		_, err = chain.VerifySignIn(ctx, message, idExpected(account), idNow, signature.Signature)
		if errorCode(err) != "InvalidSignIn" || idReason(err) != "identity" {
			t.Fatalf("%s: %v", name, err)
		}
		if ok, err := chain.VerifyMessage(ctx, []byte(message), MessageSignature{PublicKey: account.PublicKey, Signature: signature.Signature, Algorithm: "ml-dsa-65"}); err != nil || ok {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
	}
}

func TestIDSignInCheckedPathRefusesAWellFormedMessageThatBreaksARule(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	testnet := idChain(t, s, "iceroot-testnet", idGenesis)
	account, other := idAccount(t, s, chain, "signer"), idAccount(t, s, chain, "another")
	message, err := chain.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := testnet.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	// A challenge of version 1, built by the classical builder, is no message of this format.
	classical, err := s.FromLegacyPassphrase(ctx, Devnet(), "probe passphrase")
	if err != nil {
		t.Fatal(err)
	}
	defer classical.Release(ctx)
	v1, err := s.BuildSignIn(ctx, Devnet(), SignInRequest{Origin: idOrigin, PublicKey: classical.PublicKey, Nonce: idNonce, IssuedAt: idIssued, ExpiresAt: idIssued + 300})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v1, "Version: 1") {
		t.Fatalf("not a version 1 message: %q", v1)
	}
	for _, c := range []struct {
		name    string
		signer  *IDAccount
		message string
		origin  string
		now     time.Time
		reason  string
	}{
		{"wrong origin", account, message, "https://other.example", idNow, "mismatch"},
		{"expired", account, message, idOrigin, idNow.Add(400 * time.Second), "expired"},
		{"not yet valid", account, message, idOrigin, idNow.Add(-time.Hour), "expired"},
		{"wrong account", other, message, idOrigin, idNow, "mismatch"},
		{"other network", account, foreign, idOrigin, idNow, "network"},
		{"not a sign-in message", account, "Sign in to validators.example", idOrigin, idNow, "format"},
		{"version 1", account, v1, idOrigin, idNow, "format"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.signer.SignSignIn(ctx, chain, c.message, c.origin, c.now)
			if errorCode(err) != "InvalidSignIn" {
				t.Fatalf("expected InvalidSignIn, got %v", err)
			}
			if c.reason != "" && idReason(err) != c.reason {
				t.Fatalf("reason = %q, want %q", idReason(err), c.reason)
			}
		})
	}
	// The server's side refuses the same.
	if _, err = chain.ParseSignIn(ctx, message, idExpected(other), idNow); errorCode(err) != "InvalidSignIn" {
		t.Fatal(err)
	}
	if _, err = chain.ParseSignIn(ctx, message, idExpected(account), idNow.Add(400*time.Second)); errorCode(err) != "InvalidSignIn" {
		t.Fatal(err)
	}
	// A released key signs nothing, on either path.
	if err = other.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = other.SignSignIn(ctx, chain, message, idOrigin, idNow); errorCode(err) != "KeyReleased" {
		t.Fatal(err)
	}
	if _, err = other.SignMessage(ctx, chain, []byte("hello")); errorCode(err) != "KeyReleased" {
		t.Fatal(err)
	}
}

func TestIDMessagesRefuseSignInText(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	testnet := idChain(t, s, "iceroot-testnet", idGenesis)
	account, other := idAccount(t, s, chain, "signer"), idAccount(t, s, chain, "another")
	// Plain signing has no clock, origin or identity to check against: a lapsed challenge and
	// another account's, another site's or another network's challenge are sign-in text too.
	lapsed := idRequest(account, idOrigin)
	lapsed.IssuedAt, lapsed.ExpiresAt = 0, 300
	var texts []string
	for _, build := range []struct {
		chain   *IDChain
		request SignInRequest
	}{
		{chain, idRequest(account, idOrigin)},
		{chain, idRequest(account, "https://other.example")},
		{testnet, idRequest(account, idOrigin)},
		{chain, idRequest(other, idOrigin)},
		{chain, lapsed},
	} {
		text, err := build.chain.BuildSignIn(ctx, build.request)
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, text)
	}
	// A challenge of version 1 is sign-in text on this path as well.
	classical, err := s.FromLegacyPassphrase(ctx, Devnet(), "probe passphrase")
	if err != nil {
		t.Fatal(err)
	}
	defer classical.Release(ctx)
	v1, err := s.BuildSignIn(ctx, Devnet(), SignInRequest{Origin: idOrigin, PublicKey: classical.PublicKey, Nonce: idNonce, IssuedAt: idIssued, ExpiresAt: idIssued + 300})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v1, "Version: 1") {
		t.Fatalf("not a version 1 message: %q", v1)
	}
	texts = append(texts, v1)
	for i, text := range texts {
		_, err := account.SignMessage(ctx, chain, []byte(text))
		if errorCode(err) != "InvalidArgument" || idReason(err) != idPlainRefusal {
			t.Fatalf("text %d: %v", i, err)
		}
	}
	// Text that only mentions sign-in, and text with an extra line, are not sign-in messages.
	for _, text := range []string{"This text only mentions sign-in.", texts[0] + "\n", texts[0] + "\nExtra line", "hello"} {
		signed, err := account.SignMessage(ctx, chain, []byte(text))
		if err != nil || signed.Algorithm != "ml-dsa-65" || len(signed.Signature) != 2*3309 {
			t.Fatalf("%q: %v", text, err)
		}
		if ok, err := chain.VerifyMessage(ctx, []byte(text), signed); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := chain.VerifyMessage(ctx, []byte(texts[0]), signed); err != nil || ok {
			t.Fatal(ok, err)
		}
	}
	// Bytes that are not UTF-8 text are no message: they could be a transaction's.
	if _, err := account.SignMessage(ctx, chain, []byte{0xff, 0x03, 0x5a, 0x01}); errorCode(err) != "InvalidArgument" {
		t.Fatal(err)
	}
}

func TestMessagesOfTheClassicalProfileRefuseAVersionTwoMessage(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	signer := idAccount(t, s, chain, "signer")
	a, err := s.FromLegacyPassphrase(ctx, Devnet(), "probe passphrase")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Release(ctx)
	v2, err := chain.BuildSignIn(ctx, idRequest(signer, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	v1, err := s.BuildSignIn(ctx, Devnet(), SignInRequest{Origin: idOrigin, PublicKey: a.PublicKey, Nonce: idNonce, IssuedAt: 1_790_000_000, ExpiresAt: 1_790_000_300})
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"version 1": v1, "version 2": v2} {
		_, err = a.SignMessage(ctx, []byte(text))
		if errorCode(err) != "InvalidArgument" || idReason(err) != idPlainRefusal {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The classical checked path is version 1 only: a version 2 message is no message of it.
	if _, err = a.SignSignIn(ctx, v2, idOrigin, idNow); errorCode(err) != "InvalidSignIn" {
		t.Fatal(err)
	}
	if _, err = a.SignMessage(ctx, []byte("hello")); err != nil {
		t.Fatal(err)
	}
}

func TestIDSignInServerRequiresEveryExpectedField(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	account := idAccount(t, s, chain, "signer")
	message, err := chain.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := account.SignSignIn(ctx, chain, message, idOrigin, idNow)
	if err != nil {
		t.Fatal(err)
	}
	for field, set := range map[string]func(*SignInExpected){
		"origin":    func(e *SignInExpected) { e.Origin = "" },
		"publicKey": func(e *SignInExpected) { e.PublicKey = "" },
		"address":   func(e *SignInExpected) { e.Address = "" },
	} {
		expected := idExpected(account)
		set(&expected)
		_, parseErr := chain.ParseSignIn(ctx, message, expected, idNow)
		_, verifyErr := chain.VerifySignIn(ctx, message, expected, idNow, signed.Signature)
		for name, err := range map[string]error{"ParseSignIn": parseErr, "VerifySignIn": verifyErr} {
			var e *Error
			if !errors.As(err, &e) || e.Code != "InvalidArgument" || !strings.Contains(string(e.Details), field) {
				t.Fatalf("%s without %s: %v", name, field, err)
			}
		}
	}
	// With every field set, both calls pass.
	if _, err = chain.ParseSignIn(ctx, message, idExpected(account), idNow); err != nil {
		t.Fatal(err)
	}
	if _, err = chain.VerifySignIn(ctx, message, idExpected(account), idNow, signed.Signature); err != nil {
		t.Fatal(err)
	}
}

func TestIDSignInCheckedPathReadsOnlyTheCanonicalFormOfTheTimes(t *testing.T) {
	ctx := context.Background()
	s := testSDK(t)
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	account := idAccount(t, s, chain, "signer")
	message, err := chain.BuildSignIn(ctx, idRequest(account, idOrigin))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = chain.ParseSignIn(ctx, message, idExpected(account), idNow); err != nil {
		t.Fatal(err)
	}
	issued := time.Unix(idIssued, 0).UTC().Format("2006-01-02T15:04:05")
	expires := time.Unix(idIssued+300, 0).UTC().Format("2006-01-02T15:04:05")
	// The same instants in another form: a fraction of a second, and an offset of zero. Each is a
	// well-formed message that the chain's own format does not define.
	for _, c := range []struct{ canonical, other string }{
		{"Issued at: " + issued + "Z", "Issued at: " + issued + ".000Z"},
		{"Issued at: " + issued + "Z", "Issued at: " + issued + "+00:00"},
		{"Expires at: " + expires + "Z", "Expires at: " + expires + ".000Z"},
		{"Expires at: " + expires + "Z", "Expires at: " + expires + "+00:00"},
	} {
		if !strings.Contains(message, c.canonical) {
			t.Fatalf("%q not in %q", c.canonical, message)
		}
		variant := strings.Replace(message, c.canonical, c.other, 1)
		// The plain path refuses it as sign-in text ...
		_, err = account.SignMessage(ctx, chain, []byte(variant))
		if errorCode(err) != "InvalidArgument" || idReason(err) != idPlainRefusal {
			t.Fatalf("%s: plain path: %v", c.other, err)
		}
		// ... and the checked path neither signs nor reads it.
		_, err = account.SignSignIn(ctx, chain, variant, idOrigin, idNow)
		if errorCode(err) != "InvalidSignIn" || idReason(err) != "expired" {
			t.Fatalf("%s: sign: %v", c.other, err)
		}
		_, err = chain.ParseSignIn(ctx, variant, idExpected(account), idNow)
		if errorCode(err) != "InvalidSignIn" || idReason(err) != "expired" {
			t.Fatalf("%s: parse: %v", c.other, err)
		}
	}
}

// A phrase given as bytes makes the same account as the same phrase given as a string, and the
// caller's slice is wiped, whatever the outcome.
func TestIDAccountFromPhraseBytesEqualsTheStringEntryPointAndWipesItsInput(t *testing.T) {
	s := testSDK(t)
	ctx := context.Background()
	chain := idChain(t, s, "iceroot-devnet", idGenesis)
	recovery, err := s.GeneratePhrase(ctx)
	if err != nil {
		t.Fatal(err)
	}
	options := AccountOptions{Index: 3}
	fromString, err := s.IDAccountFromPhrase(ctx, chain, recovery, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fromString.Release(ctx) })
	input := []byte(recovery)
	fromBytes, err := s.IDAccountFromPhraseBytes(ctx, chain, input, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fromBytes.Release(ctx) })
	if !bytes.Equal(input, make([]byte, len(input))) {
		t.Fatal("phrase bytes not wiped")
	}
	if fromBytes.Address != fromString.Address || fromBytes.PublicKey != fromString.PublicKey || fromBytes.Path != fromString.Path {
		t.Fatal("phrase bytes derived another account")
	}
	if !strings.HasPrefix(fromBytes.Address, "tice1") {
		t.Fatalf("address %q lacks the chain's prefix", fromBytes.Address)
	}
}
